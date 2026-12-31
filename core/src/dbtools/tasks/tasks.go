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

// Package tasks runs server tools in the background, one database after the
// other, keeps the backups they make, and starts them on a schedule.
package tasks

import (
	"errors"
	"slices"
	"time"

	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/source"
)

var (
	// ErrNotFound is returned for anything that does not exist or that the
	// caller holds no matching connection for.
	ErrNotFound = errors.New("not found")
	// ErrReadOnly rejects writing to a connection locked as read-only.
	ErrReadOnly = errors.New("the target connection is locked as read-only")

	errBusy         = errors.New("too many tasks are running, wait for one to finish")
	errNotSupported = errors.New("these tools are not supported for this type of database")
)

// Kind is what a task does.
type Kind string

// The kinds of tasks.
const (
	KindBackup   Kind = "BACKUP"
	KindRestore  Kind = "RESTORE"
	KindClone    Kind = "CLONE"
	KindSync     Kind = "SYNC"
	KindScript   Kind = "SCRIPT"
	KindSearch   Kind = "SEARCH"
	KindMaintain Kind = "MAINTAIN"
)

// Status is the state of a task.
type Status string

// The states of a task.
const (
	StatusRunning Status = "RUNNING"
	StatusStopped Status = "STOPPED"
	StatusFailed  Status = "FAILED"
	StatusDone    Status = "DONE"
)

// State is the state of one step.
type State string

// The states of a step. A step with warnings did its work, but not all of it.
const (
	StatePending State = "PENDING"
	StateRunning State = "RUNNING"
	StateDone    State = "DONE"
	StateWarning State = "WARNING"
	StateSkipped State = "SKIPPED"
	StateFailed  State = "FAILED"
	StateStopped State = "STOPPED"
)

// The codes that explain the outcome of a step.
const (
	CodeCreated       = "created"
	CodeSame          = "same"
	CodeDifferent     = "different"
	CodeMissingTarget = "missingTarget"
	CodeEarlierFailed = "earlierFailed"
)

// Login is a connection of a browser session or of a schedule.
type Login struct {
	ConnectionID string
	Label        string
	Credentials  *source.Credentials
}

// LoginInfo describes a login without giving access to it.
type LoginInfo struct {
	Access       string `json:"access"`
	ConnectionID string `json:"connectionId"`
	Label        string `json:"label"`
}

// Item is the work for one database. Target is the database written to by a
// clone, restore, or sync.
type Item struct {
	Login    int    `json:"login"`
	Database string `json:"database"`
	Target   string `json:"target,omitempty"`
	// Create makes the target database first.
	Create bool `json:"create,omitempty"`
}

// Spec describes a task. A clone or sync reads from the first login and writes
// to the last one.
type Spec struct {
	Kind   Kind        `json:"kind"`
	Logins []LoginInfo `json:"logins"`
	Items  []Item      `json:"items,omitempty"`
	// All replaces Items with every database when the task starts.
	All bool `json:"all,omitempty"`

	SchemaOnly bool   `json:"schemaOnly,omitempty"`
	Plain      bool   `json:"plain,omitempty"`
	KeepOwners bool   `json:"keepOwners,omitempty"`
	BackupID   string `json:"backupId,omitempty"`

	// A sync that neither changes the structure nor writes data only compares.
	Structure bool          `json:"structure,omitempty"`
	Data      *jobs.Options `json:"data,omitempty"`
	// Confirmed allows deleting rows and structure changes that lose data.
	Confirmed bool `json:"confirmed,omitempty"`

	Script      string             `json:"script,omitempty"`
	Mode        dbtools.ScriptMode `json:"mode,omitempty"`
	StopOnError bool               `json:"stopOnError,omitempty"`

	Term  string `json:"term,omitempty"`
	Exact bool   `json:"exact,omitempty"`

	Action dbtools.MaintenanceAction `json:"action,omitempty"`
	Schema string                    `json:"schema,omitempty"`
	Table  string                    `json:"table,omitempty"`

	ScheduleID string `json:"scheduleId,omitempty"`
	// KeepLast is how many backups a schedule keeps of each database.
	KeepLast int `json:"keepLast,omitempty"`
}

// writes lists the logins the task changes something through.
func (s *Spec) writes() []int {
	switch s.Kind {
	case KindRestore, KindClone, KindMaintain:
		return []int{len(s.Logins) - 1}
	case KindSync:
		if s.Structure || s.Data != nil {
			return []int{len(s.Logins) - 1}
		}
	case KindScript:
		if s.Mode == dbtools.ScriptTransaction || s.Mode == dbtools.ScriptSeparate {
			written := []int{}
			for i := range s.Items {
				if !slices.Contains(written, s.Items[i].Login) {
					written = append(written, s.Items[i].Login)
				}
			}
			return written
		}
	}
	return nil
}

func (s *Spec) validate() error {
	if len(s.Logins) == 0 || len(s.Items) == 0 && !s.All {
		return errors.New("choose at least one database")
	}
	targets := map[string]bool{}
	for i := range s.Items {
		item := &s.Items[i]
		if item.Login < 0 || item.Login >= len(s.Logins) || item.Database == "" {
			return errors.New("choose a connection and a database")
		}
		if s.Kind == KindClone || s.Kind == KindSync || s.Kind == KindRestore {
			if item.Target == "" {
				return errors.New("choose a target database")
			}
			if targets[item.Target] {
				return errors.New("two sources would be written to the same target database: " + item.Target)
			}
			targets[item.Target] = true
		}
	}
	switch s.Kind {
	case KindBackup, KindSearch, KindMaintain, KindRestore, KindClone, KindScript:
		if s.All && s.Kind != KindBackup {
			return errors.New("choose the databases one by one")
		}
	case KindSync:
		if s.Data != nil {
			if err := s.Data.Validate(); err != nil {
				return err
			}
			if s.Data.Triggers == "" && (s.Data.Update || s.Data.Insert || s.Data.Delete) {
				return errors.New("choose whether triggers run in the target")
			}
			if s.Data.Delete && !s.Confirmed {
				return errors.New("deleting rows has to be confirmed")
			}
		}
	default:
		return errors.New("unknown kind of task")
	}
	switch s.Kind {
	case KindSearch:
		if len(s.Term) < 2 {
			return errors.New("enter at least two characters to search for")
		}
	case KindScript:
		if !slices.Contains([]dbtools.ScriptMode{dbtools.ScriptDryRun, dbtools.ScriptTransaction, dbtools.ScriptSeparate}, s.Mode) {
			return errors.New("choose how the script runs")
		}
	}
	return nil
}

// Counts sums up what a sync found and did in one database.
type Counts struct {
	Structure int   `json:"structure"`
	ToInsert  int64 `json:"toInsert"`
	ToUpdate  int64 `json:"toUpdate"`
	Extra     int64 `json:"extra"`
	Inserted  int64 `json:"inserted"`
	Updated   int64 `json:"updated"`
	Deleted   int64 `json:"deleted"`
}

// Step is the progress of one item.
type Step struct {
	Item
	State State    `json:"state"`
	Code  string   `json:"code,omitempty"`
	Error string   `json:"error,omitempty"`
	Notes []string `json:"notes,omitempty"`

	Bytes     int64                  `json:"bytes,omitempty"`
	BackupID  string                 `json:"backupId,omitempty"`
	SyncJobID string                 `json:"syncJobId,omitempty"`
	Counts    *Counts                `json:"counts,omitempty"`
	Results   []dbtools.ScriptResult `json:"results,omitempty"`
	Search    *dbtools.ValueSearch   `json:"search,omitempty"`

	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`

	// Progress is nil unless the step is running.
	Progress *Progress `json:"-"`
}

// Task is a snapshot of a task.
type Task struct {
	ID        string
	Status    Status
	Error     string
	Spec      Spec
	Steps     []Step
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Backup is a stored backup file.
type Backup struct {
	ID         string    `json:"-"`
	Login      LoginInfo `json:"login"`
	Database   string    `json:"database"`
	Plain      bool      `json:"plain"`
	SchemaOnly bool      `json:"schemaOnly"`
	Uploaded   bool      `json:"uploaded"`
	ScheduleID string    `json:"-"`
	Bytes      int64     `json:"bytes"`
	CreatedAt  time.Time `json:"-"`
}

// FileName suggests a name for the downloaded file.
func (b *Backup) FileName() string {
	extension := ".dump"
	if b.Plain {
		extension = ".sql.gz"
	}
	return b.Database + "-" + b.CreatedAt.UTC().Format("20060102-150405") + extension
}
