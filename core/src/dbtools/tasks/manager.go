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

package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/clidey/whodb/core/src/auth"
	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
	"github.com/clidey/whodb/core/src/log"
	"github.com/clidey/whodb/core/src/source"
	"github.com/clidey/whodb/core/src/sourcecatalog"
)

const maxRunningTasks = 4

// Connection is one opened database of a login.
type Connection struct {
	Spec   source.TypeSpec
	Side   jobs.Side
	Tools  dbtools.Driver
	Config *engine.PluginConfig
}

type driverSource interface {
	SyncDriver() (dbsync.Driver, *engine.PluginConfig, bool)
	ToolsDriver() (dbtools.Driver, *engine.PluginConfig, bool)
}

// Open points a login at a database, or at its own one when none is given.
func Open(ctx context.Context, login *Login, database string) (*Connection, error) {
	credentials := *login.Credentials
	if database != "" && database != credentials.Values["Database"] {
		values, err := auth.MergeSourceProfileValues(credentials.SourceType, credentials.Values, map[string]string{"Database": database})
		if err != nil {
			return nil, err
		}
		credentials.Values = values
	}
	spec, ok := sourcecatalog.Find(credentials.SourceType)
	if !ok {
		return nil, errors.New("unsupported source type")
	}
	session, err := source.Open(ctx, spec, &credentials)
	if err != nil {
		return nil, err
	}
	connection := &Connection{Spec: spec}
	provider, ok := session.(driverSource)
	if !ok {
		return connection, nil
	}
	if driver, config, ok := provider.ToolsDriver(); ok {
		connection.Tools, connection.Config = driver, config
	}
	if driver, config, ok := provider.SyncDriver(); ok {
		connection.Side = jobs.Side{
			Access: auth.ConnectionAccess(&credentials), ConnectionID: login.ConnectionID, Label: login.Label,
			Database: config.Credentials.Database, ReadOnly: credentials.ReadOnly, Driver: driver, Config: config,
		}
	}
	return connection, nil
}

// OpenTools is Open for types of databases that have server tools.
func OpenTools(ctx context.Context, login *Login, database string) (*Connection, error) {
	connection, err := Open(ctx, login, database)
	if err == nil && connection.Tools == nil {
		return nil, errNotSupported
	}
	return connection, err
}

func (l *Login) info() LoginInfo {
	return LoginInfo{Access: auth.ConnectionAccess(l.Credentials), ConnectionID: l.ConnectionID, Label: l.Label}
}

type activeTask struct {
	cancel context.CancelFunc
	done   chan struct{}
	spec   *Spec
	live   *live
}

// Manager owns the tasks, backups, and schedules of this process.
type Manager struct {
	store *store
	syncs *jobs.Manager

	mu      sync.Mutex
	active  map[string]*activeTask
	uploads map[string]*upload
	closed  bool

	stopSchedules context.CancelFunc
	schedules     sync.WaitGroup
}

// NewManager opens the store in dataDir and starts watching the schedules.
func NewManager(dataDir, encryptionKey string, syncs *jobs.Manager) (*Manager, error) {
	s, err := openStore(dataDir, encryptionKey)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{store: s, syncs: syncs, active: map[string]*activeTask{}, uploads: map[string]*upload{}, stopSchedules: cancel}
	m.schedules.Go(func() { m.watchSchedules(ctx) })
	return m, nil
}

var (
	sharedMu sync.Mutex
	shared   *Manager
)

// Shared returns the manager of this process, opening it on first use. It
// lives next to the session store and does not exist without one.
func Shared() (*Manager, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared != nil {
		return shared, nil
	}
	dataDir, key, ok := auth.SessionStoreLocation()
	if !ok {
		return nil, errors.New("tools need a browser session")
	}
	syncs, err := jobs.Shared(dataDir, key)
	if err != nil {
		return nil, err
	}
	shared, err = NewManager(dataDir, key, syncs)
	return shared, err
}

// CloseShared closes the manager of this process if it was opened. Close it
// before the sync manager, which its tasks use.
func CloseShared() {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared != nil {
		shared.Close()
		shared = nil
	}
}

// Close stops every running task and waits until its progress is stored.
func (m *Manager) Close() {
	m.stopSchedules()
	m.schedules.Wait()
	m.mu.Lock()
	m.closed = true
	running := slices.Collect(maps.Values(m.active))
	uploads := slices.Collect(maps.Values(m.uploads))
	m.mu.Unlock()
	for _, task := range running {
		task.cancel()
	}
	for _, task := range running {
		<-task.done
	}
	for _, upload := range uploads {
		upload.discard()
	}
	m.store.close()
}

func newID() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return hex.EncodeToString(random), nil
}

func checkWritable(spec *Spec, logins []Login) error {
	for _, i := range spec.writes() {
		if logins[i].Credentials.ReadOnly {
			return ErrReadOnly
		}
	}
	return nil
}

// Start creates a task and runs it.
func (m *Manager) Start(logins []Login, spec *Spec) (*Task, error) {
	spec.Logins = make([]LoginInfo, len(logins))
	for i := range logins {
		spec.Logins[i] = logins[i].info()
	}
	if err := spec.validate(); err != nil {
		return nil, err
	}
	if err := checkWritable(spec, logins); err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	if err := m.store.createTask(id, spec); err != nil {
		return nil, err
	}
	if err := m.launch(id, logins); err != nil {
		_ = m.store.deleteTask(id)
		return nil, err
	}
	return m.Task(id)
}

// Retry runs the steps again that did not finish. The logins are those of the
// task, in the same order.
func (m *Manager) Retry(id string, logins []Login) (*Task, error) {
	task, _, err := m.store.task(id)
	if err != nil {
		return nil, err
	}
	if task.Status != StatusStopped && task.Status != StatusFailed {
		return nil, errors.New("only a stopped or failed task can continue")
	}
	if len(logins) != len(task.Spec.Logins) {
		return nil, ErrNotFound
	}
	if err := checkWritable(&task.Spec, logins); err != nil {
		return nil, err
	}
	if err := m.launch(id, logins); err != nil {
		return nil, err
	}
	return m.Task(id)
}

func (m *Manager) launch(id string, logins []Login) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closed:
		return errors.New("the server is shutting down")
	case m.active[id] != nil:
		return errors.New("the task is already running")
	case len(m.active) >= maxRunningTasks:
		return errBusy
	}
	task, steps, err := m.store.task(id)
	if err != nil {
		return err
	}
	if task.Status == StatusDone {
		return errors.New("the task is already done")
	}
	if err := m.store.finishTask(id, StatusRunning, nil); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background()) // a task outlives the request that starts it
	active := &activeTask{cancel: cancel, done: make(chan struct{}), spec: &task.Spec, live: &live{}}
	m.active[id] = active
	r := &runner{manager: m, id: id, spec: &task.Spec, steps: steps, logins: logins, live: active.live}
	go func() {
		defer close(active.done)
		defer cancel()
		status, err := r.run(ctx)
		if storeErr := m.store.finishTask(id, status, err); storeErr != nil {
			log.WithError(storeErr).Error("Failed to store the result of a task")
		}
		m.mu.Lock()
		delete(m.active, id)
		m.mu.Unlock()
	}()
	return nil
}

func (m *Manager) running(id string) *activeTask {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active[id]
}

// Stop cancels a running task and waits for it to end.
func (m *Manager) Stop(id string) {
	if active := m.running(id); active != nil {
		active.cancel()
		<-active.done
	}
}

// StopWrites stops the tasks that write through a login and turns off the
// schedules that would.
func (m *Manager) StopWrites(access string) error {
	m.mu.Lock()
	ids := []string{}
	for id, active := range m.active {
		if active.spec.writesTo(access) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Stop(id)
	}
	return m.pauseWrites(access)
}

func (s *Spec) writesTo(access string) bool {
	return slices.ContainsFunc(s.writes(), func(i int) bool { return s.Logins[i].Access == access })
}

// Delete removes a task that is not running. Its backups stay.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[id] != nil {
		return errors.New("stop the task before deleting it")
	}
	return m.store.deleteTask(id)
}

// Task returns a task with its steps.
func (m *Manager) Task(id string) (*Task, error) {
	active := m.running(id)
	task, _, err := m.store.task(id)
	if err == nil && active != nil {
		err = m.follow(task, active)
	}
	return task, err
}

// Visible reports whether the logins cover everything the task, backup, or
// schedule belongs to.
func (m *Manager) Visible(id string, access []string) bool { return m.store.visible(id, access) }

// Tasks lists the latest tasks of the given logins without their steps.
func (m *Manager) Tasks(access []string, kinds []Kind) ([]*Task, error) {
	query := m.store.owned(access)
	if len(kinds) > 0 {
		query = query.Where("kind IN ?", kinds)
	}
	var rows []taskRow
	if err := query.Order("created_at DESC").Limit(maxListedTasks).Find(&rows).Error; err != nil {
		return nil, err
	}
	tasks := make([]*Task, 0, len(rows))
	for i := range rows {
		if task, err := m.store.toTask(&rows[i]); err == nil { // fails after the encryption key was replaced
			tasks = append(tasks, task)
		}
	}
	return tasks, nil
}

// Backups lists the stored backups of the given logins.
func (m *Manager) Backups(access []string) ([]*Backup, error) {
	var rows []backupRow
	if err := m.store.owned(access).Order("created_at DESC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	backups := make([]*Backup, 0, len(rows))
	for i := range rows {
		if backup, err := m.store.toBackup(&rows[i]); err == nil {
			backups = append(backups, backup)
		}
	}
	return backups, nil
}

// OpenBackup opens a stored backup for reading.
func (m *Manager) OpenBackup(id string) (*Backup, *os.File, error) {
	var row backupRow
	if err := m.store.db.Where("id = ?", id).First(&row).Error; err != nil {
		return nil, nil, ErrNotFound
	}
	backup, err := m.store.toBackup(&row)
	if err != nil {
		return nil, nil, err
	}
	file, err := os.Open(m.store.backupPath(row.ID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.New("the backup file is missing on the WhoDB server")
	}
	return backup, file, err
}

// DeleteBackup removes a backup and its file.
func (m *Manager) DeleteBackup(id string) error { return m.store.deleteBackup(id) }

// upload is a backup file that arrives in parts.
type upload struct {
	mu     sync.Mutex
	file   *os.File
	path   string
	size   int64
	backup *Backup
	expiry *time.Timer
}

const (
	uploadIdleTime = 15 * time.Minute
	maxUploads     = 4
)

func (u *upload) discard() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.expiry.Stop()
	if u.file != nil {
		_ = u.file.Close()
		_ = os.Remove(u.path)
		u.file = nil
	}
}

// StartUpload prepares receiving a backup file for a login.
func (m *Manager) StartUpload(login *Login, database string) (string, error) {
	id, err := newID()
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || len(m.uploads) >= maxUploads {
		return "", errBusy
	}
	path := m.store.backupPath(id) + partialSuffix
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the name is a random ID
	if err != nil {
		return "", err
	}
	u := &upload{file: file, path: path, backup: &Backup{ID: id, Login: login.info(), Database: database, Uploaded: true}}
	u.expiry = time.AfterFunc(uploadIdleTime, func() { m.CancelUpload(id) })
	m.uploads[id] = u
	return id, nil
}

// CancelUpload drops an unfinished upload.
func (m *Manager) CancelUpload(id string) {
	m.mu.Lock()
	u := m.uploads[id]
	delete(m.uploads, id)
	m.mu.Unlock()
	if u != nil {
		u.discard()
	}
}

// CancelUploadFor is CancelUpload for whoever holds the login of the upload.
func (m *Manager) CancelUploadFor(id string, access []string) error {
	if _, err := m.upload(id, access); err != nil {
		return err
	}
	m.CancelUpload(id)
	return nil
}

func (m *Manager) upload(id string, access []string) (*upload, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.uploads[id]
	if u == nil || !slices.Contains(access, u.backup.Login.Access) {
		return nil, ErrNotFound
	}
	return u, nil
}

// WriteUpload stores the part that starts at offset. A part may be sent again
// after a broken connection.
func (m *Manager) WriteUpload(id string, access []string, offset int64, part io.Reader) error {
	u, err := m.upload(id, access)
	if err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file == nil {
		return ErrNotFound
	}
	if offset < 0 || offset > u.size {
		return errors.New("the parts have to arrive in order")
	}
	u.expiry.Reset(uploadIdleTime)
	written, err := io.Copy(&spaceGuard{w: io.NewOffsetWriter(u.file, offset), path: u.path}, part)
	if err != nil {
		return err
	}
	u.size = max(u.size, offset+written)
	return nil
}

// FinishUpload checks the file and adds it to the backups.
func (m *Manager) FinishUpload(id string, access []string) (*Backup, error) {
	u, err := m.upload(id, access)
	if err != nil {
		return nil, err
	}
	defer m.CancelUpload(id)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.file == nil {
		return nil, ErrNotFound
	}
	magic := make([]byte, 5)
	file, err := os.Open(u.path)
	if err != nil {
		return nil, err
	}
	_, err = io.ReadFull(file, magic)
	_ = file.Close()
	if err != nil || string(magic) != "PGDMP" {
		return nil, errors.New("this is not a backup in PostgreSQL's custom format; run .sql files on the scratchpad or import them")
	}
	if err := u.file.Close(); err != nil {
		return nil, err
	}
	u.file = nil
	u.backup.Bytes = u.size
	if err := m.store.addBackup(u.backup); err != nil {
		_ = os.Remove(u.path)
		return nil, err
	}
	return u.backup, nil
}
