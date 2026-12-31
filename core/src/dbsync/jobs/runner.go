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
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/log"
)

const (
	keyBatch         = 1000
	maxSubsetRows    = 50_000
	transientRetries = 5
)

// chunkRows is the size of the ranges that are compared and written at once.
var chunkRows = 10_000

// errChunkGrew reports a range that gained far more rows while being read.
var errChunkGrew = errors.New("rows are being added faster than they can be compared")

type runner struct {
	store   *store
	id      string
	stage   Stage
	payload *jobPayload
	source  Side
	target  Side
	salt    string
	live    *live

	from, to dbsync.Endpoint
	tables   []*tableState
	failures int
}

func (r *runner) run(ctx context.Context) (Status, error) {
	defer r.closeEndpoints()
	status, err := r.work(ctx)
	switch {
	case err == nil && r.failures > 0:
		r.stage = r.retryStage()
		return StatusFailed, fmt.Errorf("%d tables could not be synced completely", r.failures)
	case err == nil:
		return status, nil
	case ctx.Err() != nil:
		return StatusStopped, nil
	}
	return StatusFailed, err
}

// retryStage is where continuing picks up the work that failed.
func (r *runner) retryStage() Stage {
	for _, table := range r.tables {
		if table.row.State == stateFailed {
			return StageCompare
		}
	}
	return StageWrite
}

func (r *runner) work(ctx context.Context) (Status, error) {
	if r.stage == StageStructure {
		if err := r.applyStructure(ctx); err != nil {
			return "", err
		}
		if len(r.payload.Request.Tables) == 0 && r.payload.Request.Subset == nil {
			return StatusDone, nil
		}
		if err := r.enter(StageCompare); err != nil {
			return "", err
		}
	}
	if r.stage == StageCompare {
		if err := r.compare(ctx); err != nil {
			return "", err
		}
		if r.payload.Options == nil {
			return StatusReady, nil
		}
		if err := r.enter(StageWrite); err != nil {
			return "", err
		}
	}
	if err := r.write(ctx); err != nil {
		return "", err
	}
	return StatusDone, nil
}

func (r *runner) enter(stage Stage) error {
	r.stage = stage
	r.live.leave()
	return r.store.updateJob(r.id, map[string]any{"stage": stage})
}

func (r *runner) closeEndpoints() {
	for _, endpoint := range []dbsync.Endpoint{r.from, r.to} {
		if endpoint != nil {
			endpoint.Close()
		}
	}
	r.from, r.to = nil, nil
}

// connect opens both sides. The source is always read-only, and the target is
// writable only while the sync lock is held.
func (r *runner) connect(ctx context.Context, writable bool) error {
	r.closeEndpoints()
	var err error
	if r.from, err = r.source.Driver.OpenSync(ctx, r.source.Config, true); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	if r.to, err = r.target.Driver.OpenSync(ctx, r.target.Config, !writable); err != nil {
		return fmt.Errorf("target: %w", err)
	}
	if err := EnsureDifferent(ctx, r.from, r.to); err != nil {
		return err
	}
	if writable {
		return r.to.LockTarget(ctx)
	}
	return nil
}

// EnsureDifferent rejects two endpoints of the same database, which two
// different host names can hide.
func EnsureDifferent(ctx context.Context, source, target dbsync.Endpoint) error {
	from, err := source.Identity(ctx)
	if err != nil {
		return err
	}
	to, err := target.Identity(ctx)
	if err != nil {
		return err
	}
	if from == to {
		return ErrSameDatabase
	}
	return nil
}

// both runs one read on each side at the same time.
func both[T any](ctx context.Context, from, to dbsync.Endpoint, read func(context.Context, dbsync.Endpoint, bool) (T, error)) (source, target T, err error) {
	type result struct {
		value T
		err   error
	}
	results := make(chan result, 1)
	go func() {
		value, err := read(ctx, to, false)
		results <- result{value, err}
	}()
	source, err = read(ctx, from, true)
	// Canceling the other read instead would close its connection.
	other := <-results
	if err != nil {
		return source, target, fmt.Errorf("source: %w", err)
	}
	if other.err != nil {
		return source, target, fmt.Errorf("target: %w", other.err)
	}
	return source, other.value, nil
}

func (r *runner) applyStructure(ctx context.Context) error {
	if r.payload.BeforeDone {
		return nil
	}
	if err := r.connect(ctx, true); err != nil {
		return err
	}
	withData := len(r.payload.Request.Tables) > 0 || r.payload.Request.Subset != nil
	source, target, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, _ bool) (*dbsync.Structure, error) {
		return e.Structure(ctx)
	})
	if err != nil {
		return err
	}
	inThisStage := func(statement *dbsync.Statement) bool { return !withData || !statement.AfterData }
	if r.payload.Statements != nil && allApplied(source, target, r.payload.Statements, inThisStage) {
		r.payload.BeforeDone = true
		return r.store.savePayload(r.id, r.payload)
	}
	plan, err := r.target.Driver.PlanStructure(source, target, r.payload.Request.Items)
	if err != nil {
		return err
	}
	if plan.Hash != r.payload.Request.PlanHash {
		return ErrStale
	}
	statements := []dbsync.Statement{}
	for i := range plan.Statements {
		if plan.Statements[i].Destructive && !r.payload.Request.Confirmed {
			return ErrConfirmation
		}
		if inThisStage(&plan.Statements[i]) {
			statements = append(statements, plan.Statements[i])
		}
	}
	r.payload.Statements, r.payload.StatementsOK = plan.Statements, 0
	if err := r.store.savePayload(r.id, r.payload); err != nil {
		return err
	}
	expected := target.Fingerprint()
	err = r.to.ApplyPlan(ctx, statements, func(current *dbsync.Structure) error {
		if current.Fingerprint() != expected {
			return ErrStale
		}
		return nil
	}, r.progress(0))
	if err != nil {
		return err
	}
	r.payload.StatementsOK, r.payload.BeforeDone = len(statements), true
	return r.store.savePayload(r.id, r.payload)
}

// allApplied reports whether a commit whose record was lost already did the work.
func allApplied(source, target *dbsync.Structure, statements []dbsync.Statement, included func(*dbsync.Statement) bool) bool {
	pending := map[string]bool{}
	differences := dbsync.Diff(source, target)
	for i := range differences {
		pending[differences[i].ID] = true
	}
	for i := range statements {
		if included(&statements[i]) && slices.ContainsFunc(statements[i].Items, func(id string) bool { return pending[id] }) {
			return false
		}
	}
	return true
}

// progress stores the statement count at most twice a second.
func (r *runner) progress(offset int) func(int) {
	last := time.Time{}
	return func(done int) {
		if time.Since(last) < 500*time.Millisecond {
			return
		}
		last = time.Now()
		r.payload.StatementsOK = offset + done
		if err := r.store.savePayload(r.id, r.payload); err != nil {
			log.WithError(err).Warn("Failed to store the progress of a sync job")
		}
	}
}

func (r *runner) finishStructure(ctx context.Context) error {
	statements := []dbsync.Statement{}
	for i := range r.payload.Statements {
		if r.payload.Statements[i].AfterData {
			statements = append(statements, r.payload.Statements[i])
		}
	}
	if len(statements) == 0 || r.payload.StatementsOK == len(r.payload.Statements) {
		return nil
	}
	source, target, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, _ bool) (*dbsync.Structure, error) {
		return e.Structure(ctx)
	})
	if err != nil {
		return err
	}
	offset := len(r.payload.Statements) - len(statements)
	if !allApplied(source, target, statements, func(*dbsync.Statement) bool { return true }) {
		if err := r.to.ApplyPlan(ctx, statements, func(*dbsync.Structure) error { return nil }, r.progress(offset)); err != nil {
			return err
		}
	}
	r.payload.StatementsOK = len(r.payload.Statements)
	return r.store.savePayload(r.id, r.payload)
}

func (r *runner) compare(ctx context.Context) error {
	if err := r.connect(ctx, false); err != nil {
		return err
	}
	if err := r.prepareTables(ctx); err != nil {
		return err
	}
	for _, table := range r.tables {
		if table.row.State == stateDone || table.row.State == stateSkipped {
			continue
		}
		table.row.Error = nil
		r.live.enter(table)
		err := r.compareTable(ctx, table)
		if err != nil {
			if connectionErr := r.alive(ctx); connectionErr != nil {
				return connectionErr
			}
			r.failures++
			table.row.State, table.row.Error = stateFailed, r.store.sealError(err)
		}
		if err := r.store.recordCompared(table, nil, 0, 0, 0); err != nil {
			return err
		}
	}
	// Tables that failed are reported but do not keep the others from being written.
	if r.payload.Options == nil {
		r.failures = 0
	}
	return nil
}

// alive tells a failed statement apart from a lost connection.
func (r *runner) alive(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return EnsureDifferent(ctx, r.from, r.to)
}

func (r *runner) prepareTables(ctx context.Context) error {
	if r.payload.CompareReady {
		tables, err := r.store.tables(r.id)
		r.tables = tables
		return err
	}
	sourceTables, targetTables, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, _ bool) ([]dbsync.TableInfo, error) {
		return e.Tables(ctx)
	})
	if err != nil {
		return err
	}
	sourceOrder, targetOrder, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, _ bool) (string, error) {
		return e.Ordering(ctx)
	})
	if err != nil {
		return err
	}
	plan := func(request *TableRequest) *tablePlan {
		return planTable(request, newCatalog(sourceTables), newCatalog(targetTables), sourceOrder == targetOrder, r.salt)
	}
	if r.payload.Request.Subset != nil {
		return r.prepareSubset(ctx, sourceTables, plan)
	}
	plans := make([]*tablePlan, len(r.payload.Request.Tables))
	for i := range r.payload.Request.Tables {
		plans[i] = plan(&r.payload.Request.Tables[i])
	}
	if r.tables, err = r.store.replaceTables(r.id, plans); err != nil {
		return err
	}
	r.payload.CompareReady = true
	return r.store.savePayload(r.id, r.payload)
}

func (r *runner) compareTable(ctx context.Context, table *tableState) error {
	if table.plan.Blocked != "" {
		table.row.State = stateSkipped
		return nil
	}
	if len(table.plan.Source.Key) == 0 {
		return r.compareWhole(ctx, table)
	}
	attempts := 0
	for {
		within := dbsync.Range{After: table.plan.Cursor}
		through, err := r.from.Boundary(ctx, &table.plan.Source, within, chunkRows)
		if err != nil {
			return fmt.Errorf("source: %w", err)
		}
		within.Through = through
		// A range the target fills far more densely is cut at a target row.
		denser, err := r.to.Boundary(ctx, &table.plan.Target, within, 4*chunkRows)
		if err != nil {
			return fmt.Errorf("target: %w", err)
		}
		if denser != nil {
			within.Through = denser
		}
		err = r.compareRange(ctx, table, within)
		if errors.Is(err, errChunkGrew) && attempts < transientRetries {
			attempts++
			continue
		}
		if err != nil {
			return err
		}
		attempts = 0
		if within.Through == nil {
			table.row.State = stateDone
			return nil
		}
	}
}

func (r *runner) hashes(ctx context.Context, plan *tablePlan, within dbsync.Range) (source, target dbsync.Hashes, err error) {
	return both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, isSource bool) (dbsync.Hashes, error) {
		table := &plan.Target
		if isSource {
			table = &plan.Source
		}
		hashes, overflow, err := e.Hashes(ctx, table, within, 8*chunkRows)
		if err == nil && overflow {
			err = errChunkGrew
		}
		return hashes, err
	})
}

// compareRange records a chunk when the range differs and moves the cursor.
func (r *runner) compareRange(ctx context.Context, table *tableState, within dbsync.Range) error {
	counts := &table.row.Counts
	source, target, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, isSource bool) (dbsync.Checksum, error) {
		if isSource {
			return e.Checksum(ctx, &table.plan.Source, within)
		}
		return e.Checksum(ctx, &table.plan.Target, within)
	})
	if err != nil {
		return err
	}
	var found *chunk
	var inserts, updates int64
	switch {
	case source == target:
	case target.Rows == 0:
		found, inserts = &chunk{Range: within, Target: dbsync.EmptyChecksum, Extra: dbsync.EmptyChecksum}, source.Rows
	default:
		sourceHashes, targetHashes, err := r.hashes(ctx, table.plan, within)
		if err != nil {
			return err
		}
		difference := compareHashes(sourceHashes, targetHashes)
		source, target = sourceHashes.Checksum(), targetHashes.Checksum()
		if !difference.empty() {
			found = &chunk{Range: within, Target: target, Extra: difference.extra.Checksum()}
			inserts, updates = int64(len(difference.missing)), int64(len(difference.changed))
		}
	}
	counts.Compared += source.Rows
	counts.TargetRows += target.Rows
	extra := int64(0)
	if found != nil {
		extra = found.Extra.Rows
		counts.ToInsert += inserts
		counts.ToUpdate += updates
		counts.Extra += extra
	}
	if within.Keys == nil {
		table.plan.Cursor = within.Through
	}
	return r.store.recordCompared(table, found, inserts, updates, extra)
}

type rowDifference struct {
	missing, changed []dbsync.Key
	extra            dbsync.Hashes
}

func (d *rowDifference) empty() bool {
	return len(d.missing) == 0 && len(d.changed) == 0 && len(d.extra) == 0
}

func compareHashes(source, target dbsync.Hashes) *rowDifference {
	difference := &rowDifference{extra: dbsync.Hashes{}}
	for id, row := range source {
		other, exists := target[id]
		switch {
		case !exists:
			difference.missing = append(difference.missing, row.Key)
		case other.Hash != row.Hash:
			difference.changed = append(difference.changed, row.Key)
		}
	}
	for id, row := range target {
		if _, exists := source[id]; !exists {
			difference.extra[id] = row
		}
	}
	return difference
}

// compareWhole handles a table without a key, which can only match or differ.
func (r *runner) compareWhole(ctx context.Context, table *tableState) error {
	table.row.Counts = Counts{}
	source, target, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, isSource bool) (dbsync.Checksum, error) {
		if isSource {
			return e.Checksum(ctx, &table.plan.Source, dbsync.Range{})
		}
		return e.Checksum(ctx, &table.plan.Target, dbsync.Range{})
	})
	if err != nil {
		return err
	}
	table.row.State = stateDone
	table.row.Compared, table.row.TargetRows = source.Rows, target.Rows
	if source == target {
		return nil
	}
	table.row.ToInsert, table.row.Extra = source.Rows, target.Rows
	return r.store.recordCompared(table, &chunk{Target: target, Extra: target}, source.Rows, 0, target.Rows)
}
