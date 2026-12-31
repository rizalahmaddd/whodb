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

package postgres

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
)

func requireDump(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("needs pg_dump")
	}
}

func newToolSides(t *testing.T) (source, target *syncSide) {
	t.Helper()
	return newSyncSide(t, "source"), newSyncSide(t, "target")
}

func findDatabase(t *testing.T, side *syncSide, name string) *dbtools.Database {
	t.Helper()
	databases, err := postgresIntegrationPlugin(t).Databases(t.Context(), side.Config)
	if err != nil {
		t.Fatal(err)
	}
	for i := range databases {
		if databases[i].Name == name {
			return &databases[i]
		}
	}
	return nil
}

func TestToolsCopyDatabaseToAnotherServer(t *testing.T) {
	requireDump(t)
	plugin := postgresIntegrationPlugin(t)
	source, target := newToolSides(t)
	source.exec(t, `CREATE TYPE mood AS ENUM ('ok', 'bad'); CREATE TABLE a (id serial PRIMARY KEY, m mood, note text);
		CREATE TABLE p (id int, day date) PARTITION BY RANGE (day); CREATE TABLE p1 PARTITION OF p FOR VALUES FROM ('2026-01-01') TO ('2027-01-01');
		INSERT INTO a (m, note) SELECT 'ok', 'row ' || i FROM generate_series(1, 5000) i; INSERT INTO p VALUES (1, '2026-05-05');
		CREATE VIEW v AS SELECT count(*) AS n FROM a`)
	name := `Copy "of' ` + source.Database[len(source.Database)-5:]
	if err := plugin.CreateDatabase(t.Context(), target.Config, name, findDatabase(t, source, source.Database)); err != nil {
		t.Fatal(err)
	}
	copied := target.Config.ForDatabase(name)
	reader, writer := io.Pipe()
	go func() {
		writer.CloseWithError(plugin.Dump(t.Context(), source.Config, dbtools.DumpOptions{}, writer))
	}()
	warnings, err := plugin.Restore(t.Context(), copied, dbtools.RestoreOptions{}, reader)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("restore: %v %q", err, warnings)
	}
	results, err := plugin.RunScript(t.Context(), copied, "SELECT n FROM v; SELECT count(*) FROM p1", dbtools.ScriptReadOnly)
	if err != nil || *results[0].Rows[0][0] != "5000" || *results[1].Rows[0][0] != "1" {
		t.Fatalf("unexpected copy: %v %+v", err, results)
	}
	if findDatabase(t, target, name) == nil {
		t.Fatal("the new database is not listed")
	}
	if err := plugin.DropDatabase(t.Context(), target.Config, name); err != nil {
		t.Fatal(err)
	}
}

func TestToolsRestoreReplacesAllOrNothing(t *testing.T) {
	requireDump(t)
	plugin := postgresIntegrationPlugin(t)
	source, target := newToolSides(t)
	source.exec(t, `CREATE TABLE kept (id int PRIMARY KEY); INSERT INTO kept VALUES (1), (2)`)
	target.exec(t, `CREATE TABLE kept (id int PRIMARY KEY, old text); INSERT INTO kept VALUES (9, 'x'); CREATE TABLE other (id int)`)
	var dump bytes.Buffer
	if err := plugin.Dump(t.Context(), source.Config, dbtools.DumpOptions{}, &dump); err != nil {
		t.Fatal(err)
	}
	broken := bytes.NewReader(dump.Bytes()[:dump.Len()-20])
	if _, err := plugin.Restore(t.Context(), target.Config, dbtools.RestoreOptions{Replace: true}, broken); err == nil {
		t.Fatal("a truncated backup must fail")
	}
	if got := target.text(t, "SELECT max(old) FROM kept"); got != "x" {
		t.Fatalf("a failed restore changed the target: %s", got)
	}
	if _, err := plugin.Restore(t.Context(), target.Config, dbtools.RestoreOptions{Replace: true}, &dump); err != nil {
		t.Fatal(err)
	}
	if got := target.text(t, "SELECT string_agg(id::text, ',') FROM kept"); got != "1,2" {
		t.Fatalf("unexpected rows %s", got)
	}
	if got := target.text(t, "SELECT count(*) FROM other"); got != "0" {
		t.Fatal("tables outside the backup must stay")
	}
	// Filling a database that already has the objects reports what it skipped.
	dump.Reset()
	if err := plugin.Dump(t.Context(), source.Config, dbtools.DumpOptions{}, &dump); err != nil {
		t.Fatal(err)
	}
	warnings, err := plugin.Restore(t.Context(), target.Config, dbtools.RestoreOptions{}, &dump)
	if err != nil || len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), "already exists") {
		t.Fatalf("expected warnings, got %v %q", err, warnings)
	}
	t.Logf("warnings: %q", warnings)
	if _, err := plugin.Restore(t.Context(), target.Config, dbtools.RestoreOptions{}, strings.NewReader("DROP TABLE kept;")); err == nil {
		t.Fatal("plain SQL is not a backup")
	}
}

func TestToolsScriptModes(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, `CREATE TABLE parent (id int PRIMARY KEY); CREATE TABLE child (id int REFERENCES parent DEFERRABLE INITIALLY DEFERRED)`)
	results, err := plugin.RunScript(t.Context(), side.Config, "INSERT INTO parent VALUES (1), (2); SELECT * FROM parent ORDER BY id", dbtools.ScriptDryRun)
	if err != nil || results[0].Command != "INSERT 0 2" || len(results[1].Rows) != 2 {
		t.Fatalf("dry run: %v %+v", err, results)
	}
	if got := side.text(t, "SELECT count(*) FROM parent"); got != "0" {
		t.Fatalf("a dry run left %s rows", got)
	}
	if _, err := plugin.RunScript(t.Context(), side.Config, "INSERT INTO child VALUES (7)", dbtools.ScriptDryRun); err == nil {
		t.Fatal("a dry run must check deferred constraints")
	}
	for _, script := range []string{"INSERT INTO parent VALUES (1); COMMIT", "/* x */ commit", "INSERT INTO parent VALUES (1); DO $$ BEGIN COMMIT; END $$", "COPY parent FROM STDIN"} {
		if _, err := plugin.RunScript(t.Context(), side.Config, script, dbtools.ScriptDryRun); err == nil {
			t.Fatalf("%q must be refused", script)
		}
	}
	if _, err := plugin.RunScript(t.Context(), side.Config, "INSERT INTO parent VALUES (1); SELECT 1/0", dbtools.ScriptTransaction); err == nil || !strings.Contains(err.Error(), "statement 2") {
		t.Fatalf("unexpected error %v", err)
	}
	if _, err := plugin.RunScript(t.Context(), side.Config, "INSERT INTO parent VALUES (1)", dbtools.ScriptReadOnly); err == nil {
		t.Fatal("read-only mode must refuse writes")
	}
	if got := side.text(t, "SELECT count(*) FROM parent"); got != "0" {
		t.Fatalf("failed scripts left %s rows", got)
	}
	if _, err := plugin.RunScript(t.Context(), side.Config, "INSERT INTO parent VALUES (1); VACUUM parent", dbtools.ScriptSeparate); err != nil {
		t.Fatal(err)
	}
	if got := side.text(t, "SELECT count(*) FROM parent"); got != "1" {
		t.Fatalf("expected 1 row, got %s", got)
	}
}

func TestToolsActivityAndEndSession(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, "CREATE TABLE locked (id int)")
	blocker, err := pgx.Connect(t.Context(), side.url)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(t.Context())
	if _, err := blocker.Exec(t.Context(), "BEGIN; LOCK TABLE locked"); err != nil {
		t.Fatal(err)
	}
	waiting := make(chan error, 1)
	go func() { _, err := side.conn.Exec(t.Context(), "SELECT * FROM locked"); waiting <- err }()
	var blocked, blocking *dbtools.Session
	for deadline := time.Now().Add(10 * time.Second); blocked == nil && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		activity, err := plugin.Activity(t.Context(), side.Config)
		if err != nil {
			t.Fatal(err)
		}
		for i := range activity.Sessions {
			if session := &activity.Sessions[i]; session.Database == side.Database && len(session.BlockedBy) > 0 {
				blocked = session
			} else if session.Database == side.Database && strings.HasPrefix(session.State, "idle in transaction") {
				blocking = session
			}
		}
		if activity.MaxConnections == 0 || activity.Version == "" || activity.Limited {
			t.Fatalf("unexpected server %+v", activity)
		}
	}
	if blocked == nil || blocking == nil || !slices.Contains(blocked.BlockedBy, blocking.PID) || blocked.Query != "SELECT * FROM locked" {
		t.Fatalf("unexpected sessions %+v %+v", blocked, blocking)
	}
	if ended, err := plugin.EndSession(t.Context(), side.Config, blocked.PID, "2001-01-01 00:00:00+00", false); err != nil || ended {
		t.Fatalf("another start time must not match: %v %v", ended, err)
	}
	if ended, err := plugin.EndSession(t.Context(), side.Config, blocked.PID, blocked.StartedAt, false); err != nil || !ended {
		t.Fatalf("cancel: %v %v", ended, err)
	}
	if err := <-waiting; err == nil || !strings.Contains(err.Error(), "canceling statement") {
		t.Fatalf("unexpected result %v", err)
	}
	if ended, err := plugin.EndSession(t.Context(), side.Config, blocking.PID, blocking.StartedAt, true); err != nil || !ended {
		t.Fatalf("terminate: %v %v", ended, err)
	}
}

func TestToolsHealth(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, `CREATE TABLE parent (id int PRIMARY KEY, a int, b int);
		INSERT INTO parent SELECT i, i AS a, i AS b FROM generate_series(1, 20000) i;
		CREATE INDEX parent_a ON parent (a); CREATE INDEX parent_ab ON parent (a, b); CREATE INDEX parent_id ON parent (id); CREATE INDEX parent_b_desc ON parent (b DESC);
		CREATE TABLE child (id serial PRIMARY KEY, parent_id int REFERENCES parent); INSERT INTO child (parent_id) SELECT i FROM generate_series(1, 2000) i;
		SELECT setval('child_id_seq', 2000000000)`)
	side.exec(t, "ANALYZE")
	health, err := plugin.Health(t.Context(), side.Config)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, issue := range health.Indexes {
		codes[issue.Name] = issue.Code + ":" + issue.Twin
	}
	if codes["parent_a"] != "duplicate:parent_ab" || codes["parent_id"] != "duplicate:parent_pkey" || codes["parent_b_desc"] != "unused:" || codes["parent_pkey"] != "" {
		t.Fatalf("unexpected indexes %v", codes)
	}
	if len(health.ForeignKeys) != 1 || health.ForeignKeys[0].Fix != `CREATE INDEX CONCURRENTLY ON "public"."child" ("parent_id");` {
		t.Fatalf("unexpected foreign keys %+v", health.ForeignKeys)
	}
	if len(health.Sequences) != 1 || health.Sequences[0].Max != 2147483647 || health.Sequences[0].Percent < 90 {
		t.Fatalf("unexpected sequences %+v", health.Sequences)
	}
	if len(health.Tables) != 2 || health.Bytes == 0 || health.Tables[0].Bytes == 0 {
		t.Fatalf("unexpected tables %+v", health.Tables)
	}
	for _, action := range []dbtools.MaintenanceAction{dbtools.MaintainVacuum, dbtools.MaintainAnalyze, dbtools.MaintainReindex} {
		if _, err := plugin.Maintain(t.Context(), side.Config, action, "public", "parent"); err != nil {
			t.Fatalf("%s: %v", action, err)
		}
	}
	if _, err := plugin.Maintain(t.Context(), side.Config, dbtools.MaintainAnalyze, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestToolsStatementsAndExplain(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	stats, err := plugin.Statements(t.Context(), side.Config, dbtools.OrderTotalTime)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Installed {
		t.Fatal("the extension is not there yet")
	}
	if stats.Loaded {
		if err := plugin.EnableStatements(t.Context(), side.Config); err != nil {
			t.Fatal(err)
		}
		side.exec(t, "CREATE TABLE seen (id int PRIMARY KEY)")
		side.text(t, "SELECT count(*) FROM seen WHERE id > 5")
		for _, order := range []dbtools.StatementOrder{dbtools.OrderTotalTime, dbtools.OrderMeanTime, dbtools.OrderCalls} {
			if stats, err = plugin.Statements(t.Context(), side.Config, order); err != nil || len(stats.Statements) == 0 {
				t.Fatalf("%s: %v %+v", order, err, stats)
			}
		}
		if !slices.ContainsFunc(stats.Statements, func(s dbtools.Statement) bool { return strings.Contains(s.Query, "FROM seen") }) {
			t.Fatalf("the query is missing: %+v", stats.Statements)
		}
		if err := plugin.ResetStatements(t.Context(), side.Config); err != nil {
			t.Fatal(err)
		}
	}
	side.exec(t, "CREATE TABLE explained (id int PRIMARY KEY)")
	for query, analyze := range map[string]bool{"SELECT * FROM explained WHERE id = 5;": true, "SELECT * FROM explained WHERE id = 7": false, "SELECT * FROM explained WHERE id = $1": false, "DELETE FROM explained": false} {
		plan, err := plugin.Explain(t.Context(), side.Config, query, analyze)
		if err != nil || !strings.Contains(plan, "explained") || strings.Contains(plan, "actual") != analyze {
			t.Fatalf("%s: %v\n%s", query, err, plan)
		}
	}
	for _, query := range []string{"DELETE FROM explained", "SELECT 1; SELECT 2", "ANALYZE DELETE FROM explained"} {
		if plan, err := plugin.Explain(t.Context(), side.Config, query, true); err == nil {
			t.Fatalf("%s must be refused, got %s", query, plan)
		}
	}
}

func TestToolsRoles(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, `CREATE SCHEMA "Shop"; CREATE TABLE "Shop".item (id serial PRIMARY KEY); INSERT INTO "Shop".item DEFAULT VALUES`)
	role, password := `Rea"der `+side.Database, `pä'ss\word`
	apply := func(change *dbtools.RoleChange) error {
		t.Helper()
		change.Role = role
		statements, err := plugin.PlanRoleChange(t.Context(), side.Config, change)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range statements {
			if change.Password != "" && strings.Contains(statement.Shown, "SCRAM") || change.Password != "" && strings.Contains(statement.SQL, change.Password) {
				t.Fatalf("a secret is shown: %s", statement.Shown)
			}
		}
		_, err = plugin.ApplyRoleChange(t.Context(), side.Config, statements)
		return err
	}
	if err := apply(&dbtools.RoleChange{Action: dbtools.RoleCreate, Password: password, Databases: []string{side.Database}, Access: dbtools.AccessRead}); err != nil {
		t.Fatal(err)
	}
	login := *side.Config.Credentials
	login.Username, login.Password = role, password
	config := *side.Config
	config.Credentials = &login
	try := func(sql string) error {
		_, err := plugin.RunScript(t.Context(), &config, sql, dbtools.ScriptTransaction)
		return err
	}
	side.exec(t, `CREATE TABLE "Shop".later (id serial PRIMARY KEY)`)
	if err := try(`SELECT * FROM "Shop".item; SELECT * FROM "Shop".later`); err != nil {
		t.Fatalf("a reader cannot read: %v", err)
	}
	if try(`INSERT INTO "Shop".item DEFAULT VALUES`) == nil {
		t.Fatal("a reader can write")
	}
	if err := apply(&dbtools.RoleChange{Action: dbtools.RoleGrant, Databases: []string{side.Database}, Access: dbtools.AccessWrite}); err != nil {
		t.Fatal(err)
	}
	if err := try(`INSERT INTO "Shop".item DEFAULT VALUES; DELETE FROM "Shop".later`); err != nil {
		t.Fatalf("a writer cannot write: %v", err)
	}
	password = "second"
	login.Password = password
	if err := apply(&dbtools.RoleChange{Action: dbtools.RolePassword, Password: password}); err != nil {
		t.Fatal(err)
	}
	if err := try("SELECT 1"); err != nil {
		t.Fatalf("the new password does not work: %v", err)
	}
	if err := apply(&dbtools.RoleChange{Action: dbtools.RoleRevoke, Databases: []string{side.Database}}); err != nil {
		t.Fatal(err)
	}
	if try(`SELECT * FROM "Shop".item`) == nil {
		t.Fatal("access was not revoked")
	}
	side.exec(t, `GRANT CREATE ON SCHEMA "Shop" TO "`+strings.ReplaceAll(role, `"`, `""`)+`"; GRANT USAGE ON SCHEMA "Shop" TO "`+strings.ReplaceAll(role, `"`, `""`)+`"`)
	if err := try(`CREATE TABLE "Shop".mine (id int)`); err != nil {
		t.Fatal(err)
	}
	if err := apply(&dbtools.RoleChange{Action: dbtools.RoleDrop}); err != nil {
		t.Fatal(err)
	}
	if got := side.text(t, `SELECT tableowner FROM pg_tables WHERE tablename = 'mine'`); got != "user" {
		t.Fatalf("the table went to %s", got)
	}
	roles, err := plugin.Roles(t.Context(), side.Config)
	if err != nil || slices.ContainsFunc(roles, func(r dbtools.Role) bool { return r.Name == role }) || !slices.ContainsFunc(roles, func(r dbtools.Role) bool { return r.Current }) {
		t.Fatalf("unexpected roles %v %+v", err, roles)
	}
}

func TestToolsSearch(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, `CREATE TABLE customer (id bigint PRIMARY KEY, email varchar(50), extra jsonb, code char(5), ref uuid, total numeric(10,2));
		INSERT INTO customer VALUES (42, 'a_b@x.test', '{"city":"Bandung"}', 'ab', 'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11', 12.50), (43, 'aXb@x.test', NULL, '42', NULL, 42);
		CREATE VIEW customer_mail AS SELECT email FROM customer; CREATE FUNCTION mail_customer() RETURNS int LANGUAGE sql AS 'SELECT 1'`)
	names, err := plugin.SearchNames(t.Context(), side.Config, "CUSTOMER", 50)
	if err != nil {
		t.Fatal(err)
	}
	kinds := make([]string, 0, len(names))
	for _, match := range names {
		kinds = append(kinds, match.Kind+":"+match.Name)
	}
	for _, want := range []string{"table:customer", "view:customer_mail", "function:mail_customer", "index:customer_pkey"} {
		if !slices.Contains(kinds, want) {
			t.Fatalf("%s is missing in %v", want, kinds)
		}
	}
	for _, test := range []struct {
		term  string
		exact bool
		want  []string
	}{
		{"a_b", false, []string{"email"}}, {"bandung", false, []string{"extra"}}, {"a_b@x.test", true, []string{"email"}}, {"42", true, []string{"code", "id", "total"}},
		{"A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11", true, []string{"ref"}}, {"12.5", true, []string{"total"}}, {"'; DROP TABLE customer; --", true, nil}, {`\`, false, nil},
	} {
		search, err := plugin.SearchValues(t.Context(), side.Config, test.term, test.exact)
		if err != nil || len(search.Skipped) > 0 || search.Tables != 1 {
			t.Fatalf("%s: %v %+v", test.term, err, search)
		}
		columns := []string{}
		for _, match := range search.Matches {
			columns = append(columns, match.Column)
			if len(match.Rows) != 1 {
				t.Fatalf("%s: unexpected rows %+v", test.term, match)
			}
		}
		slices.Sort(columns)
		if !slices.Equal(columns, test.want) && len(columns)+len(test.want) > 0 {
			t.Fatalf("%s: found %v, want %v", test.term, columns, test.want)
		}
	}
}

func TestToolsDumpOverTLS(t *testing.T) {
	requireDump(t)
	authority := os.Getenv("WHODB_TOOLS_TEST_CA")
	if authority == "" {
		t.Skip("needs WHODB_TOOLS_TEST_CA, the certificate of the target server")
	}
	content, err := os.ReadFile(authority)
	if err != nil {
		t.Fatal(err)
	}
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "target")
	side.exec(t, "CREATE TABLE secured (id int)")
	secure := func(name string, ca string) error {
		credentials, config := *side.Config.Credentials, *side.Config
		credentials.Advanced = append(slices.Clone(credentials.Advanced),
			engine.Record{Key: "SSL Mode", Value: "verify-full"}, engine.Record{Key: "SSL CA Content", Value: ca}, engine.Record{Key: "SSL Server Name", Value: name})
		config.Credentials = &credentials
		var dump bytes.Buffer
		err := plugin.Dump(t.Context(), &config, dbtools.DumpOptions{}, &dump)
		if err == nil && dump.Len() == 0 {
			t.Fatal("empty backup")
		}
		return err
	}
	if err := secure("localhost", string(content)); err != nil {
		t.Fatal(err)
	}
	if err := secure("other.example", string(content)); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("a wrong server name must be refused, got %v", err)
	}
}

// asRole returns the configuration of a new login without any special rights.
func asRole(t *testing.T, side *syncSide) (*engine.PluginConfig, string) {
	t.Helper()
	role := "plain_" + strings.ToLower(rand.Text()[:10])
	side.exec(t, "CREATE ROLE "+role+" LOGIN CREATEROLE PASSWORD 'plain'")
	t.Cleanup(func() {
		_, _ = side.conn.Exec(context.Background(), "DROP OWNED BY "+role+"; DROP ROLE "+role)
	})
	login := *side.Config.Credentials
	login.Username, login.Password = role, "plain"
	config := *side.Config
	config.Credentials = &login
	return &config, role
}

func TestToolsMaintenanceReportsSkippedTables(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, "CREATE TABLE theirs (id int)")
	config, role := asRole(t, side)
	notes, err := plugin.Maintain(t.Context(), config, dbtools.MaintainVacuum, "public", "theirs")
	if err != nil || len(notes) == 0 || !strings.Contains(notes[0], "theirs") {
		t.Fatalf("a skipped table must be reported: %v %v", err, notes)
	}
	side.exec(t, "DROP TABLE theirs; ALTER DATABASE "+side.Database+" OWNER TO "+role)
	if notes, err := plugin.Maintain(t.Context(), config, dbtools.MaintainVacuum, "", ""); err != nil || len(notes) != 0 {
		t.Fatalf("shared catalogs concern nobody: %v %v", err, notes)
	}
	side.exec(t, "ALTER DATABASE "+side.Database+` OWNER TO "user"`)
	if notes, err := plugin.Maintain(t.Context(), side.Config, dbtools.MaintainReindex, "pg_catalog", "pg_class"); err == nil {
		t.Fatalf("system tables cannot be rebuilt concurrently: %v", notes)
	}
}

func TestToolsRolesReportMissingGrants(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	config, role := asRole(t, side)
	side.exec(t, "CREATE TABLE theirs (id int); GRANT SELECT ON theirs TO "+role)
	reader := role + "_reader"
	t.Cleanup(func() {
		_, _ = side.conn.Exec(context.Background(), "DROP OWNED BY "+reader+"; DROP ROLE "+reader)
	})
	change := &dbtools.RoleChange{Action: dbtools.RoleCreate, Role: reader, Password: "x", Databases: []string{side.Database}, Access: dbtools.AccessRead}
	statements, err := plugin.PlanRoleChange(t.Context(), config, change)
	if err != nil {
		t.Fatal(err)
	}
	warnings, err := plugin.ApplyRoleChange(t.Context(), config, statements)
	if err != nil || !strings.Contains(strings.Join(warnings, " "), "theirs") {
		t.Fatalf("a grant without effect must be reported: %v %v", err, warnings)
	}
	if strings.Contains(strings.Join(warnings, " "), "for column") {
		t.Fatalf("a table must be reported once, not per column: %v", warnings)
	}
}

func TestToolsHealthFixesCanRun(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, `CREATE TABLE parent (id int PRIMARY KEY);
		CREATE TABLE child (id int, parent_id int REFERENCES parent) PARTITION BY RANGE (id);
		CREATE TABLE child_1 PARTITION OF child FOR VALUES FROM (0) TO (100000);
		INSERT INTO child SELECT i, NULL FROM generate_series(1, 5000) i;
		CREATE INDEX left_ccnew ON child_1 (id); CREATE INDEX broken ON child_1 (parent_id, id);
		UPDATE pg_index SET indisvalid = false WHERE indexrelid IN ('left_ccnew'::regclass, 'broken'::regclass); ANALYZE`)
	health, err := plugin.Health(t.Context(), side.Config)
	if err != nil {
		t.Fatal(err)
	}
	if len(health.ForeignKeys) != 1 || health.ForeignKeys[0].Table != "child_1" {
		t.Fatalf("unexpected foreign keys %+v", health.ForeignKeys)
	}
	fixes := map[string]string{}
	for _, index := range health.Indexes {
		fixes[index.Name] = index.Fix
	}
	if !strings.HasPrefix(fixes["left_ccnew"], "DROP INDEX") || !strings.HasPrefix(fixes["broken"], "REINDEX") {
		t.Fatalf("unexpected fixes %v", fixes)
	}
	script := health.ForeignKeys[0].Fix + fixes["left_ccnew"] + fixes["broken"]
	if _, err := plugin.RunScript(t.Context(), side.Config, script, dbtools.ScriptSeparate); err != nil {
		t.Fatalf("%s: %v", script, err)
	}
}

func TestToolsSearchPartsOfNumbersAndDates(t *testing.T) {
	plugin := postgresIntegrationPlugin(t)
	side := newSyncSide(t, "source")
	side.exec(t, `CREATE TABLE bill (t text, number bigint, due date, ratio float8, ref uuid);
		INSERT INTO bill VALUES ('x', 9081234, '2026-12-31', 0.25, 'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11')`)
	for _, test := range []struct {
		term  string
		exact bool
		want  string
	}{{"8123", false, "number"}, {"2026-12", false, "due"}, {"2026-12-31", true, "due"}, {"0.25", true, "ratio"}, {"9c0b-4ef8", false, "ref"}, {"x", true, "t"}} {
		search, err := plugin.SearchValues(t.Context(), side.Config, test.term, test.exact)
		if err != nil || len(search.Skipped) > 0 || len(search.Matches) != 1 || search.Matches[0].Column != test.want || !strings.Contains(search.Matches[0].Rows[0], `"number":9081234`) {
			t.Errorf("%s: %v %+v", test.term, err, search)
		}
	}
}
