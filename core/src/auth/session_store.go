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
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"sync"
	"time"

	sqlite3 "github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/clidey/whodb/core/src/common/datadir"
	"github.com/clidey/whodb/core/src/crypto"
	"github.com/clidey/whodb/core/src/env"
	"github.com/clidey/whodb/core/src/log"
	"github.com/clidey/whodb/core/src/source"
	"github.com/clidey/whodb/core/src/sourcecatalog"
)

// sessionDBFileName is the SQLite file holding the session store, created inside
// the data directory. It is distinct from any user-configured sqlite3 data source.
const sessionDBFileName = "whodb.db"

const sessionPayloadVersion = 1

// connectionPayloadVersion versions the encrypted payload of one session connection.
const connectionPayloadVersion = 2

// errSessionNotFound indicates no live session matched the token.
var errSessionNotFound = errors.New("session not found")

// errSessionInvalid indicates a matching session row exists but its credentials
// could not be decrypted (for example after the encryption key changed). The
// caller should treat this as an expired session and clear the cookie.
var errSessionInvalid = errors.New("session invalid")

// errConnectionNotFound indicates a live session that does not hold the
// requested connection.
var errConnectionNotFound = errors.New("session connection not found")

// sessionRow is the persisted session record. The opaque session token and CSRF
// token are stored only as SHA-256 hashes. EncryptedCredentials is only set on
// sessions written before a session could hold several connections; startup
// moves it into a connectionRow.
type sessionRow struct {
	SessionHash          string `gorm:"primaryKey"`
	EncryptedCredentials []byte
	CSRFTokenHash        string
	ExpiresAt            time.Time `gorm:"index"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// connectionRow is one source connection held by a session. Each connection has
// its own row so concurrent logins never rewrite each other's credentials.
type connectionRow struct {
	SessionHash          string `gorm:"primaryKey"`
	ConnectionID         string `gorm:"primaryKey"`
	Name                 string
	ReadOnly             bool
	EncryptedCredentials []byte
	CreatedAt            time.Time
	UpdatedAt            time.Time `gorm:"index"`
}

// connectionPayload binds the credentials to their row, so a ciphertext copied
// to another session or connection is rejected.
type connectionPayload struct {
	Version       int                 `json:"version"`
	SessionHash   string              `json:"sessionHash"`
	CSRFTokenHash string              `json:"csrfTokenHash"`
	ConnectionID  string              `json:"connectionId"`
	Credentials   *source.Credentials `json:"credentials"`
}

// SessionConnection is a connection held by a browser session.
type SessionConnection struct {
	ID          string
	Name        string
	Credentials *source.Credentials
}

type sessionPayload struct {
	Version       int                 `json:"version"`
	SessionHash   string              `json:"sessionHash"`
	CSRFTokenHash string              `json:"csrfTokenHash"`
	Credentials   *source.Credentials `json:"credentials"`
}

// TableName sets the table name for sessionRow.
func (sessionRow) TableName() string { return "sessions" }

// TableName sets the table name for connectionRow.
func (connectionRow) TableName() string { return "session_connections" }

var (
	sessionDB     *gorm.DB
	sessionKeyHex string
	sessionDBPath string
	sessionMu     sync.RWMutex

	ensureOnce  sync.Once
	stopCleanup func()

	corruptionAlertOnce sync.Once

	// sessionStoreDisabled is set via DisableSessionStore before the server
	// starts (e.g. by an edition with its own session mechanism). It is only
	// ever written once, at startup, before EnsureSessionStore's sync.Once can
	// run, so no locking is needed.
	sessionStoreDisabled bool
)

// DisableSessionStore opts out of initializing the CE encrypted session store
// entirely. Editions that implement their own browser-session mechanism (and
// never call CreateSession) should call this before the server starts so no
// unused session database file or cleanup ticker is created. It must be
// called before EnsureSessionStore runs (i.e. before app.Run/InitializeRouter).
func DisableSessionStore() {
	sessionStoreDisabled = true
}

// isSessionDBCorrupted reports whether err indicates the SQLite session
// database file itself is unreadable (disk image malformed, or not a
// database file at all) rather than a transient condition like a lock
// timeout. These codes mean the file needs manual operator intervention —
// no in-process retry or query will recover it.
func isSessionDBCorrupted(err error) bool {
	var sqliteErr sqlite3.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	return errors.Is(sqliteErr.Code, sqlite3.ErrCorrupt) || errors.Is(sqliteErr.Code, sqlite3.ErrNotADB)
}

// alertSessionDBCorrupted logs a one-time, high-visibility warning that the
// session store file appears corrupted. It does not attempt any automatic
// repair: the file is operator data (session.key lives alongside it) and
// deleting or rewriting it without consent could destroy an encryption key
// or mask an underlying disk problem. The operator must intervene manually,
// typically by stopping the server and removing the session database file
// (sessions are ephemeral; this only forces re-login).
func alertSessionDBCorrupted() {
	corruptionAlertOnce.Do(func() {
		log.Errorf(
			"Session store database appears corrupted (%s). All sessions are unusable until this is resolved. "+
				"Stop the server and delete the file to force a fresh store (all users will need to log in again).",
			sessionDBPath,
		)
	})
}

// EnsureSessionStore initializes the session store exactly once for the current
// process and returns a stop function for its cleanup ticker. It is called from
// router initialization so every server entry point (app.Run, the test server,
// etc.) gets the store — desktop and CLI modes are skipped (they use the OS
// keyring / Authorization-header flow), as is any edition that called
// DisableSessionStore. Failures are non-fatal except a malformed,
// explicitly-set WHODB_ENCRYPTION_KEY.
func EnsureSessionStore() func() {
	ensureOnce.Do(func() {
		if env.GetIsDesktopMode() || env.GetIsCLIMode() || sessionStoreDisabled {
			return
		}

		dataDir := env.DataDir
		if dataDir == "" {
			resolved, err := datadir.Get(datadir.Options{
				AppName:           "whodb",
				EnterpriseEdition: env.IsEnterpriseEdition,
				Development:       env.IsDevelopment,
			})
			if err != nil {
				log.Warnf("Session store disabled: could not resolve data directory: %v", err)
				return
			}
			dataDir = resolved
		}

		key, err := ResolveSessionEncryptionKey(dataDir)
		if err != nil {
			if env.EncryptionKey != "" {
				// Operator explicitly set a bad key — fail loudly rather than ignore it.
				log.Fatalf("Invalid WHODB_ENCRYPTION_KEY: %v", err)
			}
			log.Warnf("Session store disabled: could not resolve encryption key: %v", err)
			return
		}

		if err := InitSessionStore(dataDir, key); err != nil {
			log.Warnf("Session store disabled: %v", err)
			return
		}

		stopCleanup = StartSessionCleanup(context.Background(), time.Hour)
	})
	return stopCleanup
}

// InitSessionStore opens (and migrates) the SQLite-backed session store in
// dataDir and records the encryption key used to protect stored credentials.
// It is safe to call once at startup in server mode.
func InitSessionStore(dataDir, encryptionKey string) error {
	if err := validateKeyHex(encryptionKey); err != nil {
		return fmt.Errorf("session store: %w", err)
	}
	dbPath := filepath.Join(dataDir, sessionDBFileName)
	dsn := "file:" + dbPath + "?_busy_timeout=5000&_journal_mode=WAL"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return fmt.Errorf("session store: open: %w", err)
	}
	if err := db.AutoMigrate(&sessionRow{}, &connectionRow{}); err != nil {
		return fmt.Errorf("session store: migrate: %w", err)
	}
	if err := migrateSingleConnectionSessions(db, encryptionKey); err != nil {
		return fmt.Errorf("session store: migrate connections: %w", err)
	}

	sessionMu.Lock()
	sessionDB = db
	sessionKeyHex = encryptionKey
	sessionDBPath = dbPath
	sessionMu.Unlock()
	return nil
}

// SessionStoreLocation returns the data directory and encryption key of the
// session store, for stores that share its lifetime.
func SessionStoreLocation() (dataDir, encryptionKey string, ok bool) {
	sessionMu.RLock()
	defer sessionMu.RUnlock()
	return filepath.Dir(sessionDBPath), sessionKeyHex, sessionDB != nil
}

// SessionStoreEnabled reports whether the session store has been initialized.
func SessionStoreEnabled() bool {
	sessionMu.RLock()
	defer sessionMu.RUnlock()
	return sessionDB != nil
}

// CreateSession starts a session with the given credentials as its first
// connection, storing them encrypted and returning the opaque
// session token and CSRF token to hand to the client, plus the expiry time. The
// tokens themselves are never persisted — only their hashes.
func CreateSession(credentials *source.Credentials, ttl time.Duration) (token, csrfToken string, expiresAt time.Time, err error) {
	sessionMu.RLock()
	db, key := sessionDB, sessionKeyHex
	sessionMu.RUnlock()
	if db == nil {
		return "", "", time.Time{}, errors.New("session store not initialized")
	}

	token, err = randomToken(48)
	if err != nil {
		return "", "", time.Time{}, err
	}
	csrfToken, err = randomToken(32)
	if err != nil {
		return "", "", time.Time{}, err
	}

	expiresAt = time.Now().Add(ttl)
	row := sessionRow{
		SessionHash:   hashToken(token),
		CSRFTokenHash: hashToken(csrfToken),
		ExpiresAt:     expiresAt,
	}
	connection, err := newConnectionRow(key, row.SessionHash, row.CSRFTokenHash, credentials)
	if err != nil {
		return "", "", time.Time{}, err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return tx.Create(connection).Error
	})
	if err != nil {
		return "", "", time.Time{}, err
	}
	return token, csrfToken, expiresAt, nil
}

// newConnectionRow encrypts credentials into a row bound to the session.
// Credentials without an ID get a random one, since the ID addresses the row.
func newConnectionRow(key, sessionHash, csrfTokenHash string, credentials *source.Credentials) (*connectionRow, error) {
	stored := *credentials
	if stored.ID == nil || *stored.ID == "" {
		id, err := randomToken(16)
		if err != nil {
			return nil, err
		}
		stored.ID = &id
	}
	plaintext, err := json.Marshal(connectionPayload{
		Version:       connectionPayloadVersion,
		SessionHash:   sessionHash,
		CSRFTokenHash: csrfTokenHash,
		ConnectionID:  *stored.ID,
		Credentials:   &stored,
	}) // #nosec G117 -- plaintext is immediately AES-256-GCM encrypted before storage.
	if err != nil {
		return nil, err
	}
	encrypted, err := crypto.Encrypt(key, string(plaintext))
	if err != nil {
		return nil, err
	}
	return &connectionRow{SessionHash: sessionHash, ConnectionID: *stored.ID, EncryptedCredentials: encrypted}, nil
}

func decryptConnection(key, csrfTokenHash string, row *connectionRow) (*source.Credentials, error) {
	plaintext, err := crypto.Decrypt(key, row.EncryptedCredentials)
	if err != nil {
		return nil, errSessionInvalid
	}
	payload := connectionPayload{}
	if err := json.Unmarshal([]byte(plaintext), &payload); err != nil ||
		payload.Version != connectionPayloadVersion ||
		payload.Credentials == nil ||
		payload.ConnectionID != row.ConnectionID ||
		subtle.ConstantTimeCompare([]byte(payload.SessionHash), []byte(row.SessionHash)) != 1 ||
		subtle.ConstantTimeCompare([]byte(payload.CSRFTokenHash), []byte(csrfTokenHash)) != 1 {
		return nil, errSessionInvalid
	}
	payload.Credentials.ReadOnly = row.ReadOnly
	return payload.Credentials, nil
}

// migrateSingleConnectionSessions moves credentials stored on the session row
// itself into a connection row, so sessions from older versions stay signed in.
func migrateSingleConnectionSessions(db *gorm.DB, key string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []sessionRow // bounded: unexpired sessions written before the upgrade
		if err := tx.Where("encrypted_credentials IS NOT NULL AND expires_at > ?", time.Now()).Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			row := &rows[i]
			credentials, err := decryptSessionCredentials(key, row)
			if err != nil {
				if err := deleteSessionRows(tx, row.SessionHash); err != nil {
					return err
				}
				continue
			}
			if credentials.ID == nil || *credentials.ID == "" {
				id := "session:" + credentials.SourceType
				credentials.ID = &id
			}
			connection, err := newConnectionRow(key, row.SessionHash, row.CSRFTokenHash, credentials)
			if err != nil {
				return err
			}
			if err := tx.Create(connection).Error; err != nil {
				return err
			}
			if err := tx.Model(&sessionRow{}).Where("session_hash = ?", row.SessionHash).
				Update("encrypted_credentials", nil).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func decryptSessionCredentials(key string, row *sessionRow) (*source.Credentials, error) {
	plaintext, err := crypto.Decrypt(key, row.EncryptedCredentials)
	if err != nil {
		return nil, errSessionInvalid
	}
	payload := sessionPayload{}
	if err := json.Unmarshal([]byte(plaintext), &payload); err != nil ||
		payload.Version != sessionPayloadVersion ||
		payload.Credentials == nil ||
		subtle.ConstantTimeCompare([]byte(payload.SessionHash), []byte(row.SessionHash)) != 1 ||
		subtle.ConstantTimeCompare([]byte(payload.CSRFTokenHash), []byte(row.CSRFTokenHash)) != 1 {
		return nil, errSessionInvalid
	}
	return payload.Credentials, nil
}

func findLiveSession(db *gorm.DB, token string) (*sessionRow, error) {
	var row sessionRow
	err := db.Where("session_hash = ? AND expires_at > ?", hashToken(token), time.Now()).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errSessionNotFound
	}
	if isSessionDBCorrupted(err) {
		alertSessionDBCorrupted()
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// LookupSession resolves a session token to its most recently added connection.
// See LookupSessionConnection for the errors it returns.
func LookupSession(token string, ttl time.Duration) (creds *source.Credentials, csrfHash string, needsRefresh bool, err error) {
	return LookupSessionConnection(token, "", ttl)
}

// LookupSessionConnection resolves a session token and connection ID to stored
// credentials; an empty ID selects the most recently added connection. It returns
// errSessionNotFound when no live (unexpired) session matches, and
// errSessionInvalid (after deleting the session) when its credentials cannot be
// decrypted. For an ID the session does not hold it returns
// errConnectionNotFound along with a valid csrfHash. needsRefresh is true when
// less than half the TTL window remains, signaling the caller to slide the
// expiry forward.
func LookupSessionConnection(token, connectionID string, ttl time.Duration) (creds *source.Credentials, csrfHash string, needsRefresh bool, err error) {
	sessionMu.RLock()
	db, key := sessionDB, sessionKeyHex
	sessionMu.RUnlock()
	if db == nil {
		return nil, "", false, errors.New("session store not initialized")
	}

	session, err := findLiveSession(db, token)
	if err != nil {
		return nil, "", false, err
	}
	needsRefresh = time.Until(session.ExpiresAt) < ttl/2

	query := db.Where("session_hash = ?", session.SessionHash)
	if connectionID != "" {
		query = query.Where("connection_id = ?", connectionID)
	}
	var row connectionRow
	err = query.Order("updated_at DESC, connection_id").First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if connectionID != "" {
			return nil, session.CSRFTokenHash, needsRefresh, errConnectionNotFound
		}
		_ = DeleteSession(token)
		return nil, "", false, errSessionInvalid
	}
	if err != nil {
		return nil, "", false, err
	}

	creds, err = decryptConnection(key, session.CSRFTokenHash, &row)
	if err != nil {
		// Undecryptable (e.g. key rotated/lost). Drop the session and treat as expired.
		_ = DeleteSession(token)
		return nil, "", false, err
	}
	return creds, session.CSRFTokenHash, needsRefresh, nil
}

// AddSessionConnection stores credentials as a connection of a live session and
// returns its ID. Logging in again to a connection the session already holds
// replaces its secrets and keeps its ID and name, so other tabs stay connected.
// It returns errSessionNotFound when the session has ended.
func AddSessionConnection(token string, credentials *source.Credentials) (connectionID string, err error) {
	sessionMu.RLock()
	db, key := sessionDB, sessionKeyHex
	sessionMu.RUnlock()
	if db == nil {
		return "", errors.New("session store not initialized")
	}
	sessionHash := hashToken(token)
	err = db.Transaction(func(tx *gorm.DB) error {
		// The transaction MUST start with this write: it takes SQLite's writer lock,
		// so a concurrent logout cannot delete the session after the check.
		touched := tx.Model(&sessionRow{}).
			Where("session_hash = ? AND expires_at > ?", sessionHash, time.Now()).
			Update("updated_at", time.Now())
		if touched.Error != nil {
			return touched.Error
		}
		if touched.RowsAffected == 0 {
			return errSessionNotFound
		}
		var session sessionRow
		if err := tx.Where("session_hash = ?", sessionHash).First(&session).Error; err != nil {
			return err
		}
		stored := *credentials
		existing, err := findSameConnection(tx, key, &session, credentials)
		if err != nil {
			return err
		}
		if existing != "" {
			stored.ID = &existing
		}
		connection, err := newConnectionRow(key, sessionHash, session.CSRFTokenHash, &stored)
		if err != nil {
			return err
		}
		connectionID = connection.ConnectionID
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "session_hash"}, {Name: "connection_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"encrypted_credentials", "updated_at"}),
		}).Create(connection).Error
	})
	return connectionID, err
}

// findSameConnection returns the ID of the session connection that differs from
// credentials only in its secrets, or "" when there is none.
func findSameConnection(tx *gorm.DB, key string, session *sessionRow, credentials *source.Credentials) (string, error) {
	if credentials.PreconfiguredProfile {
		return "", nil
	}
	var rows []connectionRow // bounded: connections one browser session has logged in to
	if err := tx.Where("session_hash = ?", session.SessionHash).Order("created_at, connection_id").Find(&rows).Error; err != nil {
		return "", err
	}
	target := publicValues(credentials)
	for i := range rows {
		held, err := decryptConnection(key, session.CSRFTokenHash, &rows[i])
		if err != nil {
			return "", err
		}
		if !held.PreconfiguredProfile && held.SourceType == credentials.SourceType && maps.Equal(publicValues(held), target) {
			return rows[i].ConnectionID, nil
		}
	}
	return "", nil
}

func publicValues(credentials *source.Credentials) map[string]string {
	spec, _ := sourcecatalog.Find(credentials.SourceType)
	values := credentials.CloneValues()
	maps.DeleteFunc(values, func(key, value string) bool {
		field, _ := spec.ConnectionFieldByKey(key)
		return value == "" || field.Kind == source.ConnectionFieldKindPassword
	})
	return values
}

// ListSessionConnections returns the connections of a live session, oldest first.
func ListSessionConnections(token string) ([]SessionConnection, error) {
	sessionMu.RLock()
	db, key := sessionDB, sessionKeyHex
	sessionMu.RUnlock()
	if db == nil {
		return nil, errors.New("session store not initialized")
	}
	session, err := findLiveSession(db, token)
	if err != nil {
		return nil, err
	}
	var rows []connectionRow // bounded: connections one browser session has logged in to
	if err := db.Where("session_hash = ?", session.SessionHash).Order("created_at, connection_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	connections := make([]SessionConnection, 0, len(rows))
	for i := range rows {
		credentials, err := decryptConnection(key, session.CSRFTokenHash, &rows[i])
		if err != nil {
			return nil, err
		}
		connections = append(connections, SessionConnection{ID: rows[i].ConnectionID, Name: rows[i].Name, Credentials: credentials})
	}
	return connections, nil
}

// RenameSessionConnection sets the display name of a session connection.
func RenameSessionConnection(token, connectionID, name string) error {
	return updateConnectionColumn(token, connectionID, "name", name)
}

// LockSessionConnection sets whether a session connection refuses writes.
func LockSessionConnection(token, connectionID string, readOnly bool) error {
	return updateConnectionColumn(token, connectionID, "read_only", readOnly)
}

func updateConnectionColumn(token, connectionID, column string, value any) error {
	sessionMu.RLock()
	db := sessionDB
	sessionMu.RUnlock()
	if db == nil {
		return errors.New("session store not initialized")
	}
	// UpdateColumn keeps updated_at, which selects the default connection.
	updated := db.Model(&connectionRow{}).
		Where("session_hash = ? AND connection_id = ?", hashToken(token), connectionID).
		UpdateColumn(column, value)
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected == 0 {
		return errConnectionNotFound
	}
	return nil
}

// RemoveSessionConnection deletes one connection. Removing the last one ends the
// session, which ended reports so the caller can clear the cookies.
func RemoveSessionConnection(token, connectionID string) (ended bool, err error) {
	sessionMu.RLock()
	db := sessionDB
	sessionMu.RUnlock()
	if db == nil {
		return false, errors.New("session store not initialized")
	}
	sessionHash := hashToken(token)
	err = db.Transaction(func(tx *gorm.DB) error {
		removed := tx.Where("session_hash = ? AND connection_id = ?", sessionHash, connectionID).Delete(&connectionRow{})
		if removed.Error != nil {
			return removed.Error
		}
		if removed.RowsAffected == 0 {
			return errConnectionNotFound
		}
		deleted := tx.Where("session_hash = ? AND NOT EXISTS (SELECT 1 FROM session_connections c WHERE c.session_hash = sessions.session_hash)", sessionHash).
			Delete(&sessionRow{})
		ended = deleted.RowsAffected > 0
		return deleted.Error
	})
	return ended, err
}

// RefreshSession slides the session expiry forward by ttl from now.
func RefreshSession(token string, ttl time.Duration) (time.Time, error) {
	sessionMu.RLock()
	db := sessionDB
	sessionMu.RUnlock()
	if db == nil {
		return time.Time{}, errors.New("session store not initialized")
	}
	expiresAt := time.Now().Add(ttl)
	err := db.Model(&sessionRow{}).
		Where("session_hash = ?", hashToken(token)).
		Update("expires_at", expiresAt).Error
	return expiresAt, err
}

func deleteSessionRows(tx *gorm.DB, sessionHash string) error {
	if err := tx.Where("session_hash = ?", sessionHash).Delete(&connectionRow{}).Error; err != nil {
		return err
	}
	return tx.Where("session_hash = ?", sessionHash).Delete(&sessionRow{}).Error
}

// DeleteSession removes the session identified by token and all of its
// connections (used at logout).
func DeleteSession(token string) error {
	sessionMu.RLock()
	db := sessionDB
	sessionMu.RUnlock()
	if db == nil {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return deleteSessionRows(tx, hashToken(token))
	})
}

// CleanupExpiredSessions deletes all sessions whose expiry has passed, along
// with their connections.
func CleanupExpiredSessions() error {
	sessionMu.RLock()
	db := sessionDB
	sessionMu.RUnlock()
	if db == nil {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ?", time.Now()).Delete(&sessionRow{}).Error; err != nil {
			return err
		}
		return tx.Where("NOT EXISTS (SELECT 1 FROM sessions s WHERE s.session_hash = session_connections.session_hash)").
			Delete(&connectionRow{}).Error
	})
}

// StartSessionCleanup runs CleanupExpiredSessions immediately and then on the
// given interval until the returned cancel function is called or ctx is done.
func StartSessionCleanup(ctx context.Context, interval time.Duration) func() {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		if err := CleanupExpiredSessions(); err != nil {
			log.Debugf("session cleanup: %v", err)
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := CleanupExpiredSessions(); err != nil {
					log.Debugf("session cleanup: %v", err)
				}
			}
		}
	}()
	return cancel
}

// randomToken returns a URL-safe base64 string of the given random byte length.
func randomToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
