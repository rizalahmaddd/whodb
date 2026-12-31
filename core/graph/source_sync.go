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

package graph

import (
	"context"
	"errors"
	"maps"
	"net"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/clidey/whodb/core/graph/model"
	"github.com/clidey/whodb/core/src/audit"
	"github.com/clidey/whodb/core/src/auth"
	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/dbtools/tasks"
	"github.com/clidey/whodb/core/src/plugins"
)

const (
	maxSyncQueryRows   = 500
	maxSyncCellLength  = 2000
	maxProfileName     = 100
	maxProfileSetup    = 1 << 20
	maxSubsetChildDeep = 5
)

var errSyncNeedsSession = errors.New("sync needs a browser session with both connections")

func syncManager() (*jobs.Manager, error) {
	dataDir, key, ok := auth.SessionStoreLocation()
	if !ok {
		return nil, errSyncNeedsSession
	}
	return jobs.Shared(dataDir, key)
}

func setSourceConnectionReadOnly(ctx context.Context, id string, readOnly bool) (*model.StatusResponse, error) {
	if err := auth.SetConnectionReadOnly(ctx, id, readOnly); err != nil {
		return nil, err
	}
	if readOnly {
		if manager, err := syncManager(); err == nil {
			manager.StopTarget(id)
		}
		if manager, err := tasks.Shared(); err == nil {
			connection, err := auth.FindConnection(ctx, id, "")
			if err == nil {
				err = manager.StopWrites(auth.ConnectionAccess(connection.Credentials))
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return &model.StatusResponse{Status: true}, nil
}

func connectionLabel(connection *auth.SessionConnection) string {
	if connection.Name != "" {
		return connection.Name
	}
	values := connection.Credentials.Values
	if values["Port"] == "" {
		return values["Hostname"]
	}
	return net.JoinHostPort(values["Hostname"], values["Port"])
}

func openSyncSide(ctx context.Context, connection *auth.SessionConnection) (jobs.Side, string, error) {
	opened, err := tasks.Open(ctx, loginOf(connection), "")
	if err != nil {
		return jobs.Side{}, "", err
	}
	if opened.Side.Driver == nil {
		return jobs.Side{}, "", errors.New("sync is not supported for " + opened.Spec.Label)
	}
	return opened.Side, opened.Spec.Connector, nil
}

func syncSide(ctx context.Context, input model.SourceSyncSideInput) (jobs.Side, string, error) {
	if input.Database == "" {
		return jobs.Side{}, "", errors.New("choose a database on both sides")
	}
	connection, err := auth.FindConnection(ctx, input.ConnectionID, input.Database)
	if err != nil {
		return jobs.Side{}, "", err
	}
	return openSyncSide(ctx, connection)
}

func syncSides(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput) (from, to jobs.Side, err error) {
	from, fromType, err := syncSide(ctx, sourceInput)
	if err != nil {
		return from, to, err
	}
	to, toType, err := syncSide(ctx, targetInput)
	if err != nil {
		return from, to, err
	}
	if fromType != toType {
		return from, to, errors.New("both sides must be the same type of database")
	}
	return from, to, nil
}

// connectionsByLogin groups the connections of the session by their login.
type connectionsByLogin map[string][]*auth.SessionConnection

// forSide returns the connection a job was set up with. Without it, a locked
// connection with the same login goes first, so a lock is never bypassed.
func (c connectionsByLogin) forSide(side jobs.SideInfo) *auth.SessionConnection {
	var found *auth.SessionConnection
	for _, connection := range c[side.Access] {
		if connection.ID == side.ConnectionID {
			return connection
		}
		if found == nil || connection.Credentials.ReadOnly {
			found = connection
		}
	}
	return found
}

func heldConnections(ctx context.Context) (held connectionsByLogin, access []string, err error) {
	connections, err := auth.SessionConnections(ctx)
	if err != nil {
		return nil, nil, err
	}
	held = connectionsByLogin{}
	for i := range connections {
		key := auth.ConnectionAccess(connections[i].Credentials)
		held[key] = append(held[key], &connections[i])
	}
	return held, slices.Collect(maps.Keys(held)), nil
}

// syncJobForSession loads a job, hiding jobs between logins the session lacks.
func syncJobForSession(ctx context.Context, id string) (*jobs.Manager, *jobs.Job, connectionsByLogin, error) {
	manager, err := syncManager()
	if err != nil {
		return nil, nil, nil, err
	}
	held, _, err := heldConnections(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	job, err := manager.Job(id)
	if err != nil {
		return nil, nil, nil, err
	}
	if held.forSide(job.Source) == nil || held.forSide(job.Target) == nil {
		return nil, nil, nil, jobs.ErrNotFound
	}
	return manager, job, held, nil
}

func jobSides(ctx context.Context, job *jobs.Job, held connectionsByLogin) (from, to jobs.Side, err error) {
	return syncSides(ctx,
		model.SourceSyncSideInput{ConnectionID: held.forSide(job.Source).ID, Database: job.Source.Database},
		model.SourceSyncSideInput{ConnectionID: held.forSide(job.Target).ID, Database: job.Target.Database})
}

func recordSync(ctx context.Context, action string, from, to jobs.SideInfo, start time.Time, err error, details map[string]any) {
	event := audit.AuditEvent{Timestamp: start, Action: "source.sync." + action, Outcome: audit.OutcomeSuccess, Severity: audit.SeverityInfo, Duration: time.Since(start), Details: details}
	if err != nil {
		event.Outcome, event.Severity, event.Error = audit.OutcomeFailure, audit.SeverityWarn, err.Error()
	}
	if event.Details == nil {
		event.Details = map[string]any{}
	}
	event.Details["source_database"], event.Details["target_database"] = from.Database, to.Database
	audit.RecordWithContext(ctx, event)
}

// readSyncSides opens both sides read-only and runs read on each.
func readSyncSides[T any](ctx context.Context, from, to jobs.Side, read func(context.Context, dbsync.Endpoint) (T, error)) (before, after T, err error) {
	endpoints := [2]dbsync.Endpoint{}
	values := [2]T{}
	defer func() {
		for _, endpoint := range endpoints {
			if endpoint != nil {
				endpoint.Close()
			}
		}
	}()
	group, groupCtx := errgroup.WithContext(ctx)
	for i, side := range []jobs.Side{from, to} {
		group.Go(func() error {
			endpoint, err := side.Driver.OpenSync(groupCtx, side.Config, true)
			endpoints[i] = endpoint
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return before, after, err
	}
	if err := jobs.EnsureDifferent(ctx, endpoints[0], endpoints[1]); err != nil {
		return before, after, err
	}
	group, groupCtx = errgroup.WithContext(ctx)
	for i, endpoint := range endpoints {
		group.Go(func() error {
			value, err := read(groupCtx, endpoint)
			values[i] = value
			return err
		})
	}
	err = group.Wait()
	return values[0], values[1], err
}

func syncStructures(ctx context.Context, from, to jobs.Side) (before, after *dbsync.Structure, err error) {
	return readSyncSides(ctx, from, to, func(ctx context.Context, endpoint dbsync.Endpoint) (*dbsync.Structure, error) {
		return endpoint.Structure(ctx)
	})
}

func syncChange(change dbsync.ChangeKind) model.SourceSyncChange {
	return model.SourceSyncChange(strings.ToUpper(string(change)))
}

func sourceSyncDifferences(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput) ([]*model.SourceSyncDifference, error) {
	from, to, err := syncSides(ctx, sourceInput, targetInput)
	if err != nil {
		return nil, err
	}
	before, after, err := syncStructures(ctx, from, to)
	if err != nil {
		return nil, err
	}
	differences := dbsync.Diff(before, after)
	mapped := make([]*model.SourceSyncDifference, 0, len(differences))
	for i := range differences {
		d := &differences[i]
		mapped = append(mapped, &model.SourceSyncDifference{
			ID: d.ID, Kind: d.Kind, Schema: d.Schema, Name: d.Name, Table: d.Table, Change: syncChange(d.Change), Source: d.Source, Target: d.Target, Manual: d.Manual,
		})
	}
	return mapped, nil
}

type syncSnapshot struct {
	structure *dbsync.Structure
	tables    []dbsync.TableInfo
}

func sourceSyncPlan(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput, items, copyTables []string) (*model.SourceSyncPlan, error) {
	from, to, err := syncSides(ctx, sourceInput, targetInput)
	if err != nil {
		return nil, err
	}
	before, after, err := readSyncSides(ctx, from, to, func(ctx context.Context, endpoint dbsync.Endpoint) (snapshot syncSnapshot, err error) {
		if snapshot.structure, err = endpoint.Structure(ctx); err == nil && len(copyTables) > 0 {
			snapshot.tables, err = endpoint.Tables(ctx)
		}
		return snapshot, err
	})
	if err != nil {
		return nil, err
	}
	tables := []string{}
	if len(copyTables) > 0 {
		var needed []string
		needed, tables, err = jobs.CopyItems(dbsync.Diff(before.structure, after.structure), before.tables, copyTables)
		if err != nil {
			return nil, err
		}
		items = append(slices.Clone(items), needed...)
	}
	plan, err := from.Driver.PlanStructure(before.structure, after.structure, items)
	if err != nil {
		return nil, err
	}
	// A table that is not created cannot receive rows either.
	tables = slices.DeleteFunc(tables, plan.SkipsTable)
	mapped := &model.SourceSyncPlan{Hash: plan.Hash, Items: nonNil(items), Tables: tables, Statements: []*model.SourceSyncStatement{}, Added: nonNil(plan.Added), Mentioned: nonNil(plan.Mentioned), Skipped: []*model.SourceSyncSkippedItem{}}
	for _, skipped := range plan.Skipped {
		mapped.Skipped = append(mapped.Skipped, &model.SourceSyncSkippedItem{ID: skipped.ID, Cause: skipped.Cause, Reason: skipped.Reason})
	}
	for i := range plan.Statements {
		s := &plan.Statements[i]
		mapped.Statements = append(mapped.Statements, &model.SourceSyncStatement{
			SQL: s.SQL, Items: s.Items, AfterData: s.AfterData, OutsideTransaction: s.OutsideTransaction, Destructive: s.Destructive,
		})
	}
	return mapped, nil
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func sourceSyncTables(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput) ([]*model.SourceSyncTable, error) {
	from, to, err := syncSides(ctx, sourceInput, targetInput)
	if err != nil {
		return nil, err
	}
	before, after, err := readSyncSides(ctx, from, to, func(ctx context.Context, endpoint dbsync.Endpoint) ([]dbsync.TableInfo, error) {
		return endpoint.Tables(ctx)
	})
	if err != nil {
		return nil, err
	}
	targets := map[string]*dbsync.TableInfo{}
	for i := range after {
		targets[after[i].ID()] = &after[i]
	}
	tables := make([]*model.SourceSyncTable, 0, len(before))
	for i := range before {
		table := &before[i]
		other := targets[table.ID()]
		delete(targets, table.ID())
		mapped := &model.SourceSyncTable{
			ID: table.ID(), Schema: table.Schema, Name: table.Name, InSource: true, InTarget: other != nil, SourceRows: int(table.EstimatedRows),
			SourceBytes: float64(table.Bytes), Keyed: len(table.Keys) > 0, Triggers: []string{}, Columns: []*model.SourceSyncColumn{},
		}
		if other != nil {
			mapped.TargetRows, mapped.Triggers = int(other.EstimatedRows), nonNil(other.ActiveTriggers)
		}
		for j := range table.Columns {
			column := &table.Columns[j]
			mapped.Columns = append(mapped.Columns, &model.SourceSyncColumn{
				Name: column.Name, Type: column.Type, Text: column.Text, Nullable: !column.NotNull,
				Key: len(table.Keys) > 0 && slices.Contains(table.Keys[0], column.Name),
			})
		}
		tables = append(tables, mapped)
	}
	for i := range after {
		table := &after[i]
		if targets[table.ID()] != nil {
			tables = append(tables, &model.SourceSyncTable{
				ID: table.ID(), Schema: table.Schema, Name: table.Name, InTarget: true, TargetRows: int(table.EstimatedRows),
				Keyed: len(table.Keys) > 0, Triggers: nonNil(table.ActiveTriggers), Columns: []*model.SourceSyncColumn{},
			})
		}
	}
	return tables, nil
}

func syncOptions(input *model.SourceSyncOptionsInput) *jobs.Options {
	if input == nil {
		return nil
	}
	options := &jobs.Options{Insert: input.Insert, Update: input.Update, Delete: input.Delete, Backup: input.Backup, Tables: input.Tables}
	if input.Triggers != nil {
		options.Triggers = jobs.TriggerPolicy(*input.Triggers)
	}
	return options
}

func syncRequest(input *model.SourceSyncRequestInput) (jobs.Request, error) {
	request := jobs.Request{Items: input.Items, Write: syncOptions(input.Write)}
	if input.PlanHash != nil {
		request.PlanHash = *input.PlanHash
	}
	for _, table := range input.Tables {
		mapped := jobs.TableRequest{Schema: table.Schema, Name: table.Name, Columns: table.Columns, Masks: map[string]dbsync.MaskKind{}}
		if table.Where != nil {
			mapped.Where = strings.TrimSpace(*table.Where)
		}
		for _, mask := range table.Masks {
			mapped.Masks[mask.Column] = dbsync.MaskKind(strings.ToLower(string(mask.Kind)))
		}
		request.Tables = append(request.Tables, mapped)
	}
	if input.Subset != nil {
		if strings.TrimSpace(input.Subset.Where) == "" {
			return request, errors.New("a filter is required to select rows")
		}
		if input.Subset.ChildDepth < 0 || input.Subset.ChildDepth > maxSubsetChildDeep {
			return request, errors.New("the relation depth is out of range")
		}
		request.Subset = &jobs.SubsetRequest{Schema: input.Subset.Schema, Table: input.Subset.Table, Where: strings.TrimSpace(input.Subset.Where), ChildDepth: input.Subset.ChildDepth}
		for _, relation := range input.Subset.Relations {
			if len(relation.Columns) == 0 || len(relation.Columns) != len(relation.RefColumns) {
				return request, errors.New("a relation needs the same number of columns on both sides")
			}
			request.Subset.Relations = append(request.Subset.Relations, jobs.Relation(*relation))
		}
	}
	return request, nil
}

func confirmed(confirmation *string, target jobs.Side) bool {
	return confirmation != nil && *confirmation == target.Database
}

func startSourceSync(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput, input model.SourceSyncRequestInput, confirmation *string) (*model.SourceSyncJob, error) {
	start := time.Now()
	manager, err := syncManager()
	if err != nil {
		return nil, err
	}
	from, to, err := syncSides(ctx, sourceInput, targetInput)
	if err != nil {
		return nil, err
	}
	request, err := syncRequest(&input)
	if err != nil {
		return nil, err
	}
	request.Confirmed = confirmed(confirmation, to)
	job, err := manager.Start(from, to, request)
	recordSync(ctx, "start", jobs.SideInfo{Database: from.Database}, jobs.SideInfo{Database: to.Database}, start, err, map[string]any{
		"structure_items": len(request.Items), "tables": len(request.Tables), "writes": request.Write != nil || len(request.Items) > 0,
	})
	if err != nil {
		return nil, err
	}
	return modelSyncJob(ctx, job)
}

func modelSyncJob(ctx context.Context, job *jobs.Job) (*model.SourceSyncJob, error) {
	held, _, err := heldConnections(ctx)
	if err != nil {
		return nil, err
	}
	return syncJobToModel(job, held), nil
}

func writeSourceSync(ctx context.Context, id string, input model.SourceSyncOptionsInput, confirmation *string) (*model.SourceSyncJob, error) {
	start := time.Now()
	manager, job, held, err := syncJobForSession(ctx, id)
	if err != nil {
		return nil, err
	}
	from, to, err := jobSides(ctx, job, held)
	if err != nil {
		return nil, err
	}
	typed := ""
	if confirmation != nil {
		typed = *confirmation
	}
	written, err := manager.Write(id, from, to, *syncOptions(&input), typed)
	recordSync(ctx, "write", job.Source, job.Target, start, err, map[string]any{"insert": input.Insert, "update": input.Update, "delete": input.Delete, "backup": input.Backup})
	if err != nil {
		return nil, err
	}
	return syncJobToModel(written, held), nil
}

func stopSourceSync(ctx context.Context, id string) (*model.SourceSyncJob, error) {
	manager, job, held, err := syncJobForSession(ctx, id)
	if err != nil {
		return nil, err
	}
	err = manager.Stop(id)
	recordSync(ctx, "stop", job.Source, job.Target, time.Now(), err, nil)
	if err != nil {
		return nil, err
	}
	if job, err = manager.Job(id); err != nil {
		return nil, err
	}
	return syncJobToModel(job, held), nil
}

func resumeSourceSync(ctx context.Context, id string) (*model.SourceSyncJob, error) {
	manager, job, held, err := syncJobForSession(ctx, id)
	if err != nil {
		return nil, err
	}
	from, to, err := jobSides(ctx, job, held)
	if err != nil {
		return nil, err
	}
	resumed, err := manager.Resume(id, from, to)
	recordSync(ctx, "resume", job.Source, job.Target, time.Now(), err, nil)
	if err != nil {
		return nil, err
	}
	return syncJobToModel(resumed, held), nil
}

func deleteSourceSync(ctx context.Context, id string) (*model.StatusResponse, error) {
	manager, _, _, err := syncJobForSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := manager.Delete(id); err != nil {
		return nil, err
	}
	return &model.StatusResponse{Status: true}, nil
}

func sourceSyncJobs(ctx context.Context) ([]*model.SourceSyncJob, error) {
	manager, err := syncManager()
	if err != nil {
		return nil, err
	}
	held, access, err := heldConnections(ctx)
	if err != nil {
		return nil, err
	}
	found, err := manager.Jobs(access)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceSyncJob, 0, len(found))
	for _, job := range found {
		mapped = append(mapped, syncJobToModel(job, held))
	}
	return mapped, nil
}

func sourceSyncJob(ctx context.Context, id string) (*model.SourceSyncJob, error) {
	_, job, held, err := syncJobForSession(ctx, id)
	if err != nil {
		return nil, err
	}
	return syncJobToModel(job, held), nil
}

func syncSideToModel(side jobs.SideInfo, held connectionsByLogin) *model.SourceSyncSide {
	mapped := &model.SourceSyncSide{Label: side.Label, Database: side.Database}
	if connection := held.forSide(side); connection != nil {
		mapped.ConnectionID, mapped.Label = connection.ID, connectionLabel(connection)
	}
	return mapped
}

func progressToModel(p *jobs.Progress, copied int64) *model.SourceProgress {
	return &model.SourceProgress{
		Stage: model.SourceProgressStage(p.Stage), Table: p.Table, Tables: p.Tables, TablesDone: p.TablesDone, Rows: float64(p.Rows), RowsTotal: float64(p.RowsTotal),
		Statements: p.Statements, StatementsDone: p.StatementsDone, Share: p.Share, Bytes: float64(copied),
	}
}

func syncJobToModel(job *jobs.Job, held connectionsByLogin) *model.SourceSyncJob {
	mapped := &model.SourceSyncJob{
		ID: job.ID, Status: model.SourceSyncStatus(job.Status), Stage: model.SourceSyncStage(job.Stage), Error: job.Error,
		Source: syncSideToModel(job.Source, held), Target: syncSideToModel(job.Target, held), Statements: job.Statements, StatementsDone: job.StatementsDone,
		HasData: len(job.Request.Tables) > 0 || job.Request.Subset != nil, Writing: job.Options != nil || len(job.Request.Items) > 0,
		CreatedAt: job.CreatedAt.UTC().Format(time.RFC3339), UpdatedAt: job.UpdatedAt.UTC().Format(time.RFC3339), Tables: []*model.SourceSyncTableProgress{},
	}
	if job.Progress != nil {
		mapped.Progress, mapped.Seconds = progressToModel(job.Progress, 0), job.Progress.Elapsed.Seconds()
	}
	for i := range job.Tables {
		table := &job.Tables[i]
		progress := &model.SourceSyncTableProgress{
			Ordinal: table.Ordinal, ID: dbsync.TableID(table.Schema, table.Name), State: table.State, Error: table.Error, Keyed: table.Keyed, Blocked: table.Blocked != "",
			Triggers: nonNil(table.Triggers), Backup: table.Backup, Notes: []*model.SourceSyncNote{}, Compared: int(table.Compared),
			ToInsert: int(table.ToInsert), ToUpdate: int(table.ToUpdate), Extra: int(table.Extra), Inserted: int(table.Inserted), Updated: int(table.Updated),
			Deleted: int(table.Deleted), Skipped: int(table.Skipped),
		}
		for _, note := range table.Notes {
			progress.Notes = append(progress.Notes, &model.SourceSyncNote{Code: note.Code, Items: nonNil(note.Items)})
		}
		mapped.Tables = append(mapped.Tables, progress)
	}
	return mapped
}

func shortenCells(row []*string) []*string {
	for i, value := range row {
		if value != nil && len(*value) > maxSyncCellLength {
			shortened := strings.ToValidUTF8((*value)[:maxSyncCellLength], "") + "…"
			row[i] = &shortened
		}
	}
	return row
}

func sourceSyncRowDifferences(ctx context.Context, id string, table int, after *string) (*model.SourceSyncRowPage, error) {
	start := time.Now()
	manager, job, held, err := syncJobForSession(ctx, id)
	if err != nil {
		return nil, err
	}
	from, to, err := jobSides(ctx, job, held)
	if err != nil {
		return nil, err
	}
	position := ""
	if after != nil {
		position = *after
	}
	page, err := manager.RowDifferences(ctx, id, table, position, from, to)
	recordSync(ctx, "read_rows", job.Source, job.Target, start, err, nil)
	if err != nil {
		return nil, err
	}
	mapped := &model.SourceSyncRowPage{Columns: page.Columns, Key: page.Key, Rows: []*model.SourceSyncRow{}}
	if page.Next != "" {
		mapped.Next = &page.Next
	}
	for _, row := range page.Rows {
		mapped.Rows = append(mapped.Rows, &model.SourceSyncRow{Change: syncChange(row.Change), Source: shortenCells(row.Source), Target: shortenCells(row.Target)})
	}
	return mapped, nil
}

func sourceSyncQuery(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput, query string) (*model.SourceSyncQueryResult, error) {
	start := time.Now()
	from, to, err := syncSides(ctx, sourceInput, targetInput)
	if err != nil {
		return nil, err
	}
	// The transaction alone would still allow statements such as COPY TO PROGRAM.
	for _, side := range []jobs.Side{from, to} {
		config := *side.Config
		config.Locked = true
		if _, err := plugins.ReadOnlyConfig(&config, query); err != nil {
			return nil, err
		}
	}
	before, after, onlySource, onlyTarget, err := jobs.QueryBoth(ctx, from, to, query, maxSyncQueryRows)
	recordSync(ctx, "query", jobs.SideInfo{Database: from.Database}, jobs.SideInfo{Database: to.Database}, start, err, map[string]any{"operation": audit.QueryOperation(query)})
	if err != nil {
		return nil, err
	}
	resultSet := func(result *dbsync.QueryResult, unmatched []int) *model.SourceSyncResultSet {
		for _, row := range result.Rows {
			shortenCells(row)
		}
		if unmatched == nil {
			unmatched = []int{}
		}
		return &model.SourceSyncResultSet{Columns: nonNil(result.Columns), Rows: result.Rows, Truncated: result.Truncated, Unmatched: unmatched}
	}
	return &model.SourceSyncQueryResult{Source: resultSet(before, onlySource), Target: resultSet(after, onlyTarget)}, nil
}

func syncProfileToModel(profile *jobs.Profile, held connectionsByLogin) *model.SourceSyncProfile {
	return &model.SourceSyncProfile{ID: profile.ID, Name: profile.Name, Source: syncSideToModel(profile.Source, held), Target: syncSideToModel(profile.Target, held), Setup: profile.Setup}
}

func sourceSyncProfiles(ctx context.Context) ([]*model.SourceSyncProfile, error) {
	manager, err := syncManager()
	if err != nil {
		return nil, err
	}
	held, access, err := heldConnections(ctx)
	if err != nil {
		return nil, err
	}
	profiles, err := manager.Profiles(access)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceSyncProfile, 0, len(profiles))
	for _, profile := range profiles {
		mapped = append(mapped, syncProfileToModel(profile, held))
	}
	return mapped, nil
}

func saveSourceSyncProfile(ctx context.Context, sourceInput, targetInput model.SourceSyncSideInput, name, setup string) (*model.SourceSyncProfile, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxProfileName || len(setup) > maxProfileSetup {
		return nil, errors.New("the profile needs a name of at most 100 characters")
	}
	manager, err := syncManager()
	if err != nil {
		return nil, err
	}
	from, to, err := syncSides(ctx, sourceInput, targetInput)
	if err != nil {
		return nil, err
	}
	held, _, err := heldConnections(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := manager.SaveProfile(from, to, name, setup)
	if err != nil {
		return nil, err
	}
	return syncProfileToModel(profile, held), nil
}

func deleteSourceSyncProfile(ctx context.Context, id string) (*model.StatusResponse, error) {
	manager, err := syncManager()
	if err != nil {
		return nil, err
	}
	_, access, err := heldConnections(ctx)
	if err != nil {
		return nil, err
	}
	if err := manager.DeleteProfile(id, access); err != nil {
		return nil, err
	}
	return &model.StatusResponse{Status: true}, nil
}
