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

// Package dbtools defines the server tools a database plugin can offer:
// backups, monitoring, maintenance, access control, searches, and scripts.
package dbtools

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/clidey/whodb/core/src/engine"
)

var (
	// ErrProgramMissing reports that the server lacks the backup programs.
	ErrProgramMissing = errors.New("pg_dump and pg_restore are not installed on the WhoDB server")
	// ErrStatementsUnavailable reports that the server collects no statistics.
	ErrStatementsUnavailable = errors.New("pg_stat_statements is not loaded on this server")
)

// Driver is implemented by database plugins that offer server tools. Every
// method opens its own connection to the database the config points at.
type Driver interface {
	Databases(ctx context.Context, config *engine.PluginConfig) ([]Database, error)
	// CreateDatabase creates an empty database that sorts and encodes text like
	// the given one.
	CreateDatabase(ctx context.Context, config *engine.PluginConfig, name string, like *Database) error
	DropDatabase(ctx context.Context, config *engine.PluginConfig, name string) error

	Dump(ctx context.Context, config *engine.PluginConfig, options DumpOptions, w io.Writer) error
	// Restore loads a custom format dump and returns the errors it skipped.
	Restore(ctx context.Context, config *engine.PluginConfig, options RestoreOptions, r io.Reader) (warnings []string, err error)

	Activity(ctx context.Context, config *engine.PluginConfig) (*Activity, error)
	// EndSession cancels the query of a session or closes the session. It
	// reports false when that session has already ended.
	EndSession(ctx context.Context, config *engine.PluginConfig, pid int, startedAt string, terminate bool) (bool, error)

	Health(ctx context.Context, config *engine.PluginConfig) (*Health, error)
	// Maintain returns what the server skipped, such as tables of other owners.
	Maintain(ctx context.Context, config *engine.PluginConfig, action MaintenanceAction, schema, table string) (warnings []string, err error)

	Statements(ctx context.Context, config *engine.PluginConfig, order StatementOrder) (*StatementStats, error)
	EnableStatements(ctx context.Context, config *engine.PluginConfig) error
	ResetStatements(ctx context.Context, config *engine.PluginConfig) error
	// Explain returns the plan of one query. Analyze runs the query in a
	// read-only transaction to measure it.
	Explain(ctx context.Context, config *engine.PluginConfig, query string, analyze bool) (string, error)

	Roles(ctx context.Context, config *engine.PluginConfig) ([]Role, error)
	// PlanRoleChange returns the statements of a change in order.
	PlanRoleChange(ctx context.Context, config *engine.PluginConfig, change *RoleChange) ([]RoleStatement, error)
	// ApplyRoleChange returns the warnings of grants that had no effect.
	ApplyRoleChange(ctx context.Context, config *engine.PluginConfig, statements []RoleStatement) (warnings []string, err error)

	SearchNames(ctx context.Context, config *engine.PluginConfig, term string, limit int) ([]NameMatch, error)
	SearchValues(ctx context.Context, config *engine.PluginConfig, term string, exact bool) (*ValueSearch, error)

	RunScript(ctx context.Context, config *engine.PluginConfig, script string, mode ScriptMode) ([]ScriptResult, error)
}

// Database describes one database of a server.
type Database struct {
	Name      string
	Owner     string
	Bytes     int64 // -1 when the login may not read it
	Encoding  string
	Collate   string
	CType     string
	Provider  string // c, i, or b
	Locale    string // locale of a provider other than c
	Current   bool
	CanAccess bool
}

// DumpOptions controls a backup.
type DumpOptions struct {
	// Plain writes gzipped SQL instead of the format Restore reads.
	Plain      bool
	SchemaOnly bool
}

// RestoreOptions controls loading a backup.
type RestoreOptions struct {
	// Replace drops the objects of the backup first, all in one transaction.
	Replace bool
	// KeepOwners restores owners and privileges, which need the same roles.
	KeepOwners bool
}

// Activity is what a server is doing right now.
type Activity struct {
	Version        string
	StartedAt      time.Time
	Connections    int
	MaxConnections int
	CacheHitRatio  float64 // 0 to 1
	// Limited is set when the login may not see the queries of others.
	Limited  bool
	Sessions []Session
}

// Session is one connection to a server.
type Session struct {
	PID         int
	StartedAt   string // exact start, which tells reused process IDs apart
	User        string
	Database    string
	Application string
	Client      string
	State       string
	Wait        string
	Query       string
	// Seconds is how long the current query, or the idle transaction, has run.
	Seconds   float64
	BlockedBy []int
	Own       bool
}

// Health is what needs attention in one database.
type Health struct {
	Bytes int64
	// WraparoundPercent is how much of the transaction ID range is used up.
	WraparoundPercent float64
	StatsSince        *time.Time
	Tables            []TableHealth
	Indexes           []IndexIssue
	ForeignKeys       []ForeignKeyIssue
	Sequences         []SequenceIssue
}

// TableHealth is the size and upkeep of a table.
type TableHealth struct {
	Schema      string
	Name        string
	Rows        int64
	Bytes       int64
	IndexBytes  int64
	DeadRows    int64
	LastVacuum  *time.Time
	LastAnalyze *time.Time
	NeedsVacuum bool
}

// IndexIssue is an index that costs more than it helps.
type IndexIssue struct {
	Schema string
	Table  string
	Name   string
	Bytes  int64
	// Code is unused, duplicate, or invalid.
	Code string
	// Twin is the index that does the same work.
	Twin       string
	Definition string
	Fix        string
}

// ForeignKeyIssue is a foreign key without an index on its columns.
type ForeignKeyIssue struct {
	Schema  string
	Table   string
	Name    string
	Columns []string
	Fix     string
}

// SequenceIssue is a sequence close to its last value.
type SequenceIssue struct {
	Schema  string
	Name    string
	Last    int64
	Max     int64
	Percent float64
}

// MaintenanceAction is one kind of upkeep.
type MaintenanceAction string

// The maintenance actions.
const (
	MaintainVacuum  MaintenanceAction = "VACUUM"
	MaintainAnalyze MaintenanceAction = "ANALYZE"
	MaintainReindex MaintenanceAction = "REINDEX"
)

// StatementOrder sorts statement statistics.
type StatementOrder string

// The statement orders.
const (
	OrderTotalTime StatementOrder = "TOTAL_TIME"
	OrderMeanTime  StatementOrder = "MEAN_TIME"
	OrderCalls     StatementOrder = "CALLS"
)

// StatementStats lists the most expensive statements of a database.
type StatementStats struct {
	// Installed reports whether the extension exists in this database, and
	// Loaded whether the server collects statistics at all.
	Installed  bool
	Loaded     bool
	Statements []Statement
}

// Statement is the statistics of one normalized query.
type Statement struct {
	Query       string
	User        string
	Calls       int64
	TotalMillis float64
	MeanMillis  float64
	MaxMillis   float64
	Rows        int64
	// Share is the part of the total time of this database, 0 to 1.
	Share         float64
	CacheHitRatio float64
}

// Role is a login or group of a server.
type Role struct {
	Name            string
	Login           bool
	Superuser       bool
	CreateDatabase  bool
	CreateRole      bool
	Replication     bool
	ConnectionLimit int
	ValidUntil      *time.Time
	MemberOf        []string
	OwnsDatabases   []string
	Current         bool
}

// RoleAction is what a RoleChange does.
type RoleAction string

// The role actions.
const (
	RoleCreate   RoleAction = "CREATE"
	RolePassword RoleAction = "PASSWORD"
	RoleGrant    RoleAction = "GRANT"
	RoleRevoke   RoleAction = "REVOKE"
	RoleDrop     RoleAction = "DROP"
)

// AccessLevel is a preset of privileges on a database.
type AccessLevel string

// The access levels.
const (
	AccessRead  AccessLevel = "READ"
	AccessWrite AccessLevel = "WRITE"
)

// RoleChange describes one change to a role.
type RoleChange struct {
	Action    RoleAction
	Role      string
	Password  string
	Databases []string
	Access    AccessLevel
}

// RoleStatement is one statement of a role change.
type RoleStatement struct {
	Database string
	SQL      string
	// Shown is the SQL without secrets.
	Shown string
}

// NameMatch is an object whose name contains a search term.
type NameMatch struct {
	Kind   string // table, view, column, function, or index
	Schema string
	Table  string
	Name   string
	Type   string
}

// ValueSearch is the outcome of searching the rows of one database.
type ValueSearch struct {
	Tables  int
	Matches []ValueMatch
	// Skipped names tables that could not be searched, with the reason.
	Skipped []string
}

// ValueMatch is a table column holding the value.
type ValueMatch struct {
	Schema string
	Table  string
	Column string
	// Rows are the first matching rows as JSON.
	Rows []string
}

// ScriptMode is how a script runs.
type ScriptMode string

// The script modes. A dry run rolls back whatever it did.
const (
	ScriptDryRun      ScriptMode = "DRY_RUN"
	ScriptTransaction ScriptMode = "TRANSACTION"
	ScriptSeparate    ScriptMode = "SEPARATE"
	ScriptReadOnly    ScriptMode = "READ_ONLY"
)

// ScriptResult is the outcome of one statement.
type ScriptResult struct {
	Command   string
	Columns   []string
	Rows      [][]*string
	Truncated bool
}
