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
package jobs

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/engine"
	"github.com/clidey/whodb/core/src/log"
)

const maxRunningJobs = 4

var (
	// ErrReadOnlyTarget rejects writing to a connection locked as read-only.
	ErrReadOnlyTarget = errors.New("the target connection is locked as read-only")
	// ErrSameDatabase rejects a sync of a database with itself.
	ErrSameDatabase = errors.New("source and target are the same database")
	// ErrStale reports that a preview no longer matches the databases.
	ErrStale = errors.New("the structure changed since the preview, compare again")
	// ErrConfirmation reports a missing confirmation for a destructive sync.
	ErrConfirmation = errors.New("type the name of the target database to confirm")
)

// Side is a resolved connection to one database of a sync.
type Side struct {
	// Access identifies the login behind the connection without its secrets.
	// Whoever holds the same login may see and continue the job.
	Access       string
	ConnectionID string
	Label        string
	Database     string
	ReadOnly     bool
	Driver       dbsync.Driver
	Config       *engine.PluginConfig
}

// SideInfo describes a side without giving access to it.
type SideInfo struct {
	Access       string `json:"access"`
	ConnectionID string `json:"connectionId"`
	Label        string `json:"label"`
	Database     string `json:"database"`
}

// Relation links tables that no foreign key connects.
type Relation struct {
	Schema     string   `json:"schema"`
	Table      string   `json:"table"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
}

// SubsetRequest selects some rows of one table and everything they refer to.
type SubsetRequest struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Where  string `json:"where"`
	// ChildDepth is how many levels of rows referring to them come along.
	ChildDepth int        `json:"childDepth"`
	Relations  []Relation `json:"relations,omitempty"`
}

// Options controls what a sync writes.
type Options struct {
	Insert bool `json:"insert"`
	Update bool `json:"update"`
	Delete bool `json:"delete"`
	Backup bool `json:"backup"`
	// Triggers is what to do with tables that have active triggers.
	Triggers TriggerPolicy `json:"triggers,omitempty"`
	// Tables limits writing to these table IDs. Empty means all.
	Tables []string `json:"tables,omitempty"`
}

// TriggerPolicy says how to write to a table with active triggers.
type TriggerPolicy string

// The trigger policies. There is no default: triggers may have effects
// outside the database.
const (
	TriggersRun     TriggerPolicy = "RUN"
	TriggersDisable TriggerPolicy = "DISABLE"
	TriggersSkip    TriggerPolicy = "SKIP"
)

// Request describes a sync.
type Request struct {
	Items    []string       `json:"items,omitempty"`
	PlanHash string         `json:"planHash,omitempty"`
	Tables   []TableRequest `json:"tables,omitempty"`
	Subset   *SubsetRequest `json:"subset,omitempty"`
	// Write starts writing right after the comparison, without a stop.
	Write *Options `json:"write,omitempty"`
	// Confirmed is set once the caller has typed the target database's name.
	Confirmed bool `json:"confirmed"`
}

type jobPayload struct {
	Source  SideInfo `json:"source"`
	Target  SideInfo `json:"target"`
	Request Request  `json:"request"`
	Options *Options `json:"options,omitempty"`
	// Statements is the plan as approved, fixed before the first one runs.
	Statements   []dbsync.Statement `json:"statements,omitempty"`
	StatementsOK int                `json:"statementsOk"`
	BeforeDone   bool               `json:"beforeDone"`
	CompareReady bool               `json:"compareReady"`
}

type tableState struct {
	row  tableRow
	plan *tablePlan
}

// Table is the progress of one table.
type Table struct {
	Ordinal   int
	Schema    string
	Name      string
	State     string
	Error     string
	Keyed     bool
	Blocked   string
	Triggers  []string
	Backup    string
	Notes     []Note
	CanInsert bool
	CanUpdate bool
	CanDelete bool
	IsOwner   bool
	Counts
}

// Job is a snapshot of a sync job.
type Job struct {
	ID             string
	Status         Status
	Stage          Stage
	Error          string
	Source         SideInfo
	Target         SideInfo
	Request        Request
	Options        *Options
	Statements     int
	StatementsDone int
	Tables         []Table
	// Progress is nil unless the job is running.
	Progress  *Progress
	CreatedAt time.Time
	UpdatedAt time.Time
}

type activeJob struct {
	cancel context.CancelFunc
	done   chan struct{}
	target string
	live   *live
}

// Manager owns the job store and the jobs running in this process.
type Manager struct {
	store  *store
	mu     sync.Mutex
	active map[string]*activeJob
	closed bool
}

// Open opens the job store in dataDir.
func Open(dataDir, encryptionKey string) (*Manager, error) {
	s, err := openStore(dataDir, encryptionKey)
	if err != nil {
		return nil, err
	}
	return &Manager{store: s, active: map[string]*activeJob{}}, nil
}

var (
	sharedMu sync.Mutex
	shared   *Manager
)

// Shared returns the manager of this process, opening it on first use.
func Shared(dataDir, encryptionKey string) (*Manager, error) {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared == nil {
		manager, err := Open(dataDir, encryptionKey)
		if err != nil {
			return nil, err
		}
		shared = manager
	}
	return shared, nil
}

// CloseShared closes the manager of this process if it was opened.
func CloseShared() {
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if shared != nil {
		shared.Close()
		shared = nil
	}
}

// Close stops every running job and waits until its progress is stored.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	running := slices.Collect(maps.Values(m.active))
	m.mu.Unlock()
	for _, job := range running {
		job.cancel()
	}
	for _, job := range running {
		<-job.done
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

func (s Side) info() SideInfo {
	return SideInfo{Access: s.Access, ConnectionID: s.ConnectionID, Label: s.Label, Database: s.Database}
}

// Start creates a job and runs it. A request without Write stops after the
// comparison and waits for Write.
func (m *Manager) Start(source, target Side, request Request) (*Job, error) {
	if (len(request.Items) > 0 || request.Write != nil) && target.ReadOnly {
		return nil, ErrReadOnlyTarget
	}
	if len(request.Items) == 0 && len(request.Tables) == 0 && request.Subset == nil {
		return nil, errors.New("nothing is selected")
	}
	if request.Write != nil {
		if err := request.Write.Validate(); err != nil {
			return nil, err
		}
		if request.Write.Delete && !request.Confirmed {
			return nil, ErrConfirmation
		}
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	payload := &jobPayload{Source: source.info(), Target: target.info(), Request: request, Options: request.Write}
	row := &jobRow{ID: id, SourceAccess: source.Access, TargetAccess: target.Access, Status: StatusStopped, Stage: StageCompare}
	if len(request.Items) > 0 {
		row.Stage = StageStructure
	}
	if err := m.store.createJob(row, payload); err != nil {
		return nil, err
	}
	if err := m.launch(id, source, target, nil); err != nil {
		_ = m.store.deleteJob(id)
		return nil, err
	}
	return m.Job(id)
}

// Validate checks that the options write something.
func (o *Options) Validate() error {
	if !o.Insert && !o.Update && !o.Delete {
		return errors.New("choose at least one kind of change to write")
	}
	switch o.Triggers {
	case "", TriggersRun, TriggersDisable, TriggersSkip:
		return nil
	}
	return fmt.Errorf("unknown trigger policy %q", o.Triggers)
}

// Write writes the differences a comparison found.
func (m *Manager) Write(id string, source, target Side, options Options, confirmation string) (*Job, error) {
	if target.ReadOnly {
		return nil, ErrReadOnlyTarget
	}
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if options.Delete && confirmation != target.Database {
		return nil, ErrConfirmation
	}
	row, _, err := m.store.job(id)
	if err != nil {
		return nil, err
	}
	if row.Status != StatusReady {
		return nil, errors.New("the comparison is not ready to be written")
	}
	tables, err := m.store.tables(id)
	if err != nil {
		return nil, err
	}
	if options.Triggers == "" {
		for _, table := range tables {
			if options.writes(table) && len(table.plan.Triggers) > 0 {
				return nil, fmt.Errorf("%s has active triggers; choose whether they run", table.plan.Target.ID())
			}
		}
	}
	if err := m.launch(id, source, target, &options); err != nil {
		return nil, err
	}
	return m.Job(id)
}

func (o *Options) includes(table string) bool {
	return len(o.Tables) == 0 || slices.Contains(o.Tables, table)
}

// writes reports whether the options leave work for the table.
func (o *Options) writes(table *tableState) bool {
	if !o.includes(table.plan.Target.ID()) {
		return false
	}
	counts := &table.row.Counts
	return (o.Insert && counts.ToInsert > 0) || (o.Update && counts.ToUpdate > 0) || (o.Delete && counts.Extra > 0)
}

// Resume continues a stopped or failed job.
func (m *Manager) Resume(id string, source, target Side) (*Job, error) {
	row, payload, err := m.store.job(id)
	if err != nil {
		return nil, err
	}
	if row.Status != StatusStopped && row.Status != StatusFailed {
		return nil, errors.New("only a stopped or failed sync can continue")
	}
	if (payload.Options != nil || row.Stage == StageStructure) && target.ReadOnly {
		return nil, ErrReadOnlyTarget
	}
	if err := m.launch(id, source, target, nil); err != nil {
		return nil, err
	}
	return m.Job(id)
}

func (m *Manager) launch(id string, source, target Side, options *Options) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closed:
		return errors.New("the server is shutting down")
	case m.active[id] != nil:
		return errors.New("the sync is already running")
	case len(m.active) >= maxRunningJobs:
		return errors.New("too many syncs are running, wait for one to finish")
	}
	// Re-read under the lock: a second request may have changed the job since.
	row, payload, err := m.store.job(id)
	if err != nil {
		return err
	}
	stage := row.Stage
	if options != nil {
		if row.Status != StatusReady {
			return errors.New("the comparison is not ready to be written")
		}
		payload.Options = options
		stage = StageWrite
		if err := m.store.savePayload(id, payload); err != nil {
			return err
		}
	}
	if err := m.store.updateJob(id, map[string]any{"status": StatusRunning, "stage": stage, "error": nil}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background()) // a job outlives the request that starts it
	active := &activeJob{cancel: cancel, done: make(chan struct{}), target: target.ConnectionID, live: &live{started: time.Now(), first: stage}}
	m.active[id] = active
	r := &runner{store: m.store, id: id, stage: stage, payload: payload, source: source, target: target, salt: m.maskSalt(target), live: active.live}
	go func() {
		defer close(active.done)
		defer cancel()
		status, err := r.run(ctx)
		values := map[string]any{"status": status, "stage": r.stage, "error": m.store.sealError(err)}
		if updateErr := m.store.updateJob(id, values); updateErr != nil {
			log.WithError(updateErr).Error("Failed to store the result of a sync job")
		}
		m.mu.Lock()
		delete(m.active, id)
		m.mu.Unlock()
	}()
	return nil
}

// maskSalt stays the same for a target, so repeated syncs mask values alike.
func (m *Manager) maskSalt(target Side) string {
	mac := hmac.New(sha256.New, []byte(m.store.key))
	mac.Write([]byte("sync-mask\x00" + target.Access + "\x00" + target.Database))
	return hex.EncodeToString(mac.Sum(nil))
}

// Stop cancels a running job and waits for it to end.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	active := m.active[id]
	m.mu.Unlock()
	if active == nil {
		return nil
	}
	active.cancel()
	<-active.done
	return nil
}

// Wait returns a job once it is no longer running. Ending ctx stops the job.
func (m *Manager) Wait(ctx context.Context, id string) (*Job, error) {
	m.mu.Lock()
	active := m.active[id]
	m.mu.Unlock()
	if active != nil {
		select {
		case <-active.done:
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), m.Stop(id))
		}
	}
	return m.Job(id)
}

// StopTarget stops the jobs writing through a connection.
func (m *Manager) StopTarget(connectionID string) {
	m.mu.Lock()
	ids := []string{}
	for id, active := range m.active {
		if active.target == connectionID {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Stop(id)
	}
}

// Delete removes a job that is not running.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[id] != nil {
		return errors.New("stop the sync before deleting it")
	}
	return m.store.deleteJob(id)
}

// Job returns a job with the progress of its tables.
func (m *Manager) Job(id string) (*Job, error) {
	row, payload, err := m.store.job(id)
	if err != nil {
		return nil, err
	}
	job := m.snapshot(row, payload)
	m.mu.Lock()
	active := m.active[id]
	m.mu.Unlock()
	tables, err := m.store.tables(id)
	if err != nil {
		return nil, err
	}
	for _, table := range tables {
		job.Tables = append(job.Tables, Table{
			Ordinal: table.row.Ordinal, Schema: table.plan.Target.Schema, Name: table.plan.Target.Name, State: table.row.State,
			Error: m.store.openError(table.row.Error), Keyed: len(table.plan.Source.Key) > 0, Blocked: table.plan.Blocked,
			Triggers: table.plan.Triggers, Backup: table.plan.Backup, Notes: table.plan.Notes, Counts: table.row.Counts,
			CanInsert: table.plan.CanInsert, CanUpdate: table.plan.CanUpdate, CanDelete: table.plan.CanDelete, IsOwner: table.plan.IsOwner,
		})
	}
	if active != nil && row.Status == StatusRunning {
		job.Progress = active.live.progress(row.Stage, payload, tables)
	}
	return job, nil
}

func (m *Manager) snapshot(row *jobRow, payload *jobPayload) *Job {
	return &Job{
		ID: row.ID, Status: row.Status, Stage: row.Stage, Error: m.store.openError(row.Error), Source: payload.Source, Target: payload.Target,
		Request: payload.Request, Options: payload.Options, Statements: len(payload.Statements), StatementsDone: payload.StatementsOK,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

// Jobs lists the latest jobs between any two of the given logins, without
// their tables.
func (m *Manager) Jobs(access []string) ([]*Job, error) {
	var rows []jobRow
	if err := m.store.db.Where("source_access IN ? AND target_access IN ?", access, access).Order("created_at DESC").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	jobs := make([]*Job, 0, len(rows))
	for i := range rows {
		payload := &jobPayload{}
		if err := m.store.open(rows[i].Payload, payload); err != nil {
			continue // written with an encryption key that has since been replaced
		}
		jobs = append(jobs, m.snapshot(&rows[i], payload))
	}
	return jobs, nil
}

// Profile is a saved sync setup.
type Profile struct {
	ID     string   `json:"-"`
	Name   string   `json:"name"`
	Source SideInfo `json:"source"`
	Target SideInfo `json:"target"`
	// Setup is the state of the sync form, opaque to the server.
	Setup string `json:"setup"`
}

// SaveProfile stores a sync setup for whoever holds both logins.
func (m *Manager) SaveProfile(source, target Side, name, setup string) (*Profile, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	profile := &Profile{ID: id, Name: name, Source: source.info(), Target: target.info(), Setup: setup}
	sealed, err := m.store.seal(profile)
	if err != nil {
		return nil, err
	}
	return profile, m.store.db.Create(&profileRow{ID: id, SourceAccess: source.Access, TargetAccess: target.Access, Payload: sealed}).Error
}

// Profiles lists the profiles between any two of the given logins.
func (m *Manager) Profiles(access []string) ([]*Profile, error) {
	var rows []profileRow
	if err := m.store.db.Where("source_access IN ? AND target_access IN ?", access, access).Order("created_at").Limit(200).Find(&rows).Error; err != nil {
		return nil, err
	}
	profiles := make([]*Profile, 0, len(rows))
	for i := range rows {
		profile := &Profile{ID: rows[i].ID}
		if err := m.store.open(rows[i].Payload, profile); err != nil {
			continue // written with an encryption key that has since been replaced
		}
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

// DeleteProfile removes a profile between two of the given logins.
func (m *Manager) DeleteProfile(id string, access []string) error {
	deleted := m.store.db.Where("id = ? AND source_access IN ? AND target_access IN ?", id, access, access).Delete(&profileRow{})
	if deleted.Error == nil && deleted.RowsAffected == 0 {
		return ErrNotFound
	}
	return deleted.Error
}

// DeleteOld removes the jobs that ended a long time ago.
func (m *Manager) DeleteOld() error { return m.store.deleteOldJobs() }
