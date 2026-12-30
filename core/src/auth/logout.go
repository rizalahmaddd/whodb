/*
 * Copyright 2025 Clidey, Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package auth

import (
	"context"
	"net/http"
	"time"

	"github.com/clidey/whodb/core/graph/model"
	"github.com/clidey/whodb/core/src/common"
	"github.com/clidey/whodb/core/src/log"
	"github.com/clidey/whodb/core/src/source"
	"github.com/clidey/whodb/core/src/sourcecatalog"
)

// Logout ends the browser session, dropping every connection it holds.
func Logout(ctx context.Context) (*model.StatusResponse, error) {
	var sessionToken string
	if r, ok := ctx.Value(common.RouterKey_Request).(*http.Request); ok {
		sessionToken, _ = sessionTokenFromRequest(r)
	}
	var connections []SessionConnection
	if sessionToken != "" {
		var err error
		if connections, err = ListSessionConnections(sessionToken); err != nil {
			log.Debugf("[Logout] failed to list session connections: %v", err)
		}
	}
	for _, connection := range connections {
		releaseCredentials(ctx, connection.Credentials)
	}
	if len(connections) == 0 {
		releaseCredentials(ctx, GetSourceCredentials(ctx))
	}
	if sessionToken != "" {
		if err := DeleteSession(sessionToken); err != nil {
			log.Debugf("[Logout] failed to delete session: %v", err)
		}
	}
	// Clear the auth cookies. Passing a nil cookie emits no valid deletion header,
	// so an explicit expired cookie with a matching name and path is required for
	// the browser to actually remove it.
	if w, ok := ctx.Value(common.RouterKey_ResponseWriter).(http.ResponseWriter); ok {
		http.SetCookie(w, &http.Cookie{
			Name:     string(AuthKey_Token),
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			Expires:  time.Unix(0, 0),
			Secure:   true,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
		clearSessionCookies(w)
	}
	return &model.StatusResponse{
		Status: true,
	}, nil
}

// releaseCredentials closes the cached database connection and, best-effort,
// removes the credentials from the OS keyring.
func releaseCredentials(ctx context.Context, creds *source.Credentials) {
	if creds == nil {
		return
	}
	if spec, ok := sourcecatalog.Find(creds.SourceType); ok {
		_ = source.Invalidate(ctx, spec, creds)
	}
	if creds.ID != nil {
		if err := DeleteCredentials(*creds.ID); err != nil {
			warnKeyringUnavailableOnce(err)
		}
	}
}
