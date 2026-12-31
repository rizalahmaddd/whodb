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
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/sync/errgroup"

	"github.com/clidey/whodb/core/graph/model"
	"github.com/clidey/whodb/core/src/audit"
	"github.com/clidey/whodb/core/src/auth"
	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/dbtools/tasks"
)

const (
	maxNameMatches      = 200
	nameSearchParallel  = 4
	maxUploadPart       = 32 << 20
	uploadPartTimeout   = 10 * time.Minute
	backupDownloadRoute = "/api/source-backups/{id}"
	backupUploadRoute   = "/api/source-backups/{id}/parts"

	// confirmAll is what confirms a task for every database.
	confirmAll = "all"
)

func init() {
	RegisterLongLivedHTTPRoute(backupDownloadRoute)
	RegisterLongLivedHTTPRoute(backupUploadRoute)
	RegisterHTTPRoutes(func(router chi.Router) {
		router.Get(backupDownloadRoute, downloadSourceBackup)
		router.Post(backupUploadRoute, uploadSourceBackupPart)
	})
}

func toolLogin(ctx context.Context, connectionID string) (*tasks.Login, error) {
	connection, err := auth.FindConnection(ctx, connectionID, "")
	if err != nil {
		return nil, err
	}
	return loginOf(connection), nil
}

func loginOf(connection *auth.SessionConnection) *tasks.Login {
	return &tasks.Login{ConnectionID: connection.ID, Label: connectionLabel(connection), Credentials: connection.Credentials}
}

func openTool(ctx context.Context, connectionID, database string, write bool) (*tasks.Connection, error) {
	login, err := toolLogin(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	if write && login.Credentials.ReadOnly {
		return nil, tasks.ErrReadOnly
	}
	return tasks.OpenTools(ctx, login, database)
}

func recordTool(ctx context.Context, action string, start time.Time, err error, details map[string]any) {
	event := audit.AuditEvent{Timestamp: start, Action: "source.tools." + action, Outcome: audit.OutcomeSuccess, Severity: audit.SeverityInfo, Duration: time.Since(start), Details: details}
	if err != nil {
		event.Outcome, event.Severity, event.Error = audit.OutcomeFailure, audit.SeverityWarn, err.Error()
	}
	audit.RecordWithContext(ctx, event)
}

func status(ok bool, err error) (*model.StatusResponse, error) {
	if err != nil {
		return nil, err
	}
	return &model.StatusResponse{Status: ok}, nil
}

func timeText(value time.Time) string { return value.UTC().Format(time.RFC3339) }

func optionalTime(value *time.Time) *string {
	if value == nil {
		return nil
	}
	text := timeText(*value)
	return &text
}

func sourceDatabases(ctx context.Context, connectionID string) ([]*model.SourceDatabase, error) {
	connection, err := openTool(ctx, connectionID, "", false)
	if err != nil {
		return nil, err
	}
	databases, err := connection.Tools.Databases(ctx, connection.Config)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceDatabase, 0, len(databases))
	for i := range databases {
		d := &databases[i]
		database := &model.SourceDatabase{Name: d.Name, Owner: d.Owner, Encoding: d.Encoding, Collate: d.Collate, Current: d.Current, CanAccess: d.CanAccess}
		if d.Bytes >= 0 {
			size := float64(d.Bytes)
			database.Bytes = &size
		}
		mapped = append(mapped, database)
	}
	return mapped, nil
}

func sourceServerActivity(ctx context.Context, connectionID string) (*model.SourceServerActivity, error) {
	connection, err := openTool(ctx, connectionID, "", false)
	if err != nil {
		return nil, err
	}
	activity, err := connection.Tools.Activity(ctx, connection.Config)
	if err != nil {
		return nil, err
	}
	mapped := &model.SourceServerActivity{
		Version: activity.Version, StartedAt: timeText(activity.StartedAt), Connections: activity.Connections, MaxConnections: activity.MaxConnections,
		CacheHitRatio: activity.CacheHitRatio, Limited: activity.Limited, Sessions: make([]*model.SourceServerSession, 0, len(activity.Sessions)),
	}
	for i := range activity.Sessions {
		s := &activity.Sessions[i]
		blockedBy := s.BlockedBy
		if blockedBy == nil {
			blockedBy = []int{}
		}
		mapped.Sessions = append(mapped.Sessions, &model.SourceServerSession{
			Pid: s.PID, StartedAt: s.StartedAt, User: s.User, Database: s.Database, Application: s.Application, Client: s.Client, State: s.State, Wait: s.Wait,
			Query: s.Query, Seconds: s.Seconds, BlockedBy: blockedBy, Own: s.Own,
		})
	}
	return mapped, nil
}

func endSourceServerSession(ctx context.Context, connectionID string, pid int, startedAt string, terminate bool) (*model.StatusResponse, error) {
	start := time.Now()
	connection, err := openTool(ctx, connectionID, "", true)
	if err != nil {
		return nil, err
	}
	ended, err := connection.Tools.EndSession(ctx, connection.Config, pid, startedAt, terminate)
	recordTool(ctx, "end_session", start, err, map[string]any{"pid": pid, "terminate": terminate, "ended": ended})
	return status(ended, err)
}

func sourceDatabaseHealth(ctx context.Context, side model.SourceSyncSideInput) (*model.SourceDatabaseHealth, error) {
	connection, err := openTool(ctx, side.ConnectionID, side.Database, false)
	if err != nil {
		return nil, err
	}
	health, err := connection.Tools.Health(ctx, connection.Config)
	if err != nil {
		return nil, err
	}
	mapped := &model.SourceDatabaseHealth{
		Bytes: float64(health.Bytes), WraparoundPercent: health.WraparoundPercent, StatsSince: optionalTime(health.StatsSince),
		Tables: []*model.SourceTableHealth{}, Indexes: []*model.SourceIndexIssue{}, ForeignKeys: []*model.SourceForeignKeyIssue{}, Sequences: []*model.SourceSequenceIssue{},
	}
	for i := range health.Tables {
		t := &health.Tables[i]
		mapped.Tables = append(mapped.Tables, &model.SourceTableHealth{
			Schema: t.Schema, Name: t.Name, Rows: float64(t.Rows), Bytes: float64(t.Bytes), IndexBytes: float64(t.IndexBytes), DeadRows: float64(t.DeadRows),
			LastVacuum: optionalTime(t.LastVacuum), LastAnalyze: optionalTime(t.LastAnalyze), NeedsVacuum: t.NeedsVacuum,
		})
	}
	for i := range health.Indexes {
		x := &health.Indexes[i]
		mapped.Indexes = append(mapped.Indexes, &model.SourceIndexIssue{
			Schema: x.Schema, Table: x.Table, Name: x.Name, Bytes: float64(x.Bytes), Kind: model.SourceIndexIssueKind(strings.ToUpper(x.Code)), Twin: x.Twin, Definition: x.Definition, Fix: x.Fix,
		})
	}
	for i := range health.ForeignKeys {
		f := &health.ForeignKeys[i]
		mapped.ForeignKeys = append(mapped.ForeignKeys, &model.SourceForeignKeyIssue{Schema: f.Schema, Table: f.Table, Name: f.Name, Columns: f.Columns, Fix: f.Fix})
	}
	for i := range health.Sequences {
		s := &health.Sequences[i]
		mapped.Sequences = append(mapped.Sequences, &model.SourceSequenceIssue{Schema: s.Schema, Name: s.Name, Last: strconv.FormatInt(s.Last, 10), Max: strconv.FormatInt(s.Max, 10), Percent: s.Percent})
	}
	return mapped, nil
}

func sourceStatementStats(ctx context.Context, side model.SourceSyncSideInput, order model.SourceStatementOrder) (*model.SourceStatementStats, error) {
	connection, err := openTool(ctx, side.ConnectionID, side.Database, false)
	if err != nil {
		return nil, err
	}
	stats, err := connection.Tools.Statements(ctx, connection.Config, dbtools.StatementOrder(order))
	if err != nil {
		return nil, err
	}
	mapped := &model.SourceStatementStats{Installed: stats.Installed, Loaded: stats.Loaded, Statements: make([]*model.SourceStatement, 0, len(stats.Statements))}
	for i := range stats.Statements {
		s := &stats.Statements[i]
		mapped.Statements = append(mapped.Statements, &model.SourceStatement{
			Query: s.Query, User: s.User, Calls: float64(s.Calls), TotalMillis: s.TotalMillis, MeanMillis: s.MeanMillis, MaxMillis: s.MaxMillis, Rows: float64(s.Rows),
			Share: s.Share, CacheHitRatio: s.CacheHitRatio,
		})
	}
	return mapped, nil
}

func enableSourceStatementStats(ctx context.Context, side model.SourceSyncSideInput) (*model.StatusResponse, error) {
	start := time.Now()
	connection, err := openTool(ctx, side.ConnectionID, side.Database, true)
	if err != nil {
		return nil, err
	}
	err = connection.Tools.EnableStatements(ctx, connection.Config)
	recordTool(ctx, "enable_statements", start, err, nil)
	return status(true, err)
}

func resetSourceStatementStats(ctx context.Context, side model.SourceSyncSideInput) (*model.StatusResponse, error) {
	start := time.Now()
	connection, err := openTool(ctx, side.ConnectionID, side.Database, true)
	if err != nil {
		return nil, err
	}
	err = connection.Tools.ResetStatements(ctx, connection.Config)
	recordTool(ctx, "reset_statements", start, err, nil)
	return status(true, err)
}

func sourceQueryPlan(ctx context.Context, side model.SourceSyncSideInput, query string, analyze bool) (string, error) {
	start := time.Now()
	connection, err := openTool(ctx, side.ConnectionID, side.Database, false)
	if err != nil {
		return "", err
	}
	plan, err := connection.Tools.Explain(ctx, connection.Config, query, analyze)
	recordTool(ctx, "explain", start, err, map[string]any{"analyze": analyze, "operation": audit.QueryOperation(query)})
	return plan, err
}

func sourceRoles(ctx context.Context, connectionID string) ([]*model.SourceRole, error) {
	connection, err := openTool(ctx, connectionID, "", false)
	if err != nil {
		return nil, err
	}
	roles, err := connection.Tools.Roles(ctx, connection.Config)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceRole, 0, len(roles))
	for i := range roles {
		r := &roles[i]
		mapped = append(mapped, &model.SourceRole{
			Name: r.Name, Login: r.Login, Superuser: r.Superuser, CreateDatabase: r.CreateDatabase, CreateRole: r.CreateRole, Replication: r.Replication,
			ConnectionLimit: r.ConnectionLimit, ValidUntil: optionalTime(r.ValidUntil), MemberOf: nonNil(r.MemberOf), OwnsDatabases: nonNil(r.OwnsDatabases), Current: r.Current,
		})
	}
	return mapped, nil
}

func planRoleChange(ctx context.Context, connectionID string, input *model.SourceRoleChangeInput, write bool) (*tasks.Connection, []dbtools.RoleStatement, error) {
	connection, err := openTool(ctx, connectionID, "", write)
	if err != nil {
		return nil, nil, err
	}
	change := &dbtools.RoleChange{Action: dbtools.RoleAction(input.Action), Role: input.Role, Databases: input.Databases}
	if input.Password != nil {
		change.Password = *input.Password
	}
	if input.Access != nil {
		change.Access = dbtools.AccessLevel(*input.Access)
	}
	statements, err := connection.Tools.PlanRoleChange(ctx, connection.Config, change)
	return connection, statements, err
}

func sourceRolePlan(ctx context.Context, connectionID string, input *model.SourceRoleChangeInput) ([]*model.SourceRoleStatement, error) {
	_, statements, err := planRoleChange(ctx, connectionID, input, false)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceRoleStatement, 0, len(statements))
	for i := range statements {
		mapped = append(mapped, &model.SourceRoleStatement{Database: statements[i].Database, SQL: statements[i].Shown})
	}
	return mapped, nil
}

func changeSourceRole(ctx context.Context, connectionID string, input *model.SourceRoleChangeInput) (*model.SourceRoleChangeResult, error) {
	start := time.Now()
	var warnings []string
	connection, statements, err := planRoleChange(ctx, connectionID, input, true)
	if err == nil {
		warnings, err = connection.Tools.ApplyRoleChange(ctx, connection.Config, statements)
	}
	recordTool(ctx, "change_role", start, err, map[string]any{"role_action": string(input.Action), "databases": len(input.Databases)})
	if err != nil {
		return nil, err
	}
	return &model.SourceRoleChangeResult{Warnings: nonNil(warnings)}, nil
}

func sourceNameSearch(ctx context.Context, connectionID string, databases []string, term string) (*model.SourceNameSearch, error) {
	if len(strings.TrimSpace(term)) < 2 {
		return nil, errors.New("enter at least two characters to search for")
	}
	login, err := toolLogin(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	found := make([][]dbtools.NameMatch, len(databases))
	failures := make([]string, len(databases))
	var group errgroup.Group
	group.SetLimit(nameSearchParallel)
	for i, database := range databases {
		group.Go(func() error {
			connection, err := tasks.OpenTools(ctx, login, database)
			if err == nil {
				found[i], err = connection.Tools.SearchNames(ctx, connection.Config, strings.TrimSpace(term), maxNameMatches)
			}
			if err != nil {
				failures[i] = database + ": " + err.Error()
			}
			return nil
		})
	}
	_ = group.Wait()
	result := &model.SourceNameSearch{Matches: []*model.SourceNameMatch{}, Errors: slices.DeleteFunc(failures, func(f string) bool { return f == "" })}
	for i := range found {
		for _, match := range found[i] {
			result.Matches = append(result.Matches, &model.SourceNameMatch{Database: databases[i], Kind: match.Kind, Schema: match.Schema, Table: match.Table, Name: match.Name, Type: match.Type})
		}
	}
	return result, nil
}

func deref[T any](value *T) T {
	if value == nil {
		var zero T
		return zero
	}
	return *value
}

// toolTask turns the input into logins and a task, with the same confirmation
// rules for running it now and on a schedule.
func toolTask(ctx context.Context, input *model.SourceTaskInput) ([]tasks.Login, *tasks.Spec, error) {
	spec := &tasks.Spec{
		Kind: tasks.Kind(input.Kind), All: deref(input.All), SchemaOnly: deref(input.SchemaOnly), Plain: deref(input.Plain), KeepOwners: deref(input.KeepOwners),
		BackupID: deref(input.BackupID), Structure: deref(input.Structure), Data: syncOptions(input.Data), Script: deref(input.Script), StopOnError: deref(input.StopOnError),
		Term: deref(input.Term), Exact: deref(input.Exact), Schema: deref(input.Schema), Table: deref(input.Table),
	}
	if input.Mode != nil {
		spec.Mode = dbtools.ScriptMode(*input.Mode)
	}
	if input.Action != nil {
		spec.Action = dbtools.MaintenanceAction(*input.Action)
	}
	logins := []tasks.Login{}
	positions := map[string]int{}
	add := func(connectionID string) (int, error) {
		if position, ok := positions[connectionID]; ok {
			return position, nil
		}
		login, err := toolLogin(ctx, connectionID)
		if err != nil {
			return 0, err
		}
		logins = append(logins, *login)
		positions[connectionID] = len(logins) - 1
		return len(logins) - 1, nil
	}
	if input.ConnectionID != nil {
		if _, err := add(*input.ConnectionID); err != nil {
			return nil, nil, err
		}
	}
	for _, item := range input.Items {
		position, err := add(item.ConnectionID)
		if err != nil {
			return nil, nil, err
		}
		spec.Items = append(spec.Items, tasks.Item{Login: position, Database: item.Database, Target: deref(item.Target), Create: deref(item.Create)})
	}
	if spec.Kind == tasks.KindClone || spec.Kind == tasks.KindSync {
		if len(logins) != 1 || input.TargetConnectionID == nil {
			return nil, nil, errors.New("choose one source and one target connection")
		}
		target, err := toolLogin(ctx, *input.TargetConnectionID)
		if err != nil {
			return nil, nil, err
		}
		logins = append(logins, *target)
	} else if len(logins) > 1 && spec.Kind != tasks.KindScript {
		return nil, nil, errors.New("choose databases of one connection")
	}
	return logins, spec, confirmTask(logins, spec, deref(input.Confirmation))
}

func confirmTask(logins []tasks.Login, spec *tasks.Spec, confirmation string) error {
	expected := strconv.Itoa(len(spec.Items))
	switch {
	case spec.All:
		expected = confirmAll
	case len(spec.Items) == 1 && spec.Items[0].Target != "":
		expected = spec.Items[0].Target
	}
	spec.Confirmed = confirmation == expected
	replaces := (spec.Kind == tasks.KindClone || spec.Kind == tasks.KindRestore) && slices.ContainsFunc(spec.Items, func(i tasks.Item) bool { return !i.Create })
	many := spec.Kind == tasks.KindScript && spec.Mode != dbtools.ScriptDryRun && len(spec.Items) > 1
	deletes := spec.Kind == tasks.KindSync && spec.Data != nil && spec.Data.Delete
	if (replaces || many || deletes) && !spec.Confirmed {
		return fmt.Errorf("type %s to confirm", expected)
	}
	for i := range spec.Items {
		if spec.Kind != tasks.KindRestore && spec.Items[i].Target == spec.Items[i].Database && len(logins) == 2 && auth.ConnectionAccess(logins[0].Credentials) == auth.ConnectionAccess(logins[1].Credentials) {
			return jobs.ErrSameDatabase
		}
	}
	return nil
}

func heldAccess(ctx context.Context) (*tasks.Manager, connectionsByLogin, []string, error) {
	manager, err := tasks.Shared()
	if err != nil {
		return nil, nil, nil, err
	}
	held, access, err := heldConnections(ctx)
	return manager, held, access, err
}

// visibleTool hides what belongs to logins this session does not hold.
func visibleTool(ctx context.Context, id string) (*tasks.Manager, connectionsByLogin, error) {
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !manager.Visible(id, access) {
		return nil, nil, tasks.ErrNotFound
	}
	return manager, held, nil
}

func startSourceTask(ctx context.Context, input *model.SourceTaskInput) (*model.SourceTask, error) {
	start := time.Now()
	logins, spec, err := toolTask(ctx, input)
	if err != nil {
		return nil, err
	}
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	if spec.Kind == tasks.KindRestore && !manager.Visible(spec.BackupID, access) {
		return nil, tasks.ErrNotFound
	}
	task, err := manager.Start(logins, spec)
	recordTool(ctx, "start_task", start, err, map[string]any{"kind": string(spec.Kind), "databases": len(spec.Items), "all": spec.All, "mode": string(spec.Mode)})
	if err != nil {
		return nil, err
	}
	return taskToModel(task, held), nil
}

func sourceTask(ctx context.Context, id string) (*model.SourceTask, error) {
	manager, held, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	task, err := manager.Task(id)
	if err != nil {
		return nil, err
	}
	return taskToModel(task, held), nil
}

func sourceTasks(ctx context.Context, kinds []model.SourceTaskKind) ([]*model.SourceTask, error) {
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	wanted := make([]tasks.Kind, len(kinds))
	for i := range kinds {
		wanted[i] = tasks.Kind(kinds[i])
	}
	found, err := manager.Tasks(access, wanted)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceTask, 0, len(found))
	for _, task := range found {
		mapped = append(mapped, taskToModel(task, held))
	}
	return mapped, nil
}

func stopSourceTask(ctx context.Context, id string) (*model.SourceTask, error) {
	start := time.Now()
	manager, _, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	manager.Stop(id)
	recordTool(ctx, "stop_task", start, nil, nil)
	return sourceTask(ctx, id)
}

func retrySourceTask(ctx context.Context, id string) (*model.SourceTask, error) {
	start := time.Now()
	manager, held, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	task, err := manager.Task(id)
	if err != nil {
		return nil, err
	}
	logins := make([]tasks.Login, 0, len(task.Spec.Logins))
	for _, login := range task.Spec.Logins {
		logins = append(logins, *loginOf(held.forSide(jobs.SideInfo{Access: login.Access, ConnectionID: login.ConnectionID})))
	}
	if task.Spec.Kind == tasks.KindRestore {
		if _, _, err := visibleTool(ctx, task.Spec.BackupID); err != nil {
			return nil, err
		}
	}
	task, err = manager.Retry(id, logins)
	recordTool(ctx, "retry_task", start, err, nil)
	if err != nil {
		return nil, err
	}
	return taskToModel(task, held), nil
}

func deleteSourceTask(ctx context.Context, id string) (*model.StatusResponse, error) {
	manager, _, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	return status(true, manager.Delete(id))
}

func loginLabel(login tasks.LoginInfo, held connectionsByLogin) string {
	if connection := held.forSide(jobs.SideInfo{Access: login.Access, ConnectionID: login.ConnectionID}); connection != nil {
		return connectionLabel(connection)
	}
	return login.Label
}

func specLabels(spec *tasks.Spec, held connectionsByLogin) (from, to string) {
	from = loginLabel(spec.Logins[0], held)
	if spec.Kind == tasks.KindClone || spec.Kind == tasks.KindSync {
		to = loginLabel(spec.Logins[len(spec.Logins)-1], held)
	}
	return from, to
}

func itemNames(items []tasks.Item) []string {
	names := make([]string, 0, len(items))
	for i := range items {
		name := items[i].Database
		if items[i].Target != "" && items[i].Target != name {
			name += " → " + items[i].Target
		}
		names = append(names, name)
	}
	return names
}

func taskToModel(task *tasks.Task, held connectionsByLogin) *model.SourceTask {
	spec := &task.Spec
	mapped := &model.SourceTask{
		ID: task.ID, Kind: model.SourceTaskKind(spec.Kind), Status: model.SourceTaskStatus(task.Status), Error: task.Error, Scheduled: spec.ScheduleID != "", Databases: itemNames(spec.Items),
		Steps: make([]*model.SourceTaskStep, 0, len(task.Steps)), CreatedAt: timeText(task.CreatedAt), UpdatedAt: timeText(task.UpdatedAt),
	}
	mapped.Source, mapped.Target = specLabels(spec, held)
	switch spec.Kind {
	case tasks.KindSearch:
		mapped.Detail = spec.Term
	case tasks.KindScript:
		mapped.Detail = spec.Script
	case tasks.KindMaintain:
		mapped.Detail = strings.TrimSpace(string(spec.Action) + " " + strings.Trim(spec.Schema+"."+spec.Table, "."))
	}
	for i := range task.Steps {
		step := &task.Steps[i]
		result := &model.SourceTaskStep{
			Label: loginLabel(spec.Logins[step.Login], held), Database: step.Database, Target: step.Target, Create: step.Create, State: model.SourceTaskStepState(step.State),
			Code: step.Code, Error: step.Error, Notes: nonNil(step.Notes), Bytes: float64(step.Bytes), BackupID: step.BackupID, SyncJobID: step.SyncJobID, Seconds: step.Elapsed().Seconds(), Results: []*model.SourceScriptResult{},
		}
		if step.Progress != nil {
			result.Progress = progressToModel(&step.Progress.Progress, step.Progress.Copied)
		}
		if c := step.Counts; c != nil {
			result.Counts = &model.SourceTaskCounts{
				Structure: c.Structure, ToInsert: float64(c.ToInsert), ToUpdate: float64(c.ToUpdate), Extra: float64(c.Extra),
				Inserted: float64(c.Inserted), Updated: float64(c.Updated), Deleted: float64(c.Deleted),
			}
		}
		for j := range step.Results {
			r := &step.Results[j]
			result.Results = append(result.Results, &model.SourceScriptResult{Command: r.Command, Columns: nonNil(r.Columns), Rows: r.Rows, Truncated: r.Truncated})
		}
		if step.Search != nil {
			result.Search = &model.SourceValueSearch{Tables: step.Search.Tables, Skipped: nonNil(step.Search.Skipped), Matches: []*model.SourceValueMatch{}}
			for _, match := range step.Search.Matches {
				result.Search.Matches = append(result.Search.Matches, &model.SourceValueMatch{Schema: match.Schema, Table: match.Table, Column: match.Column, Rows: nonNil(match.Rows)})
			}
		}
		mapped.Steps = append(mapped.Steps, result)
	}
	return mapped
}

func backupToModel(backup *tasks.Backup, held connectionsByLogin) *model.SourceBackup {
	return &model.SourceBackup{
		ID: backup.ID, Label: loginLabel(backup.Login, held), Database: backup.Database, Bytes: float64(backup.Bytes), Plain: backup.Plain, SchemaOnly: backup.SchemaOnly,
		Uploaded: backup.Uploaded, Scheduled: backup.ScheduleID != "", CreatedAt: timeText(backup.CreatedAt),
	}
}

func sourceBackups(ctx context.Context) ([]*model.SourceBackup, error) {
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	backups, err := manager.Backups(access)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceBackup, 0, len(backups))
	for _, backup := range backups {
		mapped = append(mapped, backupToModel(backup, held))
	}
	return mapped, nil
}

func deleteSourceBackup(ctx context.Context, id string) (*model.StatusResponse, error) {
	start := time.Now()
	manager, _, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	err = manager.DeleteBackup(id)
	recordTool(ctx, "delete_backup", start, err, nil)
	return status(true, err)
}

func startSourceBackupUpload(ctx context.Context, connectionID, name string) (string, error) {
	login, err := toolLogin(ctx, connectionID)
	if err != nil {
		return "", err
	}
	if _, err := tasks.OpenTools(ctx, login, ""); err != nil {
		return "", err
	}
	name = strings.TrimSuffix(strings.TrimSpace(name), ".dump")
	if name == "" || len(name) > 200 {
		return "", errors.New("the backup needs a name of at most 200 characters")
	}
	manager, err := tasks.Shared()
	if err != nil {
		return "", err
	}
	return manager.StartUpload(login, name)
}

func finishSourceBackupUpload(ctx context.Context, id string) (*model.SourceBackup, error) {
	start := time.Now()
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	backup, err := manager.FinishUpload(id, access)
	recordTool(ctx, "upload_backup", start, err, nil)
	if err != nil {
		return nil, err
	}
	return backupToModel(backup, held), nil
}

func cancelSourceBackupUpload(ctx context.Context, id string) (*model.StatusResponse, error) {
	manager, _, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	return status(true, manager.CancelUploadFor(id, access))
}

func toolHTTPError(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, tasks.ErrNotFound) {
		code = http.StatusNotFound
	}
	http.Error(w, err.Error(), code)
}

func downloadSourceBackup(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	id := chi.URLParam(r, "id")
	manager, _, err := visibleTool(r.Context(), id)
	if err != nil {
		toolHTTPError(w, err)
		return
	}
	backup, file, err := manager.OpenBackup(id)
	recordTool(r.Context(), "download_backup", start, err, nil)
	if err != nil {
		toolHTTPError(w, err)
		return
	}
	defer func() { _ = file.Close() }()
	// A big backup takes longer than the server's limit for a response.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": backup.FileName()}))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", backup.CreatedAt, file)
}

func uploadSourceBackupPart(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(uploadPartTimeout))
	manager, _, access, err := heldAccess(r.Context())
	if err != nil {
		toolHTTPError(w, err)
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil {
		http.Error(w, "Invalid offset", http.StatusBadRequest)
		return
	}
	form, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	part, err := form.NextPart()
	if err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if err := manager.WriteUpload(chi.URLParam(r, "id"), access, offset, http.MaxBytesReader(w, io.NopCloser(part), maxUploadPart)); err != nil {
		toolHTTPError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func heldID(login tasks.LoginInfo, held connectionsByLogin) string {
	return held.forSide(jobs.SideInfo{Access: login.Access, ConnectionID: login.ConnectionID}).ID
}

func scheduleToModel(schedule *tasks.Schedule, held connectionsByLogin) *model.SourceSchedule {
	mapped := &model.SourceSchedule{
		ID: schedule.ID, Name: schedule.Name, Kind: model.SourceTaskKind(schedule.Spec.Kind), Databases: []string{}, KeepLast: schedule.Spec.KeepLast,
		Unit: model.SourceScheduleUnit(schedule.Cadence.Unit), Every: schedule.Cadence.Every, Clock: schedule.Cadence.Clock, Weekday: schedule.Cadence.Weekday, Zone: schedule.Cadence.Zone,
		Enabled: schedule.Enabled, NextRun: timeText(schedule.NextRun), LastRun: optionalTime(schedule.LastRun), LastTaskID: schedule.LastTaskID, LastError: schedule.LastError,
	}
	spec := &schedule.Spec
	mapped.Source, mapped.Target = specLabels(spec, held)
	// Only sessions that hold every login of a schedule get to see it.
	mapped.ConnectionID, mapped.Structure = heldID(spec.Logins[0], held), spec.Structure
	if spec.Kind == tasks.KindSync {
		target := heldID(spec.Logins[len(spec.Logins)-1], held)
		mapped.TargetConnectionID = &target
	}
	if d := spec.Data; d != nil {
		mapped.Data = &model.SourceScheduleData{Insert: d.Insert, Update: d.Update, Delete: d.Delete, Backup: d.Backup, Triggers: model.SourceSyncTriggerPolicy(d.Triggers)}
	}
	if schedule.LastStatus != "" {
		last := model.SourceTaskStatus(schedule.LastStatus)
		mapped.LastStatus = &last
	}
	for i := range schedule.Spec.Items {
		mapped.Databases = append(mapped.Databases, schedule.Spec.Items[i].Database)
	}
	return mapped
}

func sourceSchedules(ctx context.Context) ([]*model.SourceSchedule, error) {
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	schedules, err := manager.Schedules(access)
	if err != nil {
		return nil, err
	}
	mapped := make([]*model.SourceSchedule, 0, len(schedules))
	for _, schedule := range schedules {
		mapped = append(mapped, scheduleToModel(schedule, held))
	}
	return mapped, nil
}

func saveSourceSchedule(ctx context.Context, input *model.SourceScheduleInput) (*model.SourceSchedule, error) {
	start := time.Now()
	logins, spec, err := toolTask(ctx, input.Task)
	if err != nil {
		return nil, err
	}
	manager, held, access, err := heldAccess(ctx)
	if err != nil {
		return nil, err
	}
	id := deref(input.ID)
	if id != "" && !manager.Visible(id, access) {
		return nil, tasks.ErrNotFound
	}
	spec.KeepLast = deref(input.KeepLast)
	schedule, err := manager.SaveSchedule(logins, &tasks.Schedule{
		ID: id, Name: input.Name, Spec: *spec,
		Cadence: tasks.Cadence{Unit: tasks.Unit(input.Unit), Every: deref(input.Every), Clock: deref(input.Clock), Weekday: deref(input.Weekday), Zone: deref(input.Zone)},
	})
	recordTool(ctx, "save_schedule", start, err, map[string]any{"kind": string(spec.Kind)})
	if err != nil {
		return nil, err
	}
	return scheduleToModel(schedule, held), nil
}

// lockedSchedule reports whether the session has locked a login that the
// schedule writes to.
func lockedSchedule(manager *tasks.Manager, held connectionsByLogin, id string) bool {
	return slices.ContainsFunc(manager.ScheduleWrites(id), func(access string) bool {
		return slices.ContainsFunc(held[access], func(c *auth.SessionConnection) bool { return c.Credentials.ReadOnly })
	})
}

func setSourceScheduleEnabled(ctx context.Context, id string, enabled bool) (*model.StatusResponse, error) {
	start := time.Now()
	manager, held, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	if enabled && lockedSchedule(manager, held, id) {
		return nil, tasks.ErrReadOnly
	}
	err = manager.SetScheduleEnabled(id, enabled)
	recordTool(ctx, "enable_schedule", start, err, map[string]any{"enabled": enabled})
	return status(true, err)
}

func runSourceSchedule(ctx context.Context, id string) (*model.SourceTask, error) {
	start := time.Now()
	manager, held, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	if lockedSchedule(manager, held, id) {
		return nil, tasks.ErrReadOnly
	}
	task, err := manager.RunSchedule(id)
	recordTool(ctx, "run_schedule", start, err, nil)
	if err != nil {
		return nil, err
	}
	return taskToModel(task, held), nil
}

func deleteSourceSchedule(ctx context.Context, id string) (*model.StatusResponse, error) {
	start := time.Now()
	manager, _, err := visibleTool(ctx, id)
	if err != nil {
		return nil, err
	}
	err = manager.DeleteSchedule(id)
	recordTool(ctx, "delete_schedule", start, err, nil)
	return status(true, err)
}
