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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/clidey/whodb/core/src/common"
	"github.com/clidey/whodb/core/src/crypto"
	"github.com/clidey/whodb/core/src/env"
	"github.com/clidey/whodb/core/src/source"
)

func postgresCredentials(id, host string) *source.Credentials {
	return &source.Credentials{
		ID:         &id,
		SourceType: "Postgres",
		Values:     map[string]string{"Hostname": host, "Password": "pw-" + host, "Database": "app"},
	}
}

func newTwoConnectionSession(t *testing.T) (token, csrf string) {
	t.Helper()
	newTestStore(t)
	originalTTL := env.SessionTTL
	env.SessionTTL = "1h"
	t.Cleanup(func() { env.SessionTTL = originalTTL })
	token, csrf, _, err := CreateSession(postgresCredentials("a", "a.internal"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddSessionConnection(token, postgresCredentials("b", "b.internal")); err != nil {
		t.Fatal(err)
	}
	return token, csrf
}

func hostOf(t *testing.T, token, id string) string {
	t.Helper()
	creds, _, _, err := LookupSessionConnection(token, id, time.Hour)
	if err != nil {
		t.Fatalf("lookup %q: %v", id, err)
	}
	return creds.Values["Hostname"]
}

func TestSessionHoldsSeveralConnections(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	if hostOf(t, token, "a") != "a.internal" || hostOf(t, token, "b") != "b.internal" {
		t.Fatal("connection IDs resolved to the wrong credentials")
	}
	if hostOf(t, token, "") != "b.internal" {
		t.Fatal("default must be the most recently added connection")
	}
	if _, _, _, err := LookupSessionConnection(token, "missing", time.Hour); !errors.Is(err, errConnectionNotFound) {
		t.Fatalf("got %v, want errConnectionNotFound", err)
	}
}

func TestLookupRejectsConnectionOfAnotherSession(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	other, _, _, err := CreateSession(postgresCredentials("c", "c.internal"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := LookupSessionConnection(other, "a", time.Hour); !errors.Is(err, errConnectionNotFound) {
		t.Fatalf("got %v, want errConnectionNotFound", err)
	}
	if _, err := RemoveSessionConnection(other, "a"); !errors.Is(err, errConnectionNotFound) {
		t.Fatalf("got %v, want errConnectionNotFound", err)
	}
	if hostOf(t, token, "a") != "a.internal" {
		t.Fatal("another session changed the connection")
	}
}

func TestLookupRejectsCredentialsCopiedBetweenConnections(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	var row connectionRow
	if err := sessionDB.Where("connection_id = ?", "a").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := sessionDB.Model(&connectionRow{}).Where("connection_id = ?", "b").
		Update("encrypted_credentials", row.EncryptedCredentials).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := LookupSessionConnection(token, "b", time.Hour); !errors.Is(err, errSessionInvalid) {
		t.Fatalf("got %v, want errSessionInvalid", err)
	}
}

func TestReaddingConnectionKeepsNameAndReplacesCredentials(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	if err := RenameSessionConnection(token, "a", "Prod"); err != nil {
		t.Fatal(err)
	}
	if hostOf(t, token, "") != "b.internal" {
		t.Fatal("renaming must not change the default connection")
	}
	if _, err := AddSessionConnection(token, postgresCredentials("a", "new.internal")); err != nil {
		t.Fatal(err)
	}
	connections, err := ListSessionConnections(token)
	if err != nil || len(connections) != 2 {
		t.Fatalf("got %d connections, err %v", len(connections), err)
	}
	if connections[0].ID != "a" || connections[0].Name != "Prod" || connections[0].Credentials.Values["Hostname"] != "new.internal" {
		t.Fatalf("unexpected connection %+v", connections[0])
	}
}

func TestLoggingInAgainReusesTheConnection(t *testing.T) {
	token, csrf := newTwoConnectionSession(t)
	if err := RenameSessionConnection(token, "a", "Prod"); err != nil {
		t.Fatal(err)
	}
	again := postgresCredentials("fresh-id", "a.internal")
	again.Values["Password"] = "rotated"
	serveSession(t, "/api/query", token, csrf, nil, func(_ http.ResponseWriter, r *http.Request) {
		if _, err := LoginSource(r.Context(), again); err != nil {
			t.Fatal(err)
		}
	})
	if *again.ID != "a" {
		t.Fatalf("login selected connection %q, want the existing one", *again.ID)
	}
	connections, err := ListSessionConnections(token)
	if err != nil || len(connections) != 2 {
		t.Fatalf("got %d connections, err %v", len(connections), err)
	}
	if connections[0].Name != "Prod" || connections[0].Credentials.Values["Password"] != "rotated" {
		t.Fatal("logging in again must keep the name and replace the password")
	}

	otherPort := postgresCredentials("c", "a.internal")
	otherPort.Values["Port"] = "5433"
	if id, err := AddSessionConnection(token, otherPort); err != nil || id != "c" {
		t.Fatalf("another port must be its own connection: id=%q err=%v", id, err)
	}
}

func TestRemovingLastConnectionEndsSession(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	if ended, err := RemoveSessionConnection(token, "a"); err != nil || ended {
		t.Fatalf("ended=%v err=%v", ended, err)
	}
	if ended, err := RemoveSessionConnection(token, "b"); err != nil || !ended {
		t.Fatalf("ended=%v err=%v", ended, err)
	}
	if _, err := AddSessionConnection(token, postgresCredentials("a", "a.internal")); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("got %v, want errSessionNotFound", err)
	}
}

func TestDeleteAndCleanupRemoveConnections(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	if _, _, _, err := CreateSession(postgresCredentials("x", "x.internal"), -time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := CleanupExpiredSessions(); err != nil {
		t.Fatal(err)
	}
	var count int64
	sessionDB.Model(&connectionRow{}).Count(&count)
	if count != 2 {
		t.Fatalf("got %d connections after cleanup, want 2", count)
	}
	if err := DeleteSession(token); err != nil {
		t.Fatal(err)
	}
	sessionDB.Model(&connectionRow{}).Count(&count)
	if count != 0 {
		t.Fatalf("got %d connections after logout, want 0", count)
	}
}

func TestConcurrentLoginsKeepEveryConnection(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	const logins = 20
	errs := make(chan error, logins)
	var wg sync.WaitGroup
	for i := range logins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := AddSessionConnection(token, postgresCredentials(fmt.Sprintf("n%d", i), fmt.Sprintf("n%d.internal", i)))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	connections, err := ListSessionConnections(token)
	if err != nil || len(connections) != logins+2 {
		t.Fatalf("got %d connections, err %v", len(connections), err)
	}
}

func TestLoginRacingLogoutLeavesNoConnections(t *testing.T) {
	newTestStore(t)
	for range 20 {
		token, _, _, err := CreateSession(postgresCredentials("a", "a.internal"), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		var addErr, deleteErr error
		go func() {
			defer wg.Done()
			_, addErr = AddSessionConnection(token, postgresCredentials("b", "b.internal"))
		}()
		go func() { defer wg.Done(); deleteErr = DeleteSession(token) }()
		wg.Wait()
		if deleteErr != nil || (addErr != nil && !errors.Is(addErr, errSessionNotFound)) {
			t.Fatalf("add: %v, delete: %v", addErr, deleteErr)
		}
	}
	var count int64
	sessionDB.Model(&connectionRow{}).Count(&count)
	if count != 0 {
		t.Fatalf("%d connections outlived their session", count)
	}
}

func TestInitMigratesSingleConnectionSessions(t *testing.T) {
	newTestStore(t)
	dir := t.TempDir()
	if err := InitSessionStore(dir, storeTestKey); err != nil {
		t.Fatal(err)
	}
	insert := func(token, key string) {
		sessionHash, csrfHash := hashToken(token), hashToken("csrf")
		plaintext, err := json.Marshal(sessionPayload{
			Version: sessionPayloadVersion, SessionHash: sessionHash, CSRFTokenHash: csrfHash,
			Credentials: postgresCredentials("old", "old.internal"),
		})
		if err != nil {
			t.Fatal(err)
		}
		encrypted, err := crypto.Encrypt(key, string(plaintext))
		if err != nil {
			t.Fatal(err)
		}
		if err := sessionDB.Create(&sessionRow{
			SessionHash: sessionHash, CSRFTokenHash: csrfHash,
			EncryptedCredentials: encrypted, ExpiresAt: time.Now().Add(time.Hour),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert("good", storeTestKey)
	insert("other-key", "1f1e1d1c1b1a191817161514131211100f0e0d0c0b0a09080706050403020100")

	for range 2 { // a second start must not migrate again
		if err := InitSessionStore(dir, storeTestKey); err != nil {
			t.Fatal(err)
		}
		if hostOf(t, "good", "old") != "old.internal" {
			t.Fatal("migrated session lost its credentials")
		}
	}
	if _, _, _, err := LookupSession("other-key", time.Hour); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("got %v, want errSessionNotFound", err)
	}
}

func serveSession(t *testing.T, path, token, csrf string, headers map[string]string, next http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString("{}"))
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	if csrf != "" {
		req.Header.Set(csrfHeaderName, csrf)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	rr := httptest.NewRecorder()
	AuthMiddleware(next).ServeHTTP(rr, req)
	return rr
}

func TestMiddlewareSelectsConnectionAndDatabase(t *testing.T) {
	token, csrf := newTwoConnectionSession(t)
	var got *source.Credentials
	capture := func(w http.ResponseWriter, r *http.Request) { got = GetSourceCredentials(r.Context()) }

	serveSession(t, "/api/query", token, csrf, map[string]string{connectionHeaderName: "a", databaseHeaderName: "caf%C3%A9"}, capture)
	if got == nil || got.Values["Hostname"] != "a.internal" || got.Values["Database"] != "café" {
		t.Fatalf("unexpected credentials %+v", got)
	}
	serveSession(t, "/api/query", token, csrf, map[string]string{connectionHeaderName: "a"}, capture)
	if got.Values["Database"] != "app" {
		t.Fatal("a database override must not outlive its request")
	}
	if rr := serveSession(t, "/api/query", token, csrf, map[string]string{connectionHeaderName: "%zz"}, capture); rr.Code != http.StatusBadRequest {
		t.Fatalf("got %d for a malformed header", rr.Code)
	}
}

func TestMiddlewareRejectsUnknownConnection(t *testing.T) {
	token, csrf := newTwoConnectionSession(t)
	headers := map[string]string{connectionHeaderName: "missing"}
	rr := serveSession(t, "/api/export", token, csrf, headers, func(http.ResponseWriter, *http.Request) {
		t.Fatal("handler ran for an unknown connection")
	})
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("got %d, want 401", rr.Code)
	}
	rr = serveSession(t, "/api/query", token, csrf, headers, func(_ http.ResponseWriter, r *http.Request) {
		if GetSourceCredentials(r.Context()) != nil {
			t.Fatal("unknown connection fell back to other credentials")
		}
		if missing, _ := r.Context().Value(connectionMissingKey{}).(bool); !missing {
			t.Fatal("missing connection was not reported")
		}
	})
	for _, cookie := range rr.Result().Cookies() {
		if cookie.MaxAge < 0 {
			t.Fatal("an unknown connection must not sign the session out")
		}
	}
}

func loginThroughMiddleware(t *testing.T, token, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	return serveSession(t, "/api/query", token, csrf, nil, func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), common.RouterKey_ResponseWriter, w)
		ctx = context.WithValue(ctx, common.RouterKey_Request, r)
		if _, err := LoginSource(ctx, postgresCredentials("new", "new.internal")); err != nil {
			t.Fatal(err)
		}
	})
}

func TestLoginAddsToSessionOnlyWithValidCSRF(t *testing.T) {
	token, csrf := newTwoConnectionSession(t)

	rr := loginThroughMiddleware(t, token, "wrong")
	if len(rr.Result().Cookies()) == 0 {
		t.Fatal("a login without CSRF proof must start its own session")
	}
	if _, _, _, err := LookupSessionConnection(token, "new", time.Hour); !errors.Is(err, errConnectionNotFound) {
		t.Fatalf("login without CSRF proof changed the session: %v", err)
	}

	rr = loginThroughMiddleware(t, token, csrf)
	if len(rr.Result().Cookies()) != 0 {
		t.Fatal("adding a connection must keep the session cookies")
	}
	if hostOf(t, token, "new") != "new.internal" || hostOf(t, token, "a") != "a.internal" {
		t.Fatal("login did not extend the session")
	}
}

func TestSessionConnectionsHidesManualOnesWhenFormDisabled(t *testing.T) {
	token, _ := newTwoConnectionSession(t)
	managed := postgresCredentials("managed", "m.internal")
	managed.PreconfiguredProfile = true
	if _, err := AddSessionConnection(token, managed); err != nil {
		t.Fatal(err)
	}
	original := env.DisableCredentialForm
	env.DisableCredentialForm = true
	t.Cleanup(func() { env.DisableCredentialForm = original })
	connections, err := SessionConnections(context.WithValue(t.Context(), sessionTokenKey{}, token))
	if err != nil || len(connections) != 1 || connections[0].ID != "managed" {
		t.Fatalf("got %+v, err %v", connections, err)
	}
}

func TestLockSurvivesLoginAndDatabaseSwitch(t *testing.T) {
	token, csrf := newTwoConnectionSession(t)
	headers := map[string]string{connectionHeaderName: "a", databaseHeaderName: "other"}
	serveSession(t, "/api/query", token, csrf, headers, func(_ http.ResponseWriter, r *http.Request) {
		if err := SetConnectionReadOnly(r.Context(), "missing", true); err == nil {
			t.Error("locked a connection the session does not have")
		}
		if err := SetConnectionReadOnly(r.Context(), "a", true); err != nil {
			t.Fatal(err)
		}
		if _, err := LoginSource(r.Context(), postgresCredentials("again", "a.internal")); err != nil {
			t.Fatal(err)
		}
		other, err := FindConnection(r.Context(), "a", "other")
		if err != nil || !other.Credentials.ReadOnly || other.Credentials.Values["Database"] != "other" {
			t.Errorf("the lock must hold for every database: %+v %v", other, err)
		}
	})
	for _, path := range []string{"/api/query", "/api/export"} {
		serveSession(t, path, token, csrf, headers, func(_ http.ResponseWriter, r *http.Request) {
			if got := GetSourceCredentials(r.Context()); got == nil || !got.ReadOnly {
				t.Errorf("%s: the request ignores the lock", path)
			}
		})
	}
	serveSession(t, "/api/query", token, csrf, map[string]string{connectionHeaderName: "b"}, func(_ http.ResponseWriter, r *http.Request) {
		if GetSourceCredentials(r.Context()).ReadOnly {
			t.Error("the lock leaked to another connection")
		}
	})
}

func TestConnectionAccessIgnoresPasswordAndDatabase(t *testing.T) {
	first, second := postgresCredentials("a", "a.internal"), postgresCredentials("b", "a.internal")
	second.Values["Password"], second.Values["Database"] = "other", "other"
	if ConnectionAccess(first) != ConnectionAccess(second) {
		t.Error("the same login must match")
	}
	second.Values["Username"] = "someone"
	if ConnectionAccess(first) == ConnectionAccess(second) {
		t.Error("another user must not match")
	}
}
