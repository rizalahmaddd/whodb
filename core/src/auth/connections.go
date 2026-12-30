/*
 * Copyright 2026 Clidey, Inc.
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
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/clidey/whodb/core/src/common"
	"github.com/clidey/whodb/core/src/env"
)

const maxConnectionNameLength = 100

var errBrowserSessionRequired = errors.New("browser session required")

// SessionConnections returns the connections held by the current browser
// session. Without one, as in the desktop app, there are none.
func SessionConnections(ctx context.Context) ([]SessionConnection, error) {
	token, ok := verifiedSessionToken(ctx)
	if !ok {
		return nil, nil
	}
	connections, err := ListSessionConnections(token)
	if err != nil || !env.DisableCredentialForm {
		return connections, err
	}
	managed := make([]SessionConnection, 0, len(connections))
	for _, connection := range connections {
		if connection.Credentials.PreconfiguredProfile {
			managed = append(managed, connection)
		}
	}
	return managed, nil
}

// RenameConnection sets the display name of a connection in the current browser
// session. An empty name restores the default label.
func RenameConnection(ctx context.Context, id, name string) error {
	token, ok := verifiedSessionToken(ctx)
	if !ok {
		return errBrowserSessionRequired
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxConnectionNameLength {
		return errors.New("connection name is too long")
	}
	return RenameSessionConnection(token, id, name)
}

// RemoveConnection disconnects one connection from the current browser session,
// ending the session when it was the last one.
func RemoveConnection(ctx context.Context, id string) error {
	token, ok := verifiedSessionToken(ctx)
	if !ok {
		return errBrowserSessionRequired
	}
	credentials, _, _, err := LookupSessionConnection(token, id, sessionTTL())
	if err != nil {
		return err
	}
	ended, err := RemoveSessionConnection(token, id)
	if err != nil {
		return err
	}
	releaseCredentials(ctx, credentials)
	if ended {
		if w, ok := ctx.Value(common.RouterKey_ResponseWriter).(http.ResponseWriter); ok {
			clearSessionCookies(w)
		}
	}
	return nil
}
