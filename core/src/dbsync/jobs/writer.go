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
	"slices"
	"time"

	"github.com/clidey/whodb/core/src/dbsync"
)

const (
	writePending  = "write_state = 'pending' AND (inserts > 0 OR updates > 0)"
	deletePending = "delete_state = 'pending' AND extra > 0"
	// chunkPage bounds the chunks of a table held in memory at once.
	chunkPage = 200
)

// errChanged marks a chunk whose target rows no longer match the preview.
var errChanged = errors.New("the target rows changed since the comparison")

func (r *runner) write(ctx context.Context) error {
	if err := r.connect(ctx, true); err != nil {
		return err
	}
	tables, err := r.store.tables(r.id)
	if err != nil {
		return err
	}
	r.tables = tables
	options := r.payload.Options
	ordered := []*tableState{}
	for _, table := range parentsFirst(tables) {
		usable, err := r.prepareWrite(ctx, table)
		if err != nil {
			return err
		}
		if usable {
			ordered = append(ordered, table)
		}
	}
	if r.stage == StageWrite {
		if options.Insert || options.Update {
			if err := r.pass(ctx, ordered, writePending, r.writeChunk); err != nil {
				return err
			}
		}
		if err := r.enter(StageDelete); err != nil {
			return err
		}
	}
	if r.stage == StageDelete {
		if options.Delete {
			children := slices.Clone(ordered)
			slices.Reverse(children)
			if err := r.pass(ctx, children, deletePending, r.deleteChunk); err != nil {
				return err
			}
		}
		if err := r.enter(StageFinish); err != nil {
			return err
		}
	}
	for _, table := range ordered {
		if table.row.Inserted == 0 {
			continue
		}
		if err := r.to.AdvanceSequences(ctx, &table.plan.Target); err != nil {
			if connectionErr := r.alive(ctx); connectionErr != nil {
				return connectionErr
			}
			table.plan.note(NoteSequence, err.Error())
			if err := r.store.recordCompared(table, nil, 0, 0, 0); err != nil {
				return err
			}
		}
	}
	return r.finishStructure(ctx)
}

// prepareWrite reports whether the table can be written, noting why not.
func (r *runner) prepareWrite(ctx context.Context, table *tableState) (bool, error) {
	options, plan := r.payload.Options, table.plan
	if table.row.State == stateFailed && options.includes(plan.Target.ID()) {
		r.failures++ // its comparison never finished
		return false, nil
	}
	if plan.Blocked != "" || !options.writes(table) {
		return false, nil
	}
	refuse := func(code string) (bool, error) {
		plan.note(code)
		r.failures++
		return false, r.store.recordCompared(table, nil, 0, 0, 0)
	}
	counts := &table.row.Counts
	switch {
	case options.Insert && counts.ToInsert > 0 && !plan.CanInsert,
		options.Update && counts.ToUpdate > 0 && !plan.CanUpdate,
		options.Delete && counts.Extra > 0 && !plan.CanDelete:
		return refuse(NoteNoWriteAccess)
	}
	if options.Insert && counts.ToInsert > 0 {
		for _, note := range plan.Notes {
			if note.Code == NoteRequiredMissing {
				return refuse(note.Code)
			}
		}
	}
	if len(plan.Triggers) > 0 {
		switch options.Triggers {
		case TriggersSkip:
			plan.note(NoteTriggersSkipped)
			return false, r.store.recordCompared(table, nil, 0, 0, 0)
		case TriggersDisable:
			if !plan.IsOwner {
				return refuse(NoteNotOwner)
			}
		case TriggersRun:
		default:
			return refuse(NoteTriggersSkipped)
		}
	}
	if options.Backup && plan.Backup == "" && counts.ToUpdate+counts.Extra > 0 {
		backup, err := r.to.PrepareBackup(ctx, &plan.Target, r.id)
		if err != nil {
			return false, err
		}
		plan.Backup = backup
	}
	table.row.Error = nil
	return true, r.store.recordCompared(table, nil, 0, 0, 0)
}

type chunkWriter func(ctx context.Context, table *tableState, work *chunk, whole bool) error

// pass writes the pending chunks of every table. Chunks that refer to rows not
// written yet stay pending and are tried again until a round makes no progress.
func (r *runner) pass(ctx context.Context, tables []*tableState, condition string, write chunkWriter) error {
	column := "write_state"
	if condition == deletePending {
		column = "delete_state"
	}
	blocked := map[*tableState]error{}
	for round := 0; ; round++ {
		progressed := false
		clear(blocked)
		for _, table := range tables {
			if table.row.Error != nil {
				continue
			}
			for afterID := int64(0); ; {
				rows, err := r.store.chunks(r.id, table.row.Ordinal, condition, afterID, chunkPage)
				if err != nil {
					return err
				}
				if len(rows) == 0 || table.row.Error != nil {
					break
				}
				r.live.enter(table)
				for i := range rows {
					afterID = rows[i].ID
					work := &chunk{}
					if err := r.store.open(rows[i].Payload, work); err != nil {
						return err
					}
					state := stateDone
					err := r.retry(ctx, func() error { return write(ctx, table, work, round > 0) })
					switch {
					case errors.Is(err, errChanged):
						state = stateSkipped
						table.plan.note(NoteChanged)
						if column == "write_state" {
							table.row.Skipped += rows[i].Inserts + rows[i].Updates
						} else {
							table.row.Skipped += rows[i].Extra
						}
					case errors.Is(err, dbsync.ErrForeignKey):
						blocked[table] = err
						continue
					case err != nil:
						if connectionErr := r.alive(ctx); connectionErr != nil {
							return connectionErr
						}
						r.fail(table, err)
					default:
						progressed = true
					}
					if table.row.Error != nil {
						if err := r.store.recordCompared(table, nil, 0, 0, 0); err != nil {
							return err
						}
						break
					}
					if err := r.store.recordChunk(table, rows[i].ID, column, state); err != nil {
						return err
					}
				}
			}
		}
		// The second round retries at least once with whole chunks per statement,
		// which lets rows of one chunk refer to each other.
		if len(blocked) == 0 || (!progressed && round > 0) {
			break
		}
	}
	for table, err := range blocked {
		r.fail(table, err)
		if err := r.store.recordCompared(table, nil, 0, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) fail(table *tableState, err error) {
	r.failures++
	table.row.Error = r.store.sealError(err)
}

func (r *runner) retry(ctx context.Context, attempt func() error) error {
	for try := 1; ; try++ {
		err := attempt()
		if !errors.Is(err, dbsync.ErrTransient) || try == transientRetries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try) * 500 * time.Millisecond):
		}
	}
}

func (r *runner) begin(ctx context.Context, table *tableState, insertOnly bool) (dbsync.WriteTx, error) {
	return r.to.BeginWrite(ctx, &table.plan.Target, dbsync.WriteOptions{
		InsertOnly:      insertOnly,
		DisableTriggers: r.payload.Options.Triggers == TriggersDisable && len(table.plan.Triggers) > 0,
		BackupTable:     table.plan.Backup,
	})
}

func (r *runner) sourceHashes(ctx context.Context, table *tableState, within dbsync.Range) (dbsync.Hashes, error) {
	hashes, overflow, err := r.from.Hashes(ctx, &table.plan.Source, within, 8*chunkRows)
	if err == nil && overflow {
		err = errChanged
	}
	return hashes, err
}

func (r *runner) writeChunk(ctx context.Context, table *tableState, work *chunk, whole bool) error {
	if len(table.plan.Source.Key) == 0 {
		return r.replaceTable(ctx, table, work)
	}
	options := r.payload.Options
	source, err := r.sourceHashes(ctx, table, work.Range)
	if err != nil {
		return err
	}
	tx, err := r.begin(ctx, table, !options.Update)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	target, overflow, err := tx.Hashes(ctx, work.Range, 8*chunkRows)
	if err != nil {
		return err
	}
	if overflow {
		return errChanged
	}
	difference := compareHashes(source, target)
	if !options.Insert {
		difference.missing = nil
	}
	if !options.Update {
		difference.changed = nil
	}
	// Nothing left to do also covers a commit whose record was lost.
	if len(difference.missing) == 0 && len(difference.changed) == 0 {
		return nil
	}
	if target.Checksum() != work.Target {
		return errChanged
	}
	updated, _, err := r.copyRows(ctx, table, difference.changed, whole, tx.Update)
	if err != nil {
		return err
	}
	inserted, sent, err := r.copyRows(ctx, table, difference.missing, whole, tx.Insert)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	table.row.Updated += updated
	table.row.Inserted += inserted
	if inserted < sent {
		table.row.Skipped += sent - inserted
		table.plan.note(NoteUniqueConflict)
	}
	return nil
}

// copyRows reads rows by key from the source and hands them to write, in one
// statement when whole is set.
func (r *runner) copyRows(ctx context.Context, table *tableState, keys []dbsync.Key, whole bool, write func(context.Context, []dbsync.Row) (int64, error)) (written, sent int64, err error) {
	send := func(rows []dbsync.Row) error {
		count, err := write(ctx, rows)
		written += count
		sent += int64(len(rows))
		return err
	}
	collected := []dbsync.Row{}
	for batch := range slices.Chunk(keys, keyBatch) {
		err := r.from.Rows(ctx, &table.plan.Source, dbsync.Range{Keys: batch}, func(rows []dbsync.Row) error {
			if whole {
				collected = append(collected, rows...)
				return nil
			}
			return send(rows)
		})
		if err != nil {
			return written, sent, err
		}
	}
	if len(collected) > 0 {
		return written, sent, send(collected)
	}
	return written, sent, nil
}

func (r *runner) deleteChunk(ctx context.Context, table *tableState, work *chunk, _ bool) error {
	if len(table.plan.Source.Key) == 0 {
		return nil // replaced as a whole in the write stage
	}
	source, err := r.sourceHashes(ctx, table, work.Range)
	if err != nil {
		return err
	}
	tx, err := r.begin(ctx, table, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	target, overflow, err := tx.Hashes(ctx, work.Range, 8*chunkRows)
	if err != nil {
		return err
	}
	if overflow {
		return errChanged
	}
	extra := compareHashes(source, target).extra
	if len(extra) == 0 {
		return nil
	}
	if extra.Checksum() != work.Extra {
		return errChanged
	}
	keys := make([]dbsync.Key, 0, len(extra))
	for _, row := range extra {
		keys = append(keys, row.Key)
	}
	deleted, kept := int64(0), int64(0)
	for batch := range slices.Chunk(keys, keyBatch) {
		// A row outside the filter still exists in the source and is no leftover.
		existing, err := r.from.ExistingKeys(ctx, &table.plan.Source, batch)
		if err != nil {
			return err
		}
		kept += int64(len(existing))
		batch = slices.DeleteFunc(slices.Clone(batch), func(key dbsync.Key) bool { return existing[key.ID()] })
		if len(batch) == 0 {
			continue
		}
		count, err := tx.Delete(ctx, batch)
		if err != nil {
			return err
		}
		deleted += count
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	table.row.Deleted += deleted
	if kept > 0 {
		table.row.Skipped += kept
		table.plan.note(NoteStillInSource)
	}
	return nil
}

// replaceTable rewrites a table without a key in one transaction. It only
// removes rows when deleting is allowed.
func (r *runner) replaceTable(ctx context.Context, table *tableState, work *chunk) error {
	options := r.payload.Options
	if !options.Insert {
		return nil
	}
	if work.Target.Rows > 0 && !options.Delete {
		table.plan.note(NoteReplaceNeeded)
		table.row.Skipped += table.row.ToInsert
		return nil
	}
	tx, err := r.begin(ctx, table, false)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := tx.LockTable(ctx)
	if err != nil {
		return err
	}
	if current != work.Target {
		source, err := r.from.Checksum(ctx, &table.plan.Source, dbsync.Range{})
		if err != nil {
			return err
		}
		if source == current {
			return nil
		}
		return errChanged
	}
	deleted := int64(0)
	if current.Rows > 0 {
		if deleted, err = tx.DeleteAll(ctx); err != nil {
			return err
		}
	}
	inserted := int64(0)
	err = r.from.Rows(ctx, &table.plan.Source, dbsync.Range{}, func(rows []dbsync.Row) error {
		count, err := tx.Insert(ctx, rows)
		inserted += count
		return err
	})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	table.row.Deleted += deleted
	table.row.Inserted += inserted
	return nil
}
