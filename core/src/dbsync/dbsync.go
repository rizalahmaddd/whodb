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
// Package dbsync compares two databases of the same type and syncs structure
// and data from one to the other as resumable background jobs.
package dbsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/clidey/whodb/core/src/engine"
)

var (
	// ErrForeignKey marks a write rejected because a referenced row is missing.
	ErrForeignKey = errors.New("referenced row is missing")
	// ErrTransient marks a write that may succeed when repeated.
	ErrTransient = errors.New("temporary conflict")
	// ErrTargetBusy reports that another sync is writing to the same database.
	ErrTargetBusy = errors.New("another sync is already writing to this target database")
)

// Driver is implemented by database plugins that support comparing and syncing.
type Driver interface {
	// OpenSync opens a dedicated connection. With readOnly set, the database
	// itself must refuse every write made through the endpoint.
	OpenSync(ctx context.Context, config *engine.PluginConfig, readOnly bool) (Endpoint, error)
	// PlanStructure turns the selected differences into ordered statements.
	PlanStructure(source, target *Structure, items []string) (*Plan, error)
}

// Endpoint is one side of a sync. It is not safe for concurrent use.
type Endpoint interface {
	Close()
	// Identity returns a value that is equal only for the same live database.
	Identity(ctx context.Context) (string, error)
	// Ordering identifies how the database sorts text. Endpoints with equal
	// values walk text keys in the same order.
	Ordering(ctx context.Context) (string, error)
	Structure(ctx context.Context) (*Structure, error)
	Tables(ctx context.Context) ([]TableInfo, error)

	// Boundary returns the key of the n-th row in the range, or nil when the
	// range holds fewer rows.
	Boundary(ctx context.Context, table *TableData, within Range, n int) (Key, error)
	Checksum(ctx context.Context, table *TableData, within Range) (Checksum, error)
	// Hashes returns the row hashes of a range. It reports overflow instead of
	// returning more than limit rows.
	Hashes(ctx context.Context, table *TableData, within Range, limit int) (hashes Hashes, overflow bool, err error)
	// Rows streams a range in batches bounded by row count and size.
	Rows(ctx context.Context, table *TableData, within Range, fn func([]Row) error) error
	// ExistingKeys returns which keys exist, ignoring the table's filter.
	ExistingKeys(ctx context.Context, table *TableData, keys []Key) (map[string]bool, error)
	// LinkedKeys returns the keys of the rows in to whose columns match a row of
	// from that is listed in keys, at most limit of them.
	LinkedKeys(ctx context.Context, from *TableData, fromColumns []string, keys []Key, to *TableData, toColumns []string, limit int) ([]Key, error)
	// Query runs one read and returns at most limit rows.
	Query(ctx context.Context, sql string, limit int) (*QueryResult, error)

	// LockTarget holds the sync lock of the database until the endpoint closes.
	// It MUST live on the connection that writes: a lock lost with its
	// connection then takes the writer down with it.
	LockTarget(ctx context.Context) error
	// PrepareBackup creates the table that keeps replaced and deleted rows.
	PrepareBackup(ctx context.Context, table *TableData, jobID string) (string, error)
	BeginWrite(ctx context.Context, table *TableData, options WriteOptions) (WriteTx, error)
	// AdvanceSequences moves the sequences behind the table past its rows.
	AdvanceSequences(ctx context.Context, table *TableData) error
	// ApplyPlan runs statements in one transaction, except those marked to run
	// outside it. check runs inside the transaction before the first statement.
	ApplyPlan(ctx context.Context, statements []Statement, check func(*Structure) error, progress func(done int)) error
}

// WriteTx is one target transaction covering one chunk.
type WriteTx interface {
	// Hashes reads and, unless the write only inserts, locks the rows.
	Hashes(ctx context.Context, within Range, limit int) (hashes Hashes, overflow bool, err error)
	// LockTable blocks other writers and returns the checksum of the table.
	LockTable(ctx context.Context) (Checksum, error)
	Insert(ctx context.Context, rows []Row) (int64, error)
	Update(ctx context.Context, rows []Row) (int64, error)
	Delete(ctx context.Context, keys []Key) (int64, error)
	DeleteAll(ctx context.Context) (int64, error)
	Commit(ctx context.Context) error
	Rollback()
}

// WriteOptions controls one write transaction.
type WriteOptions struct {
	InsertOnly      bool
	DisableTriggers bool
	BackupTable     string
}

// Key holds the text form of the key columns of one row.
type Key []string

// ID returns a map key for k. Database text never contains a NUL byte.
func (k Key) ID() string {
	size := len(k)
	for _, part := range k {
		size += len(part)
	}
	id := make([]byte, 0, size)
	for i, part := range k {
		if i > 0 {
			id = append(id, 0)
		}
		id = append(id, part...)
	}
	return string(id)
}

// Range selects rows by key: those in Keys when set, otherwise those after
// After up to and including Through. An empty bound is open.
type Range struct {
	After   Key   `json:"after,omitempty"`
	Through Key   `json:"through,omitempty"`
	Keys    []Key `json:"keys,omitempty"`
}

// EmptyChecksum is the checksum of no rows.
var EmptyChecksum = Checksum{Sum: "0"}

// Row is one row read for writing. Values follow the table's columns and hold
// the text form of each value, nil for NULL.
type Row struct {
	Key    Key
	Values []*string
}

// Hashes maps a key ID to its row.
type Hashes map[string]RowHash

// RowHash is the content hash of one row.
type RowHash struct {
	Key  Key
	Hash int64
}

// Checksum identifies the content of a set of rows, whatever their order.
type Checksum struct {
	Rows int64  `json:"rows"`
	Sum  string `json:"sum"`
}

// Checksum sums the hashes the way an endpoint's Checksum does.
func (h Hashes) Checksum() Checksum {
	sum, value := new(big.Int), new(big.Int)
	for _, row := range h {
		sum.Add(sum, value.SetInt64(row.Hash))
	}
	return Checksum{Rows: int64(len(h)), Sum: sum.String()}
}

// QueryResult is a bounded query result in text form.
type QueryResult struct {
	Columns   []string
	Rows      [][]*string
	Truncated bool
}

// MaskKind names a way to hide a value while keeping equal inputs equal.
type MaskKind string

// The supported masks.
const (
	MaskEmail  MaskKind = "email"
	MaskDigits MaskKind = "digits"
	MaskName   MaskKind = "name"
	MaskHash   MaskKind = "hash"
	MaskNull   MaskKind = "null"
)

// Column is a column taking part in a sync, described for one endpoint.
type Column struct {
	Name     string
	Type     string
	NotNull  bool
	Computed bool
	// Identity marks a column the database always generates itself.
	Identity   bool
	HasDefault bool
	// Text marks character types, which are the ones a mask can rewrite.
	Text      bool
	MaxLength int
	Collation string
	Mask      MaskKind
}

// TableData describes how one endpoint reads or writes a table.
type TableData struct {
	Schema  string
	Name    string
	Columns []Column
	Key     []string
	Where   string
	// BytewiseKeys orders text keys by their bytes, for endpoints that sort
	// text differently.
	BytewiseKeys bool
	MaskSalt     string
}

// ForeignKey links columns of a table to another table.
type ForeignKey struct {
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"refSchema"`
	RefTable   string   `json:"refTable"`
	RefColumns []string `json:"refColumns"`
}

// TableInfo describes a table for planning a sync.
type TableInfo struct {
	Schema string
	Name   string
	// EstimatedRows is negative when the table was never analyzed.
	EstimatedRows  int64
	Bytes          int64
	Columns        []Column
	Keys           [][]string
	ForeignKeys    []ForeignKey
	ActiveTriggers []string
	CanSelect      bool
	CanInsert      bool
	CanUpdate      bool
	CanDelete      bool
	IsOwner        bool
}

// ID returns the schema-qualified name of the table.
func (t *TableInfo) ID() string { return TableID(t.Schema, t.Name) }

// ID returns the schema-qualified name of the table.
func (t *TableData) ID() string { return TableID(t.Schema, t.Name) }

// TableID joins a schema and an object name into an unambiguous ID.
func TableID(schema, name string) string {
	if strings.ContainsAny(schema+name, ".\"") {
		return strconv.Quote(schema) + "." + strconv.Quote(name)
	}
	return schema + "." + name
}

// Object is one structural object of a database.
type Object struct {
	ID     string
	Kind   string
	Schema string
	Name   string
	// Table is the ID of the table or view the object belongs to.
	Table string
	// TableName is the plain name of that table, in the object's own schema.
	TableName string
	// Definition is what two databases are compared by, unless Comparable is set.
	Definition string
	// Comparable is the definition without what depends on the server's version.
	Comparable string
	DependsOn  []string
	// Manual explains with a code why the object can only be reported.
	Manual string
	// Detail carries driver-specific data for planning.
	Detail any
}

func (o *Object) comparable() string {
	if o.Comparable != "" {
		return o.Comparable
	}
	return o.Definition
}

// Structure is a snapshot of all structural objects of a database.
type Structure struct {
	Objects map[string]*Object
	// Order lists the object IDs in a stable order.
	Order []string
}

// Fingerprint identifies the content of the snapshot.
func (s *Structure) Fingerprint() string {
	digest := sha256.New()
	for _, id := range s.Order {
		writeField(digest, id)
		writeField(digest, s.Objects[id].Definition)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func writeField(digest hash.Hash, value string) {
	_, _ = io.WriteString(digest, value)
	_, _ = digest.Write([]byte{0})
}

// Statement is one step of a structure plan.
type Statement struct {
	SQL   string   `json:"sql"`
	Items []string `json:"items"`
	// AfterData marks work that is cheaper or safer once rows are loaded.
	AfterData bool `json:"afterData"`
	// OutsideTransaction marks a step the database cannot undo.
	OutsideTransaction bool `json:"outsideTransaction"`
	Destructive        bool `json:"destructive"`
}

// Plan is an ordered set of statements for a selection of differences.
type Plan struct {
	Statements []Statement `json:"statements"`
	// Added lists items included because a selected one needs them.
	Added []string `json:"added"`
	// Mentioned lists objects missing from the target whose names appear in a
	// planned function body, which the database does not track as a dependency.
	Mentioned []string `json:"mentioned"`
	// Skipped lists the chosen items the plan leaves out.
	Skipped []SkippedItem `json:"skipped"`
	Hash    string        `json:"hash"`
}

// SkippedItem is a chosen difference that cannot be synced. Cause is the object
// that has to be synced by hand first, which may be the item itself.
type SkippedItem struct {
	ID     string `json:"id"`
	Cause  string `json:"cause"`
	Reason string `json:"reason"`
}

// SkipsTable reports whether the table with this ID was left out.
func (p *Plan) SkipsTable(id string) bool {
	return slices.ContainsFunc(p.Skipped, func(item SkippedItem) bool { return item.ID == "table:"+id })
}

// Seal sets the hash that ties the plan to the two structures it was made from.
func (p *Plan) Seal(source, target *Structure) {
	digest := sha256.New()
	writeField(digest, source.Fingerprint())
	writeField(digest, target.Fingerprint())
	for i := range p.Statements {
		writeField(digest, p.Statements[i].SQL)
	}
	p.Hash = hex.EncodeToString(digest.Sum(nil))
}

// ChangeKind is the direction of a structural difference.
type ChangeKind string

// The kinds of structural difference, seen from the target.
const (
	ChangeCreate ChangeKind = "create"
	ChangeAlter  ChangeKind = "alter"
	ChangeDrop   ChangeKind = "drop"
)

// Difference is one structural object that differs between two databases.
type Difference struct {
	ID     string
	Kind   string
	Schema string
	Name   string
	Table  string
	Change ChangeKind
	Source string
	Target string
	Manual string
}

// Diff lists what has to change in target to match source. Objects inside a
// table that exists on one side only are covered by the table itself.
func Diff(source, target *Structure) []Difference {
	differences := []Difference{}
	for _, id := range source.Order {
		object := source.Objects[id]
		other, exists := target.Objects[id]
		switch {
		case !exists:
			if parent := source.Objects[object.Table]; object.Kind == "column" && parent != nil && target.Objects[object.Table] == nil {
				continue
			}
			differences = append(differences, difference(object, ChangeCreate, object.Definition, "", object.Manual))
		case object.comparable() != other.comparable():
			manual := object.Manual
			if manual == "" {
				manual = other.Manual
			}
			differences = append(differences, difference(object, ChangeAlter, object.Definition, other.Definition, manual))
		}
	}
	for _, id := range target.Order {
		object := target.Objects[id]
		if source.Objects[id] != nil {
			continue
		}
		if object.Table != "" && source.Objects[object.Table] == nil {
			continue
		}
		differences = append(differences, difference(object, ChangeDrop, "", object.Definition, object.Manual))
	}
	return differences
}

func difference(object *Object, change ChangeKind, source, target, manual string) Difference {
	return Difference{
		ID: object.ID, Kind: object.Kind, Schema: object.Schema, Name: object.Name, Table: object.Table,
		Change: change, Source: source, Target: target, Manual: manual,
	}
}
