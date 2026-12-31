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
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
	"github.com/clidey/whodb/core/src/log"
)

const (
	spaceCheckEvery = 32 << 20
	spaceReserve    = 512 << 20
)

// spaceGuard stops writing before the disk is full, because the sessions and
// often other services live on it as well.
type spaceGuard struct {
	w       io.Writer
	path    string
	pending int64
	checked bool
}

func (g *spaceGuard) Write(p []byte) (int, error) {
	if g.pending += int64(len(p)); !g.checked || g.pending >= spaceCheckEvery {
		if free, ok := freeSpace(g.path); ok && free < spaceReserve {
			return 0, errors.New("the disk of the WhoDB server is almost full")
		}
		g.pending, g.checked = 0, true
	}
	return g.w.Write(p)
}

type runner struct {
	manager *Manager
	id      string
	spec    *Spec
	steps   []Step
	logins  []Login
	live    *live
}

func (r *runner) run(ctx context.Context) (Status, error) {
	if len(r.steps) == 0 {
		if err := r.expand(ctx); err != nil {
			if ctx.Err() != nil {
				return StatusStopped, nil //nolint:nilerr // stopping is why it failed
			}
			return StatusFailed, err
		}
	} else if r.spec.Kind == KindSync && r.spec.ScheduleID != "" {
		if err := r.refreshTargets(ctx); err != nil {
			if ctx.Err() != nil {
				return StatusStopped, nil //nolint:nilerr // stopping is why it failed
			}
			return StatusFailed, fmt.Errorf("target: %w", err)
		}
	}
	failed := false
	for i := range r.steps {
		step := &r.steps[i]
		if step.State == StateDone || step.State == StateWarning || step.State == StateSkipped && step.Code != CodeEarlierFailed {
			continue
		}
		if ctx.Err() != nil {
			return StatusStopped, nil //nolint:nilerr // stopping is no failure
		}
		started := time.Now()
		*step = Step{Item: step.Item, State: StateRunning, StartedAt: &started}
		if failed && r.spec.StopOnError {
			step.State, step.Code, step.StartedAt = StateSkipped, CodeEarlierFailed, nil
		}
		if err := r.manager.store.saveStep(r.id, i, step); err != nil {
			return StatusFailed, err
		}
		if step.State == StateSkipped {
			continue
		}
		r.live.enter("", 0)
		err := r.perform(ctx, i)
		ended := time.Now()
		step.EndedAt = &ended
		switch {
		case err != nil && ctx.Err() != nil:
			step.State = StateStopped
		case err != nil:
			step.State, step.Error, failed = StateFailed, err.Error(), true
		case step.State == StateRunning && len(step.Notes) > 0:
			step.State = StateWarning
		case step.State == StateRunning:
			step.State = StateDone
		}
		if err := r.manager.store.saveStep(r.id, i, step); err != nil {
			return StatusFailed, err
		}
	}
	switch {
	case ctx.Err() != nil && slices.ContainsFunc(r.steps, func(s Step) bool { return s.State == StateStopped || s.State == StatePending }):
		return StatusStopped, nil
	case failed:
		return StatusFailed, nil
	}
	return StatusDone, nil
}

func (r *runner) databases(ctx context.Context, login int) ([]dbtools.Database, error) {
	connection, err := OpenTools(ctx, &r.logins[login], "")
	if err != nil {
		return nil, err
	}
	return connection.Tools.Databases(ctx, connection.Config)
}

// existingTargets names the databases of the login that is written to.
func (r *runner) existingTargets(ctx context.Context) (map[string]bool, error) {
	targets, err := r.databases(ctx, len(r.logins)-1)
	if err != nil {
		return nil, err
	}
	existing := make(map[string]bool, len(targets))
	for i := range targets {
		existing[targets[i].Name] = true
	}
	return existing, nil
}

// refreshTargets decides again which databases have to be created, because an
// earlier run of the schedule may have done that.
func (r *runner) refreshTargets(ctx context.Context) error {
	existing, err := r.existingTargets(ctx)
	if err != nil {
		return err
	}
	for i := range r.steps {
		r.steps[i].Create = !existing[r.steps[i].Target]
	}
	return nil
}

// expand looks up the databases of a task for all of them.
func (r *runner) expand(ctx context.Context) error {
	databases, err := r.databases(ctx, 0)
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	if r.spec.Kind == KindSync {
		if existing, err = r.existingTargets(ctx); err != nil {
			return err
		}
	}
	items := []Item{}
	for i := range databases {
		if !databases[i].CanAccess {
			continue
		}
		item := Item{Database: databases[i].Name}
		if r.spec.Kind == KindSync {
			item.Target, item.Create = item.Database, !existing[item.Database]
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return errors.New("this login has access to no database")
	}
	if err := r.manager.store.createSteps(r.manager.store.db, r.id, items); err != nil {
		return err
	}
	r.steps = make([]Step, len(items))
	for i := range items {
		r.steps[i] = Step{Item: items[i], State: StatePending}
	}
	return nil
}

func (r *runner) perform(ctx context.Context, ordinal int) error {
	step := &r.steps[ordinal]
	switch r.spec.Kind {
	case KindBackup:
		return r.backup(ctx, step)
	case KindRestore:
		backup, file, err := r.manager.OpenBackup(r.spec.BackupID)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		return r.fill(ctx, step, nil, func(ctx context.Context, target *Connection, options dbtools.RestoreOptions) ([]string, error) {
			r.live.enter(StageCopy, backup.Bytes)
			return target.Tools.Restore(ctx, target.Config, options, liveReader{file, r.live})
		})
	case KindClone:
		return r.clone(ctx, step, r.spec.SchemaOnly)
	case KindSync:
		if step.Create {
			if !r.spec.Structure {
				step.State, step.Code = StateSkipped, CodeMissingTarget
				return nil
			}
			return r.clone(ctx, step, r.spec.Data == nil)
		}
		return r.sync(ctx, ordinal)
	}

	connection, err := OpenTools(ctx, &r.logins[step.Login], step.Database)
	if err != nil {
		return err
	}
	switch r.spec.Kind {
	case KindSearch:
		step.Search, err = connection.Tools.SearchValues(ctx, connection.Config, r.spec.Term, r.spec.Exact)
	case KindMaintain:
		step.Notes, err = connection.Tools.Maintain(ctx, connection.Config, r.spec.Action, r.spec.Schema, r.spec.Table)
	case KindScript:
		mode := r.spec.Mode
		if r.logins[step.Login].Credentials.ReadOnly {
			mode = dbtools.ScriptReadOnly
		}
		step.Results, err = connection.Tools.RunScript(ctx, connection.Config, r.spec.Script, mode)
	default:
		return fmt.Errorf("unknown task %q", r.spec.Kind)
	}
	return err
}

func (r *runner) backup(ctx context.Context, step *Step) error {
	connection, err := OpenTools(ctx, &r.logins[step.Login], step.Database)
	if err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	path := r.manager.store.backupPath(id) + partialSuffix
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the name is a random ID
	if err != nil {
		return err
	}
	guard := liveWriter{&spaceGuard{w: file, path: path}, r.live}
	r.live.enter(StageCopy, 0)
	err = connection.Tools.Dump(ctx, connection.Config, dbtools.DumpOptions{Plain: r.spec.Plain, SchemaOnly: r.spec.SchemaOnly}, guard)
	size, sizeErr := file.Seek(0, io.SeekCurrent)
	if err = errors.Join(err, sizeErr, file.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	backup := &Backup{ID: id, Login: r.spec.Logins[step.Login], Database: step.Database, Plain: r.spec.Plain, SchemaOnly: r.spec.SchemaOnly, ScheduleID: r.spec.ScheduleID, Bytes: size}
	if err := r.manager.store.addBackup(backup); err != nil {
		_ = os.Remove(path)
		return err
	}
	step.BackupID, step.Bytes = id, size
	if err := r.manager.prune(r.spec, step.Database); err != nil {
		step.Notes = append(step.Notes, "older backups could not be deleted: "+err.Error())
	}
	return nil
}

// prune deletes the oldest backups of a schedule once a newer one is complete.
func (m *Manager) prune(spec *Spec, database string) error {
	if spec.ScheduleID == "" || spec.KeepLast <= 0 {
		return nil
	}
	var rows []backupRow // bounded: every run leaves KeepLast per database
	if err := m.store.db.Where("schedule_id = ?", spec.ScheduleID).Order("created_at DESC").Find(&rows).Error; err != nil {
		return err
	}
	kept := 0
	for i := range rows {
		backup, err := m.store.toBackup(&rows[i])
		if err != nil || backup.Database != database {
			continue
		}
		if kept++; kept > spec.KeepLast {
			if err := m.store.deleteBackup(rows[i].ID); err != nil {
				return err
			}
		}
	}
	return nil
}

type fillFunc func(ctx context.Context, target *Connection, options dbtools.RestoreOptions) ([]string, error)

// fill loads a dump into the target of a step. A database made for it is
// dropped again when that fails, so that trying again starts clean.
func (r *runner) fill(ctx context.Context, step *Step, like *dbtools.Database, load fillFunc) error {
	login := &r.logins[len(r.logins)-1]
	options := dbtools.RestoreOptions{Replace: !step.Create, KeepOwners: r.spec.KeepOwners}
	if step.Create {
		server, err := OpenTools(ctx, login, "")
		if err != nil {
			return err
		}
		if err := server.Tools.CreateDatabase(ctx, server.Config, step.Target, like); err != nil {
			return err
		}
		step.Code = CodeCreated
		defer func() {
			if step.Code == CodeCreated {
				return
			}
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if err := server.Tools.DropDatabase(cleanup, server.Config, step.Target); err != nil {
				log.WithError(err).Warn("Failed to drop an incomplete database")
				step.Notes = append(step.Notes, "the incomplete database could not be dropped: "+err.Error())
			}
		}()
	}
	target, err := OpenTools(ctx, login, step.Target)
	if err == nil {
		step.Notes, err = load(ctx, target, options)
	}
	if err != nil {
		step.Code = ""
	}
	return err
}

func (r *runner) clone(ctx context.Context, step *Step, schemaOnly bool) error {
	from, err := OpenTools(ctx, &r.logins[0], step.Database)
	if err != nil {
		return err
	}
	databases, err := from.Tools.Databases(ctx, from.Config)
	if err != nil {
		return err
	}
	position := slices.IndexFunc(databases, func(d dbtools.Database) bool { return d.Name == step.Database })
	if position < 0 {
		return errors.New("the source database does not exist")
	}
	if !step.Create {
		// Replacing a database with itself would wait for its own locks forever.
		if err := r.ensureDifferent(ctx, step); err != nil {
			return err
		}
	}
	r.live.enter(StageCopy, 0)
	return r.fill(ctx, step, &databases[position], func(ctx context.Context, target *Connection, options dbtools.RestoreOptions) ([]string, error) {
		return pipe(ctx, from.Tools, from.Config, dbtools.DumpOptions{SchemaOnly: schemaOnly}, func(ctx context.Context, dump io.Reader) ([]string, error) {
			return target.Tools.Restore(ctx, target.Config, options, liveReader{dump, r.live})
		})
	})
}

func (r *runner) ensureDifferent(ctx context.Context, step *Step) error {
	endpoints := make([]dbsync.Endpoint, 0, 2)
	defer func() {
		for _, endpoint := range endpoints {
			endpoint.Close()
		}
	}()
	for i, database := range []string{step.Database, step.Target} {
		connection, err := Open(ctx, &r.logins[i], database)
		if err != nil {
			return err
		}
		if connection.Side.Driver == nil {
			return errNotSupported
		}
		endpoint, err := connection.Side.Driver.OpenSync(ctx, connection.Side.Config, true)
		if err != nil {
			return err
		}
		endpoints = append(endpoints, endpoint)
	}
	return jobs.EnsureDifferent(ctx, endpoints[0], endpoints[1])
}

// pipe streams a dump into restore and reports the side that failed first.
func pipe(ctx context.Context, from dbtools.Driver, config *engine.PluginConfig, options dbtools.DumpOptions, restore func(context.Context, io.Reader) ([]string, error)) ([]string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	var restored atomic.Bool
	dumped := make(chan error, 1)
	go func() {
		err := from.Dump(ctx, config, options, writer)
		if restored.Load() {
			err = nil // it only failed because nobody reads any more
		}
		_ = writer.CloseWithError(err)
		dumped <- err
	}()
	notes, err := restore(ctx, reader)
	restored.Store(err != nil)
	_ = reader.CloseWithError(io.ErrClosedPipe)
	if err != nil {
		cancel()
	}
	if dumpErr := <-dumped; dumpErr != nil {
		return nil, dumpErr
	}
	return notes, err
}

type snapshot struct {
	structure *dbsync.Structure
	tables    []dbsync.TableInfo
}

func (r *runner) snapshot(ctx context.Context, side *jobs.Side) (*snapshot, error) {
	endpoint, err := side.Driver.OpenSync(ctx, side.Config, true)
	if err != nil {
		return nil, err
	}
	defer endpoint.Close()
	s := &snapshot{}
	if s.structure, err = endpoint.Structure(ctx); err != nil {
		return nil, err
	}
	s.tables, err = endpoint.Tables(ctx)
	return s, err
}

// sync hands one pair of databases to the sync jobs, whose page shows the
// details. It never drops anything from the structure of the target.
func (r *runner) sync(ctx context.Context, ordinal int) error {
	step := &r.steps[ordinal]
	r.live.enter(StageRead, 0)
	from, err := Open(ctx, &r.logins[0], step.Database)
	if err != nil {
		return err
	}
	to, err := Open(ctx, &r.logins[len(r.logins)-1], step.Target)
	if err != nil {
		return err
	}
	if from.Side.Driver == nil || to.Side.Driver == nil || from.Spec.Connector != to.Spec.Connector {
		return errNotSupported
	}
	before, err := r.snapshot(ctx, &from.Side)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	after, err := r.snapshot(ctx, &to.Side)
	if err != nil {
		return fmt.Errorf("target: %w", err)
	}
	step.Counts = &Counts{}
	differences := dbsync.Diff(before.structure, after.structure)
	step.Counts.Structure = len(differences)

	compareOnly := !r.spec.Structure && r.spec.Data == nil
	request := jobs.Request{Write: r.spec.Data, Confirmed: r.spec.Confirmed}
	existing, available := map[string]bool{}, map[string]bool{}
	for i := range after.tables {
		existing[after.tables[i].ID()], available[after.tables[i].ID()] = true, true
	}
	if r.spec.Structure {
		skipped := 0
		for i := range differences {
			difference := &differences[i]
			switch {
			case difference.Manual != "" || difference.Change == dbsync.ChangeDrop:
				skipped++
				continue
			case difference.Kind == "table" && difference.Change == dbsync.ChangeCreate:
				available[dbsync.TableID(difference.Schema, difference.Name)] = true
			}
			request.Items = append(request.Items, difference.ID)
		}
		if skipped > 0 {
			step.Notes = append(step.Notes, fmt.Sprintf("%d structure differences are left for you: objects that exist only in the target, or that need manual work", skipped))
		}
		if len(request.Items) > 0 {
			plan, err := from.Side.Driver.PlanStructure(before.structure, after.structure, request.Items)
			if err != nil {
				return err
			}
			request.PlanHash = plan.Hash
			for _, item := range plan.Skipped {
				step.Notes = append(step.Notes, fmt.Sprintf("%s was left out: %s has to be synced by hand", item.ID, item.Cause))
				if name, ok := strings.CutPrefix(item.ID, "table:"); ok && !existing[name] {
					delete(available, name)
				}
			}
		}
	}
	if r.spec.Data != nil || compareOnly {
		missing := []string{}
		for i := range before.tables {
			table := &before.tables[i]
			if available[table.ID()] {
				request.Tables = append(request.Tables, jobs.TableRequest{Schema: table.Schema, Name: table.Name})
			} else {
				missing = append(missing, table.ID())
			}
		}
		if len(missing) > 0 && r.spec.Data != nil && !r.spec.Structure {
			step.Notes = append(step.Notes, "tables that do not exist in the target were left out: "+strings.Join(missing, ", "))
		}
	}
	if len(request.Tables) == 0 {
		request.Write = nil
	}
	if len(request.Tables) == 0 && len(request.Items) == 0 {
		step.Code = sameOrDifferent(compareOnly && step.Counts.Structure > 0)
		return nil
	}
	job, err := r.manager.syncs.Start(from.Side, to.Side, request)
	if err != nil {
		return err
	}
	step.SyncJobID = job.ID
	if err := r.manager.store.saveStep(r.id, ordinal, step); err != nil {
		return errors.Join(err, r.manager.syncs.Stop(job.ID))
	}
	if job, err = r.manager.syncs.Wait(ctx, job.ID); err != nil {
		return err
	}
	step.Counts.addTables(job)
	for i := range job.Tables {
		table := &job.Tables[i]
		switch {
		case table.Error != "":
			step.Notes = append(step.Notes, dbsync.TableID(table.Schema, table.Name)+": "+table.Error)
		case table.Blocked != "":
			step.Notes = append(step.Notes, dbsync.TableID(table.Schema, table.Name)+": not compared ("+table.Blocked+")")
		}
	}
	if job.Status == jobs.StatusFailed {
		return errors.New(strings.TrimSpace(job.Error))
	}
	if job.Status == jobs.StatusStopped {
		return errors.New("the sync was stopped")
	}
	if compareOnly {
		step.Code = sameOrDifferent(step.Counts.Structure > 0 || step.Counts.ToInsert+step.Counts.ToUpdate+step.Counts.Extra > 0)
	}
	return nil
}

func sameOrDifferent(different bool) string {
	if different {
		return CodeDifferent
	}
	return CodeSame
}
