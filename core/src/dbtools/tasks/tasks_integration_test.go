//go:build integration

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

package tasks_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/clidey/whodb/core/src"
	"github.com/clidey/whodb/core/src/auth"
	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/dbtools/tasks"
	_ "github.com/clidey/whodb/core/src/plugins/postgres"
	"github.com/clidey/whodb/core/src/source"
	_ "github.com/clidey/whodb/core/src/source/adapters"
)

const (
	testKey      = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	testPassword = "jio53$*(@nfe)"
)

func TestMain(m *testing.M) {
	src.InitializeEngine()
	os.Exit(m.Run())
}

type server struct {
	t     *testing.T
	port  string
	login tasks.Login
	// prefix keeps the databases of parallel runs apart.
	prefix string
}

func newServer(t *testing.T, name string) *server {
	t.Helper()
	port := os.Getenv("WHODB_SYNC_TEST_" + name + "_PORT")
	if port == "" {
		port = "5432"
	}
	return &server{t: t, port: port, prefix: "task_" + strings.ToLower(rand.Text()[:8]) + "_", login: tasks.Login{
		ConnectionID: name, Label: name,
		Credentials: &source.Credentials{SourceType: "Postgres", Values: map[string]string{"Hostname": "localhost", "Port": port, "Username": "user", "Password": testPassword, "Database": "test_db"}},
	}}
}

func (s *server) query(database, sql string) string {
	s.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, (&url.URL{Scheme: "postgres", User: url.UserPassword("user", testPassword), Host: net.JoinHostPort("localhost", s.port), Path: database, RawQuery: "sslmode=disable"}).String())
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	results, err := conn.PgConn().Exec(ctx, sql).ReadAll()
	if err != nil {
		s.t.Fatalf("%v\n%s", err, sql)
	}
	if last := results[len(results)-1]; len(last.Rows) > 0 {
		return string(last.Rows[0][0])
	}
	return ""
}

func (s *server) create(name, sql string) string {
	s.t.Helper()
	database := s.prefix + name
	s.query("test_db", "CREATE DATABASE "+database)
	s.drop(database)
	if sql != "" {
		s.query(database, sql)
	}
	return database
}

func (s *server) drop(database string) {
	s.t.Cleanup(func() { s.query("test_db", "DROP DATABASE IF EXISTS "+database+" WITH (FORCE)") })
}

func (s *server) exists(database string) bool {
	return s.query("test_db", "SELECT count(*) FROM pg_database WHERE datname = '"+database+"'") == "1"
}

func newManager(t *testing.T) (*tasks.Manager, string) {
	t.Helper()
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("needs pg_dump")
	}
	directory := t.TempDir()
	syncs, err := jobs.Open(directory, testKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(syncs.Close)
	manager, err := tasks.NewManager(directory, testKey, syncs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return manager, directory
}

func wait(t *testing.T, manager *tasks.Manager, id string) *tasks.Task {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		task, err := manager.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status != tasks.StatusRunning {
			return task
		}
	}
	t.Fatal("the task did not finish")
	return nil
}

func run(t *testing.T, manager *tasks.Manager, spec tasks.Spec, logins ...tasks.Login) *tasks.Task {
	t.Helper()
	task, err := manager.Start(logins, &spec)
	if err != nil {
		t.Fatal(err)
	}
	return wait(t, manager, task.ID)
}

func access(login tasks.Login) string { return auth.ConnectionAccess(login.Credentials) }

const shop = `CREATE TABLE customer (id int PRIMARY KEY, name text); INSERT INTO customer SELECT i, 'name ' || i FROM generate_series(1, 500) i;
	CREATE TABLE invoice (id int PRIMARY KEY, customer_id int REFERENCES customer); INSERT INTO invoice SELECT i, i FROM generate_series(1, 300) i`

func TestSyncEveryDatabase(t *testing.T) {
	manager, _ := newManager(t)
	from, to := newServer(t, "SOURCE"), newServer(t, "TARGET")
	to.prefix = from.prefix
	missing, changed, same := from.create("missing", shop), from.create("changed", shop), from.create("same", shop)
	to.create("changed", `CREATE TABLE customer (id int PRIMARY KEY); INSERT INTO customer VALUES (1), (900); CREATE TABLE only_here (id int)`)
	to.create("same", shop)
	to.drop(missing)
	items := []tasks.Item{{Database: missing, Target: missing, Create: true}, {Database: changed, Target: changed}, {Database: same, Target: same}}

	compared := run(t, manager, tasks.Spec{Kind: tasks.KindSync, Items: items}, from.login, to.login)
	if compared.Status != tasks.StatusDone || compared.Steps[0].Code != tasks.CodeMissingTarget || compared.Steps[1].Code != tasks.CodeDifferent || compared.Steps[2].Code != tasks.CodeSame {
		t.Fatalf("unexpected comparison %+v", compared)
	}
	if to.exists(missing) || to.query(changed, "SELECT count(*) FROM customer") != "2" {
		t.Fatal("comparing changed the target")
	}

	data := &jobs.Options{Insert: true, Update: true, Triggers: jobs.TriggersSkip}
	synced := run(t, manager, tasks.Spec{Kind: tasks.KindSync, Items: items, Structure: true, Data: data}, from.login, to.login)
	if synced.Status != tasks.StatusDone || synced.Steps[0].Code != tasks.CodeCreated {
		t.Fatalf("unexpected sync %+v", synced)
	}
	for database, rows := range map[string]string{missing: "500", changed: "501", same: "500"} {
		if got := to.query(database, "SELECT count(*) FROM customer"); got != rows {
			t.Fatalf("%s has %s customers, want %s", database, got, rows)
		}
	}
	if to.query(changed, "SELECT count(*) FROM invoice") != "300" || to.query(changed, "SELECT name FROM customer WHERE id = 1") != "name 1" || to.query(changed, "SELECT count(*) FROM only_here") != "0" {
		t.Fatal("the changed database was not synced completely")
	}
	if counts := synced.Steps[1].Counts; counts.Inserted != 799 || counts.Updated != 1 || counts.Extra != 1 {
		t.Fatalf("unexpected counts %+v", counts)
	}

	remove := *data
	remove.Delete = true
	if _, err := manager.Start([]tasks.Login{from.login, to.login}, &tasks.Spec{Kind: tasks.KindSync, Items: items, Data: &remove}); err == nil {
		t.Fatal("deleting needs a confirmation")
	}
	locked := to.login
	credentials := *locked.Credentials
	credentials.ReadOnly = true
	locked.Credentials = &credentials
	if _, err := manager.Start([]tasks.Login{from.login, locked}, &tasks.Spec{Kind: tasks.KindSync, Items: items, Data: data}); !errors.Is(err, tasks.ErrReadOnly) {
		t.Fatalf("a locked target must be refused, got %v", err)
	}
}

// follow collects what a running step reports until the task ends.
func follow(t *testing.T, manager *tasks.Manager, id string) (seen []tasks.Step, last *tasks.Task) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		task, err := manager.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status != tasks.StatusRunning {
			return seen, task
		}
		if len(task.Steps) > 0 && task.Steps[0].Progress != nil {
			seen = append(seen, task.Steps[0])
		}
	}
	t.Fatal("the task did not end")
	return nil, nil
}

func TestProgressOfRunningSteps(t *testing.T) {
	manager, _ := newManager(t)
	from, to := newServer(t, "SOURCE"), newServer(t, "TARGET")
	to.prefix = from.prefix
	const table = `CREATE TABLE big (id int PRIMARY KEY, v text);`
	database := from.create("progress", table+`INSERT INTO big SELECT i, repeat(md5(i::text), 5) FROM generate_series(1, 200000) i; ANALYZE big`)
	to.create("progress", table)
	copied := to.prefix + "copied"
	to.drop(copied)

	start := func(spec tasks.Spec) ([]tasks.Step, *tasks.Task) {
		task, err := manager.Start([]tasks.Login{from.login, to.login}, &spec)
		if err != nil {
			t.Fatal(err)
		}
		return follow(t, manager, task.ID)
	}
	seen, last := start(tasks.Spec{Kind: tasks.KindSync, Items: []tasks.Item{{Database: database, Target: database}}, Data: &jobs.Options{Insert: true, Triggers: jobs.TriggersSkip}})
	if last.Status != tasks.StatusDone || last.Steps[0].Counts.Inserted != 200000 || last.Steps[0].Progress != nil || last.Steps[0].Elapsed() <= 0 {
		t.Fatalf("unexpected sync %+v", last)
	}
	stages, share := map[jobs.Stage]bool{}, 0.0
	for i := range seen {
		p := seen[i].Progress
		stages[p.Stage] = true
		if p.Share < share || p.Share > 1 {
			t.Errorf("the progress went from %v to %v", share, p.Share)
		}
		share = p.Share
		if p.Stage == jobs.StageCompare && p.Rows > 0 && (p.Table != "public.big" || p.RowsTotal != 200000) {
			t.Errorf("unexpected comparison %+v", p)
		}
	}
	if !stages[tasks.StageRead] || !stages[jobs.StageCompare] || !stages[jobs.StageWrite] {
		t.Errorf("missing stages in %v", stages)
	}

	seen, last = start(tasks.Spec{Kind: tasks.KindClone, Items: []tasks.Item{{Database: database, Target: copied, Create: true}}})
	if last.Status != tasks.StatusDone || !slices.ContainsFunc(seen, func(s tasks.Step) bool { return s.Progress.Copied > 0 }) {
		t.Errorf("the clone never told its size: %+v", last)
	}
}

func TestBackupRestoreAndUpload(t *testing.T) {
	manager, directory := newManager(t)
	from, to := newServer(t, "SOURCE"), newServer(t, "TARGET")
	database := from.create("shop", shop)
	task := run(t, manager, tasks.Spec{Kind: tasks.KindBackup, Items: []tasks.Item{{Database: database}, {Database: from.prefix + "nowhere"}}}, from.login)
	if task.Status != tasks.StatusFailed || task.Steps[0].State != tasks.StateDone || task.Steps[1].State != tasks.StateFailed {
		t.Fatalf("unexpected backup %+v", task)
	}
	files, err := os.ReadDir(directory + "/backups")
	if err != nil || len(files) != 1 {
		t.Fatalf("a failed backup must leave no file: %v %v", files, err)
	}
	if backups, err := manager.Backups([]string{access(to.login)}); from.port != to.port && (err != nil || len(backups) > 0) {
		t.Fatalf("another login sees the backup: %v", err)
	}
	backups, err := manager.Backups([]string{access(from.login)})
	if err != nil || len(backups) != 1 || backups[0].Bytes == 0 || backups[0].Database != database {
		t.Fatalf("unexpected backups %v %+v", err, backups)
	}

	restored := to.prefix + "restored"
	to.drop(restored)
	restore := tasks.Spec{Kind: tasks.KindRestore, BackupID: backups[0].ID, Items: []tasks.Item{{Database: database, Target: restored, Create: true}}}
	if task := run(t, manager, restore, to.login); task.Status != tasks.StatusDone || to.query(restored, "SELECT count(*) FROM invoice") != "300" {
		t.Fatalf("unexpected restore %+v", task)
	}
	if task := run(t, manager, restore, to.login); task.Status != tasks.StatusFailed || !to.exists(restored) || to.query(restored, "SELECT count(*) FROM invoice") != "300" {
		t.Fatalf("restoring over an existing database must fail and leave it alone: %+v", task)
	}

	_, file, err := manager.OpenBackup(backups[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	held := []string{access(to.login)}
	id, err := manager.StartUpload(&to.login, "mine.dump")
	if err != nil {
		t.Fatal(err)
	}
	half := int64(len(content) / 2)
	if err := manager.WriteUpload(id, held, half, bytes.NewReader(content)); err == nil {
		t.Fatal("a gap in an upload must be refused")
	}
	if err := manager.WriteUpload(id, []string{"other"}, 0, bytes.NewReader(content)); !errors.Is(err, tasks.ErrNotFound) {
		t.Fatalf("another login may not upload: %v", err)
	}
	for _, offset := range []int64{0, half, half} { // the last part is sent twice
		end := int64(len(content))
		if offset == 0 {
			end = half
		}
		if err := manager.WriteUpload(id, held, offset, bytes.NewReader(content[offset:end])); err != nil {
			t.Fatal(err)
		}
	}
	uploaded, err := manager.FinishUpload(id, held)
	if err != nil || uploaded.Bytes != int64(len(content)) {
		t.Fatalf("unexpected upload %v %+v", err, uploaded)
	}
	restore.BackupID, restore.Items = uploaded.ID, []tasks.Item{{Database: "mine", Target: restored}}
	to.query(restored, "DELETE FROM invoice")
	if task := run(t, manager, restore, to.login); task.Status != tasks.StatusDone || to.query(restored, "SELECT count(*) FROM invoice") != "300" {
		t.Fatalf("unexpected replacement %+v", task)
	}
	id, err = manager.StartUpload(&to.login, "bad.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.WriteUpload(id, held, 0, strings.NewReader("DROP TABLE x;")); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.FinishUpload(id, held); err == nil {
		t.Fatal("SQL text is not a backup")
	}
	if err := manager.DeleteBackup(uploaded.ID); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(directory + "/backups"); len(files) != 1 {
		t.Fatalf("unexpected files %v", files)
	}
}

func TestStoppedCloneLeavesNothingAndContinues(t *testing.T) {
	manager, _ := newManager(t)
	from := newServer(t, "SOURCE")
	database := from.create("big", `CREATE TABLE big AS SELECT i, repeat(md5(i::text), 20) AS t FROM generate_series(1, 300000) i`)
	copied := from.prefix + "copy"
	from.drop(copied)
	spec := tasks.Spec{Kind: tasks.KindClone, Items: []tasks.Item{{Database: database, Target: copied, Create: true}}}
	task, err := manager.Start([]tasks.Login{from.login, from.login}, &spec)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); !from.exists(copied) && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	manager.Stop(task.ID)
	stopped := wait(t, manager, task.ID)
	if stopped.Status != tasks.StatusStopped || stopped.Steps[0].State != tasks.StateStopped || from.exists(copied) {
		t.Fatalf("a stopped clone left something behind: %+v", stopped)
	}
	if _, err := manager.Retry(task.ID, []tasks.Login{from.login, from.login}); err != nil {
		t.Fatal(err)
	}
	if done := wait(t, manager, task.ID); done.Status != tasks.StatusDone || from.query(copied, "SELECT count(*) FROM big") != "300000" {
		t.Fatalf("unexpected clone %+v", done)
	}
	// Another address of the same server must not hide that both are the same.
	alias := from.login
	credentials := *alias.Credentials
	credentials.Values = map[string]string{"Hostname": "127.0.0.1", "Port": from.port, "Username": "user", "Password": testPassword, "Database": "test_db"}
	alias.Credentials = &credentials
	itself := run(t, manager, tasks.Spec{Kind: tasks.KindClone, Items: []tasks.Item{{Database: copied, Target: copied}}}, from.login, alias)
	if itself.Status != tasks.StatusFailed || !strings.Contains(itself.Steps[0].Error, "same database") {
		t.Fatalf("a database replaced itself: %+v", itself)
	}
}

func TestScriptsSearchesAndMaintenance(t *testing.T) {
	manager, _ := newManager(t)
	from := newServer(t, "SOURCE")
	first, second := from.create("a", shop), from.create("b", "")
	items := []tasks.Item{{Database: second}, {Database: first}}
	script := tasks.Spec{Kind: tasks.KindScript, Items: items, Script: "UPDATE customer SET name = 'x'", Mode: dbtools.ScriptTransaction, StopOnError: true}
	task := run(t, manager, script, from.login)
	if task.Status != tasks.StatusFailed || task.Steps[0].State != tasks.StateFailed || task.Steps[1].Code != tasks.CodeEarlierFailed || from.query(first, "SELECT count(*) FROM customer WHERE name = 'x'") != "0" {
		t.Fatalf("the script must stop at the first error: %+v", task)
	}
	from.query(second, shop)
	if _, err := manager.Retry(task.ID, []tasks.Login{from.login}); err != nil {
		t.Fatal(err)
	}
	if task = wait(t, manager, task.ID); task.Status != tasks.StatusDone || from.query(first, "SELECT count(*) FROM customer WHERE name = 'x'") != "500" || task.Steps[1].Results[0].Command != "UPDATE 500" {
		t.Fatalf("unexpected retry %+v", task)
	}
	script.Mode, script.Script = dbtools.ScriptDryRun, "DELETE FROM invoice"
	if task := run(t, manager, script, from.login); task.Status != tasks.StatusDone || from.query(first, "SELECT count(*) FROM invoice") != "300" {
		t.Fatalf("unexpected dry run %+v", task)
	}
	search := run(t, manager, tasks.Spec{Kind: tasks.KindSearch, Items: items, Term: "299", Exact: true}, from.login)
	if search.Status != tasks.StatusDone || len(search.Steps[1].Search.Matches) != 3 {
		t.Fatalf("unexpected search %+v", search.Steps[1].Search)
	}
	if task := run(t, manager, tasks.Spec{Kind: tasks.KindMaintain, Items: items[:1], Action: dbtools.MaintainVacuum}, from.login); task.Status != tasks.StatusDone {
		t.Fatalf("unexpected maintenance %+v", task)
	}
}

func TestSchedules(t *testing.T) {
	manager, directory := newManager(t)
	from := newServer(t, "SOURCE")
	database := from.create("nightly", shop)
	held := []string{access(from.login)}
	schedule, err := manager.SaveSchedule([]tasks.Login{from.login}, &tasks.Schedule{
		Name: " nightly ", Cadence: tasks.Cadence{Unit: tasks.UnitDay, Clock: "02:30", Zone: "Asia/Jakarta"},
		Spec: tasks.Spec{Kind: tasks.KindBackup, Items: []tasks.Item{{Database: database}}, KeepLast: 2},
	})
	if err != nil || schedule.Name != "nightly" {
		t.Fatalf("unexpected schedule %v %+v", err, schedule)
	}
	ids := make([]string, 0, 3)
	for range 3 {
		task, err := manager.RunSchedule(schedule.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task = wait(t, manager, task.ID); task.Status != tasks.StatusDone {
			t.Fatalf("unexpected run %+v", task)
		}
		ids = append(ids, task.Steps[0].BackupID)
	}
	backups, err := manager.Backups(held)
	if err != nil || len(backups) != 2 || slices.ContainsFunc(backups, func(b *tasks.Backup) bool { return b.ID == ids[0] }) {
		t.Fatalf("the oldest backup must go: %v %+v", err, backups)
	}

	// A run that was due while the server was down starts once it is back.
	manager.RunDue(schedule.NextRun.Add(48 * time.Hour))
	schedules, err := manager.Schedules(held)
	if err != nil || len(schedules) != 1 || schedules[0].LastTaskID == "" || !schedules[0].NextRun.After(schedule.NextRun.Add(48*time.Hour)) {
		t.Fatalf("unexpected schedules %v %+v", err, schedules[0])
	}
	wait(t, manager, schedules[0].LastTaskID)
	edited := *schedules[0]
	edited.Name, edited.LastTaskID, edited.LastRun = "weekly", "", nil
	if saved, err := manager.SaveSchedule([]tasks.Login{from.login}, &edited); err != nil || saved.LastTaskID != schedules[0].LastTaskID || saved.LastRun == nil {
		t.Fatalf("editing a schedule must keep its last run: %v %+v", err, saved)
	}
	for _, name := range []string{"/whodb-tools.db", "/whodb-tools.db-wal"} {
		if content, err := os.ReadFile(directory + name); err != nil || bytes.Contains(content, []byte("jio53")) || bytes.Contains(content, []byte(database)) {
			t.Fatalf("the store shows secrets in %s: %v", name, err)
		}
	}
	if err := manager.StopWrites(held[0]); err != nil {
		t.Fatal(err)
	}
	if schedules, _ = manager.Schedules(held); !schedules[0].Enabled {
		t.Fatal("locking a connection must not turn off its backups")
	}
	if err := manager.DeleteSchedule(schedule.ID); err != nil {
		t.Fatal(err)
	}
	if schedules, _ = manager.Schedules(held); len(schedules) != 0 {
		t.Fatal("the schedule is still there")
	}
}

// A database that the first run creates exists for every later one.
func TestScheduledSyncOfNewDatabaseRunsAgain(t *testing.T) {
	manager, _ := newManager(t)
	from, to := newServer(t, "SOURCE"), newServer(t, "TARGET")
	to.prefix = from.prefix
	database := from.create("fresh", shop)
	to.drop(database)
	schedule, err := manager.SaveSchedule([]tasks.Login{from.login, to.login}, &tasks.Schedule{
		Name: "copy", Cadence: tasks.Cadence{Unit: tasks.UnitHours, Every: 1},
		Spec: tasks.Spec{Kind: tasks.KindSync, Structure: true, Data: &jobs.Options{Insert: true, Triggers: jobs.TriggersSkip}, Items: []tasks.Item{{Database: database, Target: database, Create: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, rows := range []string{"500", "501", "501"} {
		task, err := manager.RunSchedule(schedule.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task = wait(t, manager, task.ID); task.Status != tasks.StatusDone || to.query(database, "SELECT count(*) FROM customer") != rows {
			t.Fatalf("unexpected run %+v", task)
		}
		if rows == "500" {
			from.query(database, "INSERT INTO customer VALUES (501, 'late')")
		} else {
			to.query("test_db", "DROP DATABASE IF EXISTS "+database+" WITH (FORCE)")
		}
	}
	held := []string{access(from.login), access(to.login)}
	schedules, err := manager.Schedules(held)
	if err != nil || schedules[0].LastStatus != tasks.StatusDone {
		t.Fatalf("the last result is missing: %v %+v", err, schedules)
	}
	from.query("test_db", "DROP DATABASE "+database+" WITH (FORCE)")
	task, err := manager.RunSchedule(schedule.ID)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, manager, task.ID)
	if schedules, _ = manager.Schedules(held); schedules[0].LastStatus != tasks.StatusFailed {
		t.Fatalf("a failed run must be visible: %+v", schedules[0])
	}
}

func TestEditedScheduleStaysPausedAndInPlace(t *testing.T) {
	manager, _ := newManager(t)
	from := newServer(t, "SOURCE")
	save := func(schedule *tasks.Schedule) *tasks.Schedule {
		t.Helper()
		saved, err := manager.SaveSchedule([]tasks.Login{from.login}, schedule)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	spec := tasks.Spec{Kind: tasks.KindBackup, All: true, KeepLast: 1}
	cadence := tasks.Cadence{Unit: tasks.UnitHours, Every: 1}
	first := save(&tasks.Schedule{Name: "first", Spec: spec, Cadence: cadence})
	second := save(&tasks.Schedule{Name: "second", Spec: spec, Cadence: cadence})
	if err := manager.SetScheduleEnabled(second.ID, false); err != nil {
		t.Fatal(err)
	}
	save(&tasks.Schedule{ID: second.ID, Name: "renamed", Spec: spec, Cadence: cadence})
	schedules, err := manager.Schedules([]string{access(from.login)})
	if err != nil || len(schedules) != 2 || schedules[0].ID != first.ID || schedules[1].Name != "renamed" || schedules[1].Enabled {
		t.Fatalf("unexpected schedules %v %+v", err, schedules)
	}
}

func TestDataSyncNamesTablesMissingInTarget(t *testing.T) {
	manager, _ := newManager(t)
	from, to := newServer(t, "SOURCE"), newServer(t, "TARGET")
	to.prefix = from.prefix
	database := from.create("partly", shop)
	to.create("partly", "CREATE TABLE customer (id int PRIMARY KEY, name text)")
	task := run(t, manager, tasks.Spec{Kind: tasks.KindSync, Data: &jobs.Options{Insert: true, Triggers: jobs.TriggersSkip}, Items: []tasks.Item{{Database: database, Target: database}}}, from.login, to.login)
	if task.Status != tasks.StatusDone || task.Steps[0].State != tasks.StateWarning || !strings.Contains(strings.Join(task.Steps[0].Notes, " "), "public.invoice") {
		t.Fatalf("the missing table is not mentioned: %+v", task.Steps[0])
	}
}
