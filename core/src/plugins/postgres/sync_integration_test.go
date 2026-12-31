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
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/dbsync/jobs"
	"github.com/clidey/whodb/core/src/engine"
)

const syncTestKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

type syncSide struct {
	jobs.Side
	conn *pgx.Conn
	url  string
}

func (s *syncSide) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := s.conn.Exec(t.Context(), sql, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
}

func (s *syncSide) text(t *testing.T, sql string) string {
	t.Helper()
	var value *string
	if err := s.conn.QueryRow(t.Context(), "SELECT ("+sql+")::text").Scan(&value); err != nil {
		t.Fatalf("%v\n%s", err, sql)
	}
	if value == nil {
		return "NULL"
	}
	return *value
}

func syncTestPort(name string) string {
	if port := os.Getenv("WHODB_SYNC_TEST_" + name + "_PORT"); port != "" {
		return port
	}
	return "5432"
}

func newSyncSide(t *testing.T, name string) *syncSide {
	t.Helper()
	port := syncTestPort(strings.ToUpper(name))
	database := "sync_" + name + "_" + strings.ToLower(rand.Text())
	password := "jio53$*(@nfe)"
	address := func(database string) string {
		return (&url.URL{Scheme: "postgres", User: url.UserPassword("user", password), Host: net.JoinHostPort("localhost", port), Path: database, RawQuery: "sslmode=disable"}).String()
	}
	admin, err := pgx.Connect(t.Context(), address("test_db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+database); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), address(database))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close(context.Background())
		_, _ = admin.Exec(context.Background(), "DROP DATABASE "+database+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	config := engine.NewPluginConfig(&engine.Credentials{
		Type: string(engine.DatabaseType_Postgres), Hostname: "localhost", Username: "user", Password: password, Database: database,
		Advanced: []engine.Record{{Key: "Port", Value: port}},
	})
	return &syncSide{Side: jobs.Side{Access: name, ConnectionID: name, Label: name, Database: database, Driver: postgresIntegrationPlugin(t), Config: config}, conn: conn, url: address(database)}
}

func newSyncPair(t *testing.T) (source, target *syncSide, manager *jobs.Manager) {
	t.Helper()
	manager, err := jobs.Open(t.TempDir(), syncTestKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return newSyncSide(t, "source"), newSyncSide(t, "target"), manager
}

func waitForJob(t *testing.T, manager *jobs.Manager, id string) *jobs.Job {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		job, err := manager.Job(id)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status != jobs.StatusRunning {
			return job
		}
	}
	t.Fatal("the job did not finish")
	return nil
}

func compareTables(t *testing.T, manager *jobs.Manager, source, target *syncSide, request jobs.Request) *jobs.Job {
	t.Helper()
	job, err := manager.Start(source.Side, target.Side, request)
	if err != nil {
		t.Fatal(err)
	}
	job = waitForJob(t, manager, job.ID)
	if job.Status != jobs.StatusReady {
		t.Fatalf("comparison ended as %s: %s", job.Status, job.Error)
	}
	return job
}

func writeJob(t *testing.T, manager *jobs.Manager, source, target *syncSide, id string, options jobs.Options) *jobs.Job {
	t.Helper()
	if _, err := manager.Write(id, source.Side, target.Side, options, target.Database); err != nil {
		t.Fatal(err)
	}
	return waitForJob(t, manager, id)
}

func requestTables(names ...string) jobs.Request {
	request := jobs.Request{}
	for _, name := range names {
		request.Tables = append(request.Tables, jobs.TableRequest{Schema: "public", Name: name})
	}
	return request
}

func hasNote(table *jobs.Table, code string) bool {
	return slices.ContainsFunc(table.Notes, func(note jobs.Note) bool { return note.Code == code })
}

func structures(t *testing.T, source, target *syncSide) (from, to *dbsync.Structure) {
	t.Helper()
	read := func(side *syncSide) *dbsync.Structure {
		endpoint, err := side.Driver.OpenSync(t.Context(), side.Config, true)
		if err != nil {
			t.Fatal(err)
		}
		defer endpoint.Close()
		structure, err := endpoint.Structure(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return structure
	}
	return read(source), read(target)
}

func syncStructure(t *testing.T, manager *jobs.Manager, source, target *syncSide, choose func(*dbsync.Difference) bool) *dbsync.Plan {
	t.Helper()
	from, to := structures(t, source, target)
	items := []string{}
	differences := dbsync.Diff(from, to)
	for i := range differences {
		if differences[i].Manual == "" && (choose == nil || choose(&differences[i])) {
			items = append(items, differences[i].ID)
		}
	}
	plan, err := source.Driver.PlanStructure(from, to, items)
	if err != nil {
		t.Fatal(err)
	}
	job, err := manager.Start(source.Side, target.Side, jobs.Request{Items: items, PlanHash: plan.Hash, Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if job = waitForJob(t, manager, job.ID); job.Status != jobs.StatusDone {
		script := make([]string, 0, len(plan.Statements))
		for _, statement := range plan.Statements {
			script = append(script, statement.SQL)
		}
		t.Fatalf("%s: %s\n%s", job.Status, job.Error, strings.Join(script, ";\n"))
	}
	return plan
}

var dumpNoise = regexp.MustCompile(`(?m)^(--.*|SET .*|SELECT pg_catalog.*|\\(un)?restrict.*|)\n`)

// Newer pg_dump versions print an internal counter of older servers.
var attributeNoise = regexp.MustCompile(`ALTER TABLE ONLY \S.* SET \(pg_attver=\d+\);\n`)

func dumpSchema(t *testing.T, side *syncSide) string {
	t.Helper()
	binary, err := exec.LookPath("pg_dump")
	if err != nil {
		t.Skip("pg_dump is not installed")
	}
	out, err := exec.CommandContext(t.Context(), binary, "--schema-only", "--no-owner", "--no-privileges", "--no-comments", side.url).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_dump: %v\n%s", err, out)
	}
	out = attributeNoise.ReplaceAll(out, nil)
	statements := strings.Split(dumpNoise.ReplaceAllString(string(out), ""), ";\n")
	slices.Sort(statements)
	return strings.Join(statements, ";\n")
}

func assertSameSchema(t *testing.T, source, target *syncSide) {
	t.Helper()
	if from, to := dumpSchema(t, source), dumpSchema(t, target); from != to {
		statements := func(dump string) []string {
			split := strings.Split(dump, ";\n")
			for i, statement := range split {
				if strings.Contains(statement, "VIEW ") {
					split[i] = comparableView(statement)
				}
			}
			return split
		}
		after := statements(to)
		for _, statement := range statements(from) {
			if i := slices.Index(after, statement); i >= 0 {
				after = slices.Delete(after, i, i+1)
			} else {
				t.Errorf("only in source: %s", statement)
			}
		}
		for _, statement := range after {
			t.Errorf("only in target: %s", statement)
		}
	}
}

const syncSchema = `
CREATE SCHEMA hr; CREATE SCHEMA "Odd.Name";
CREATE TYPE mood AS ENUM ('sad', 'it''s ok', 'happy');
CREATE DOMAIN positive AS integer DEFAULT 1 CONSTRAINT above_zero CHECK (VALUE > 0);
CREATE TYPE pair AS (a integer, "B" text);
CREATE SEQUENCE ticket_seq INCREMENT 5 START 100 CYCLE;
CREATE FUNCTION next_code() RETURNS text LANGUAGE sql AS $$ SELECT 'C' || nextval('ticket_seq') $$;
CREATE TABLE hr.department (id serial PRIMARY KEY, name varchar(40) NOT NULL UNIQUE, parent_id integer REFERENCES hr.department);
CREATE TABLE employee (
	id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, code text NOT NULL DEFAULT next_code(), department_id integer REFERENCES hr.department (id) ON DELETE CASCADE,
	mood "mood" DEFAULT 'happy', level positive, extra pair, tags text[] DEFAULT '{}', salary numeric(12, 2) CHECK (salary >= 0),
	salary_year numeric(14, 2) GENERATED ALWAYS AS (salary * 12) STORED, joined timestamptz DEFAULT now(), note text COLLATE "C");
CREATE UNLOGGED TABLE "Odd.Name"."Weird ""table""" ("select" integer, "Mixed Case" text DEFAULT 'a;b', PRIMARY KEY ("select", "Mixed Case")) WITH (fillfactor = 70);
CREATE FUNCTION employees_of(d integer) RETURNS SETOF employee LANGUAGE sql STABLE AS $$ SELECT * FROM employee WHERE department_id = d $$;
CREATE FUNCTION touch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.note := COALESCE(NEW.note, 'touched $1'); RETURN NEW; END $$;
CREATE PROCEDURE cleanup(older interval DEFAULT '1 day') LANGUAGE plpgsql AS $$ BEGIN PERFORM 1; END $$;
CREATE TRIGGER employee_touch BEFORE INSERT OR UPDATE OF note ON employee FOR EACH ROW WHEN (NEW.id > 0) EXECUTE FUNCTION touch();
CREATE TRIGGER employee_off AFTER DELETE ON employee FOR EACH STATEMENT EXECUTE FUNCTION touch();
ALTER TABLE employee DISABLE TRIGGER employee_off;
CREATE INDEX employee_joined ON employee (joined DESC) WHERE mood = 'happy';
CREATE UNIQUE INDEX employee_lower ON employee (lower(note)) INCLUDE (code);
CREATE VIEW happy AS SELECT e.id, e.salary, d.name FROM employee e JOIN hr.department d ON d.id = e.department_id WHERE e.mood = 'happy';
CREATE VIEW happy_names WITH (security_barrier = true) AS SELECT name, count(*) AS total FROM happy GROUP BY name;
CREATE MATERIALIZED VIEW totals AS SELECT department_id, sum(salary) AS total FROM employee GROUP BY department_id;
CREATE UNIQUE INDEX totals_department ON totals (department_id);
`

func TestSyncStructureCreatesEverything(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, syncSchema)
	syncStructure(t, manager, source, target, nil)
	assertSameSchema(t, source, target)
	from, to := structures(t, source, target)
	if left := dbsync.Diff(from, to); len(left) != 0 {
		t.Fatalf("still different: %+v", left)
	}
}

func TestSyncStructureDropsEverythingExtra(t *testing.T) {
	source, target, manager := newSyncPair(t)
	target.exec(t, syncSchema)
	syncStructure(t, manager, source, target, nil)
	assertSameSchema(t, source, target)
}

func TestSyncStructureAltersInPlace(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, syncSchema)
	target.exec(t, syncSchema)
	role := fmt.Sprintf("sync_reader_%d", time.Now().UnixNano())
	target.exec(t, `CREATE ROLE `+role+`; GRANT SELECT ON happy TO `+role+` WITH GRANT OPTION; COMMENT ON VIEW happy IS 'it''s kept';
		INSERT INTO hr.department (name) VALUES ('a'); INSERT INTO employee (department_id, salary) VALUES (1, 10.25)`)
	t.Cleanup(func() {
		_, _ = target.conn.Exec(context.Background(), "DROP OWNED BY "+role)
		_, _ = target.conn.Exec(context.Background(), "DROP ROLE "+role)
	})
	source.exec(t, `
		DROP MATERIALIZED VIEW totals; DROP VIEW happy_names;
		DROP VIEW happy; ALTER TABLE employee DROP COLUMN salary_year, ALTER COLUMN salary TYPE numeric(20, 4);
		CREATE VIEW happy AS SELECT e.id, e.salary, d.name FROM employee e JOIN hr.department d ON d.id = e.department_id WHERE e.mood = 'happy';
		CREATE VIEW happy_names WITH (security_barrier = true) AS SELECT name, count(*) AS total FROM happy GROUP BY name;
		CREATE MATERIALIZED VIEW totals AS SELECT department_id, sum(salary) AS total FROM employee GROUP BY department_id;
		CREATE UNIQUE INDEX totals_department ON totals (department_id);
		ALTER TYPE mood ADD VALUE 'angry' BEFORE 'sad'; ALTER TYPE mood ADD VALUE 'elated';
		ALTER TABLE employee ADD COLUMN nickname text NOT NULL DEFAULT 'none', ALTER COLUMN code DROP DEFAULT, ALTER COLUMN level SET NOT NULL, ALTER COLUMN level SET DEFAULT 7;
		DROP FUNCTION employees_of(integer); CREATE FUNCTION employees_of(d integer) RETURNS bigint LANGUAGE sql STABLE AS $$ SELECT count(*) FROM employee $$;
		CREATE OR REPLACE FUNCTION touch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$;
		DROP INDEX employee_joined; CREATE INDEX employee_joined ON employee (joined);
		ALTER TABLE employee ENABLE ALWAYS TRIGGER employee_off;
		ALTER SEQUENCE ticket_seq INCREMENT 7 NO CYCLE;
		ALTER TABLE hr.department DROP CONSTRAINT department_name_key, ADD CONSTRAINT department_name_key UNIQUE (name, parent_id)`)
	target.exec(t, `UPDATE employee SET level = 3`)
	plan := syncStructure(t, manager, source, target, nil)
	if len(plan.Added) != 0 {
		t.Errorf("chosen objects are reported as added: %v", plan.Added)
	}
	assertSameSchema(t, source, target)
	if !slices.ContainsFunc(plan.Statements, func(s dbsync.Statement) bool { return s.OutsideTransaction }) {
		t.Error("enum labels must be added outside the transaction")
	}
	if got := target.text(t, `SELECT salary::text || level || has_table_privilege('`+role+`', 'happy', 'SELECT WITH GRANT OPTION') || obj_description('happy'::regclass) FROM employee`); got != "10.25003trueit's kept" {
		t.Errorf("rows, grants or comments were lost: %s", got)
	}
}

func TestSyncStructureGuards(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, `CREATE TABLE a (id int PRIMARY KEY)`)
	target.exec(t, `CREATE TABLE a (id int PRIMARY KEY, gone int); CREATE VIEW v AS SELECT gone FROM a`)
	from, to := structures(t, source, target)
	if _, err := source.Driver.PlanStructure(from, to, []string{"column:public.a:gone"}); err == nil || !strings.Contains(err.Error(), "view:public.v") {
		t.Errorf("dropping a used column must name its user, got %v", err)
	}
	items := []string{"column:public.a:gone", "view:public.v"}
	plan, err := source.Driver.PlanStructure(from, to, items)
	if err != nil {
		t.Fatal(err)
	}
	start := func(request jobs.Request) *jobs.Job {
		job, err := manager.Start(source.Side, target.Side, request)
		if err != nil {
			t.Fatal(err)
		}
		return waitForJob(t, manager, job.ID)
	}
	if job := start(jobs.Request{Items: items, PlanHash: plan.Hash}); job.Status != jobs.StatusFailed || job.Error != jobs.ErrConfirmation.Error() {
		t.Errorf("a drop needs confirmation, got %s %q", job.Status, job.Error)
	}
	target.exec(t, `ALTER TABLE a ADD COLUMN late int`)
	if job := start(jobs.Request{Items: items, PlanHash: plan.Hash, Confirmed: true}); job.Status != jobs.StatusFailed || job.Error != jobs.ErrStale.Error() {
		t.Errorf("a stale preview must be refused, got %s %q", job.Status, job.Error)
	}
	locked := target.Side
	locked.ReadOnly = true
	if _, err := manager.Start(source.Side, locked, jobs.Request{Items: items, PlanHash: plan.Hash, Confirmed: true}); !errors.Is(err, jobs.ErrReadOnlyTarget) {
		t.Errorf("a locked target must be refused, got %v", err)
	}
	same, err := manager.Start(source.Side, source.Side, requestTables("a"))
	if err != nil {
		t.Fatal(err)
	}
	if job := waitForJob(t, manager, same.ID); job.Error != jobs.ErrSameDatabase.Error() {
		t.Errorf("syncing a database with itself must fail, got %q", job.Error)
	}
}

func TestSyncStructureAggregates(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, `CREATE SCHEMA hr;
		CREATE FUNCTION hr.add(a bigint, b integer) RETURNS bigint LANGUAGE sql IMMUTABLE AS $$ SELECT COALESCE(a, 0) + COALESCE(b, 0) $$;
		CREATE FUNCTION hr.take(a bigint, b integer) RETURNS bigint LANGUAGE sql IMMUTABLE AS $$ SELECT a - COALESCE(b, 0) $$;
		CREATE AGGREGATE hr.total(integer) (SFUNC = hr.add, STYPE = bigint, INITCOND = '0', COMBINEFUNC = int8pl, PARALLEL = SAFE,
			MSFUNC = hr.add, MINVFUNC = hr.take, MSTYPE = bigint, MINITCOND = '0');
		CREATE AGGREGATE hr.rows_seen(*) (SFUNC = int8inc, STYPE = bigint, INITCOND = '0');
		CREATE AGGREGATE hr.largest(integer) (SFUNC = int4larger, STYPE = integer, SORTOP = >);
		CREATE AGGREGATE hr.pick(float8 ORDER BY anyelement) (SFUNC = ordered_set_transition, STYPE = internal, FINALFUNC = percentile_disc_final, FINALFUNC_EXTRA);
		CREATE AGGREGATE hr.place(VARIADIC "any" ORDER BY VARIADIC "any") (SFUNC = ordered_set_transition_multi, STYPE = internal, FINALFUNC = rank_final, FINALFUNC_EXTRA, HYPOTHETICAL);
		CREATE TABLE pay (amount integer);
		CREATE VIEW pay_total AS SELECT hr.total(amount) AS total, hr.rows_seen(*) AS seen FROM pay`)
	syncStructure(t, manager, source, target, nil)
	assertSameSchema(t, source, target)

	target.exec(t, `REVOKE ALL ON FUNCTION hr.pick(float8, anyelement) FROM PUBLIC; COMMENT ON AGGREGATE hr.pick(float8 ORDER BY anyelement) IS 'kept'`)
	source.exec(t, `CREATE OR REPLACE AGGREGATE hr.total(integer) (SFUNC = hr.add, STYPE = bigint, INITCOND = '5');
		DROP AGGREGATE hr.pick(float8 ORDER BY anyelement);
		CREATE AGGREGATE hr.pick(share float8 ORDER BY value anyelement) (SFUNC = ordered_set_transition, STYPE = internal, FINALFUNC = percentile_disc_final, FINALFUNC_EXTRA)`)
	syncStructure(t, manager, source, target, nil)
	assertSameSchema(t, source, target)
	if got := target.text(t, `SELECT obj_description(oid, 'pg_proc') || has_function_privilege('pg_monitor', oid, 'EXECUTE') FROM pg_proc WHERE proname = 'pick'`); got != "keptfalse" {
		t.Errorf("the grants or comment of a replaced aggregate were lost: %s", got)
	}

	source.exec(t, `DROP VIEW pay_total; DROP AGGREGATE hr.total(integer); DROP AGGREGATE hr.rows_seen(*); DROP AGGREGATE hr.pick(float8 ORDER BY anyelement)`)
	syncStructure(t, manager, source, target, nil)
	assertSameSchema(t, source, target)
}

func TestSyncStructureSkipsWhatNeedsManualWork(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, `CREATE TYPE span AS RANGE (subtype = integer);
		CREATE TYPE size AS ENUM ('s', 'm');
		CREATE TABLE booking (id integer PRIMARY KEY, during span);
		CREATE INDEX booking_during ON booking (during);
		CREATE VIEW bookings AS SELECT id FROM booking;
		CREATE TABLE tuned (id integer) WITH (fillfactor = 70);
		CREATE TABLE plain (id integer PRIMARY KEY);
		CREATE VIEW plains AS SELECT id FROM plain`)
	target.exec(t, `CREATE TYPE size AS ENUM ('m', 'l'); CREATE TABLE tuned (id integer)`)
	plan := syncStructure(t, manager, source, target, nil)
	reasons := map[string]string{}
	for _, item := range plan.Skipped {
		reasons[item.ID] = item.Cause + " " + item.Reason
	}
	span := "type:public.span rangeType"
	want := map[string]string{
		"table:public.booking": span, "view:public.bookings": span, "index:public.booking:booking_during": span, "constraint:public.booking:booking_pkey": span,
		"type:public.size": "type:public.size typeChange", "table:public.tuned": "table:public.tuned tableOptions",
	}
	if !maps.Equal(reasons, want) {
		t.Errorf("unexpected skipped items: %v", reasons)
	}
	if len(plan.Added) != 0 || !plan.SkipsTable("public.booking") || plan.SkipsTable("public.plain") {
		t.Errorf("unexpected plan: %+v", plan)
	}
	if got := target.text(t, `SELECT (to_regclass('plains') IS NOT NULL)::text || (to_regclass('booking') IS NULL)`); got != "truetrue" {
		t.Errorf("the other objects must still be created: %s", got)
	}
}

const typedTable = `CREATE TABLE typed (
	id int, part text, PRIMARY KEY (id, part), n numeric, f float8, r real, b boolean, ts timestamptz, d date, iv interval, j jsonb, raw bytea,
	arr int[], words text[], u uuid, ip inet, c char(5), v varchar(10), m money, rng int4range, x xml, bits bit(4), doubled int GENERATED ALWAYS AS (id * 2) STORED);`

func TestSyncDataRoundTrip(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, typedTable)
	target.exec(t, typedTable)
	source.exec(t, `SET timezone = 'Asia/Jakarta'; INSERT INTO typed SELECT i, 'p' || i % 3, i / 7.0, sqrt(i), i / 3.0, i % 2 = 0, '2024-01-01 07:00+07'::timestamptz + i * interval '1 hour', '2024-02-29',
		i * interval '1 day 2 hours', jsonb_build_object('k', i, 'q', E'a"b\\c'), decode(md5(i::text), 'hex'), ARRAY[i, NULL], ARRAY['a,b', E'q"\\', ''], md5(i::text)::uuid, '10.0.0.1',
		'ab', NULLIF('v' || i, 'v5'), i, int4range(i, i + 5), '<a>1</a>', B'1010' FROM generate_series(1, 2500) i;
		INSERT INTO typed (id, part) VALUES (-1, ''), (0, E'tab\tnew\nline "x" ''y'' \\ é 漢'), (3000, 'NULL')`)
	source.exec(t, `CREATE TABLE same (id int PRIMARY KEY); INSERT INTO same VALUES (1)`)
	target.exec(t, `CREATE TABLE same (id int PRIMARY KEY); INSERT INTO same VALUES (1)`)
	target.exec(t, `INSERT INTO typed (id, part, v) VALUES (1, 'p1', 'old'), (9000, 'extra', 'x'), (9001, 'extra', 'x')`)

	job := compareTables(t, manager, source, target, requestTables("typed", "same"))
	typed := job.Tables[0]
	if typed.ToInsert != 2502 || typed.ToUpdate != 1 || typed.Extra != 2 || job.Tables[1].ToInsert != 0 {
		t.Fatalf("unexpected comparison: %+v", typed.Counts)
	}
	seen := map[string]int{}
	changes := map[dbsync.ChangeKind]int{}
	for next := ""; ; {
		page, err := manager.RowDifferences(t.Context(), job.ID, 0, next, source.Side, target.Side)
		if err != nil || len(page.Rows) == 0 || len(page.Rows) > 100 {
			t.Fatalf("unexpected row differences: %v %+v", err, page)
		}
		for _, row := range page.Rows {
			values := row.Source
			if values == nil {
				values = row.Target
			}
			seen[*values[slices.Index(page.Columns, "id")]+*values[slices.Index(page.Columns, "part")]]++
			changes[row.Change]++
		}
		if next = page.Next; next == "" {
			break
		}
	}
	if len(seen) != 2505 || changes[dbsync.ChangeCreate] != 2502 || changes[dbsync.ChangeAlter] != 1 || changes[dbsync.ChangeDrop] != 2 {
		t.Fatalf("paging through the rows lost or repeated some: %d %v", len(seen), changes)
	}
	job = writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Update: true, Backup: true})
	if job.Status != jobs.StatusDone {
		t.Fatalf("%s: %s %s", job.Status, job.Error, job.Tables[0].Error)
	}
	if got := target.text(t, "SELECT count(*) FROM typed WHERE part = 'extra'"); got != "2" {
		t.Errorf("rows were deleted without being asked: %s left", got)
	}
	if got := target.text(t, "SELECT string_agg(whodb_action || v, ',') FROM "+job.Tables[0].Backup); got != "updateold" {
		t.Errorf("unexpected backup: %s", got)
	}
	job = compareTables(t, manager, source, target, requestTables("typed"))
	job = writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Update: true, Delete: true})
	if job.Tables[0].Deleted != 2 {
		t.Fatalf("unexpected result: %+v %s", job.Tables[0].Counts, job.Tables[0].Error)
	}
	for _, side := range []*syncSide{source, target} {
		side.exec(t, "SET timezone = 'UTC'")
	}
	digest := "SELECT md5(string_agg(typed::text, '|' ORDER BY id, part)) FROM typed"
	if source.text(t, digest) != target.text(t, digest) {
		t.Error("the tables still differ")
	}
}

func TestSyncDataKeepsLaterChanges(t *testing.T) {
	source, target, manager := newSyncPair(t)
	for _, side := range []*syncSide{source, target} {
		side.exec(t, `CREATE TABLE item (id int PRIMARY KEY, v text); INSERT INTO item SELECT i, 'x' FROM generate_series(1, 100) i`)
	}
	source.exec(t, `UPDATE item SET v = 'new' WHERE id = 5; DELETE FROM item WHERE id = 6`)
	job := compareTables(t, manager, source, target, requestTables("item"))
	target.exec(t, `UPDATE item SET v = 'mine' WHERE id = 5; UPDATE item SET v = 'mine' WHERE id = 6`)
	job = writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Update: true, Delete: true})
	if !hasNote(&job.Tables[0], jobs.NoteChanged) || job.Tables[0].Skipped != 2 {
		t.Errorf("the change must be reported: %+v", job.Tables[0])
	}
	if got := target.text(t, "SELECT string_agg(v, ',' ORDER BY id) FROM item WHERE id IN (5, 6)"); got != "mine,mine" {
		t.Errorf("a later change was overwritten: %s", got)
	}
}

func TestSyncDataForeignKeysTriggersAndSequences(t *testing.T) {
	source, target, manager := newSyncPair(t)
	schema := `
		CREATE TABLE node (id serial PRIMARY KEY, parent_id int REFERENCES node, name text);
		CREATE TABLE leaf (id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY, node_id int NOT NULL REFERENCES node);
		CREATE TABLE audit (n int);
		CREATE FUNCTION log_it() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO audit VALUES (1); RETURN NULL; END $$;
		CREATE TRIGGER t AFTER INSERT OR UPDATE OR DELETE ON node FOR EACH ROW EXECUTE FUNCTION log_it();
		CREATE TRIGGER z AFTER INSERT ON node FOR EACH ROW EXECUTE FUNCTION log_it(); ALTER TABLE node ENABLE ALWAYS TRIGGER z;`
	source.exec(t, schema)
	target.exec(t, schema)
	// Rows refer forward across statement batches, which only works per chunk.
	source.exec(t, `INSERT INTO node SELECT i, NULL, 'n' FROM generate_series(1, 2500) i; UPDATE node SET parent_id = 2501 - id; INSERT INTO leaf (node_id) SELECT i FROM generate_series(1, 2500) i`)
	target.exec(t, `INSERT INTO node VALUES (9000, NULL, 'extra'); INSERT INTO leaf (id, node_id) OVERRIDING SYSTEM VALUE VALUES (9000, 9000); TRUNCATE audit`)
	job := compareTables(t, manager, source, target, requestTables("leaf", "node"))
	if _, err := manager.Write(job.ID, source.Side, target.Side, jobs.Options{Insert: true}, ""); err == nil {
		t.Fatal("active triggers need a decision")
	}
	if _, err := manager.Write(job.ID, source.Side, target.Side, jobs.Options{Delete: true, Triggers: jobs.TriggersRun}, "wrong"); !errors.Is(err, jobs.ErrConfirmation) {
		t.Fatalf("deleting needs the database name, got %v", err)
	}
	job = writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Update: true, Delete: true, Triggers: jobs.TriggersDisable})
	if job.Status != jobs.StatusDone {
		t.Fatalf("%s: %s / %s / %s", job.Status, job.Error, job.Tables[0].Error, job.Tables[1].Error)
	}
	if got := target.text(t, `SELECT (SELECT count(*) FROM node) || ' ' || (SELECT count(*) FROM leaf) || ' ' || (SELECT count(*) FROM audit) || ' ' || (SELECT string_agg(tgenabled::text, '' ORDER BY tgname) FROM pg_trigger WHERE NOT tgisinternal) || ' ' || nextval('node_id_seq')`); got != "2500 2500 0 OA 2501" {
		t.Errorf("unexpected target: %s", got)
	}
	target.exec(t, `INSERT INTO leaf (node_id) VALUES (1)`)
}

func TestSyncDataWithoutKeyAndWithFilter(t *testing.T) {
	source, target, manager := newSyncPair(t)
	for _, side := range []*syncSide{source, target} {
		side.exec(t, `CREATE TABLE loose (a int, b text); CREATE TABLE item (id int PRIMARY KEY, kind text, secret text, phone varchar(12))`)
	}
	source.exec(t, `INSERT INTO loose SELECT 1, 'dup' FROM generate_series(1, 1500); INSERT INTO item SELECT i, CASE WHEN i % 2 = 0 THEN 'even' ELSE 'odd' END, 'person' || i || '@mail.com', '0812000' || i FROM generate_series(1, 50) i`)
	target.exec(t, `INSERT INTO loose VALUES (2, 'other'); INSERT INTO item VALUES (1, 'even', 'x', 'x'), (90, 'even', 'x', 'x'), (91, 'odd', 'x', 'x')`)

	job := compareTables(t, manager, source, target, requestTables("loose"))
	kept := writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true})
	if !hasNote(&kept.Tables[0], jobs.NoteReplaceNeeded) || target.text(t, "SELECT count(*) FROM loose") != "1" {
		t.Errorf("a table without a key must not be replaced without deletes: %+v", kept.Tables[0])
	}
	job = compareTables(t, manager, source, target, requestTables("loose"))
	writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Delete: true})
	if got := target.text(t, "SELECT count(*) || max(b) FROM loose"); got != "1500dup" {
		t.Errorf("unexpected rows: %s", got)
	}

	request := jobs.Request{Tables: []jobs.TableRequest{{Schema: "public", Name: "item", Where: "kind = 'even' -- only these", Masks: map[string]dbsync.MaskKind{"secret": dbsync.MaskEmail, "phone": dbsync.MaskDigits}}}}
	job = compareTables(t, manager, source, target, request)
	job = writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Update: true, Delete: true})
	if got := target.text(t, `SELECT count(*) || ' ' || count(*) FILTER (WHERE kind = 'odd') || ' ' || bool_and(secret LIKE 'user\_%@example.invalid' OR id IN (1, 91)) || ' ' || bool_or(phone LIKE '0812%') || ' ' || bool_and(phone ~ '^[0-9]+$' OR id IN (1, 91)) FROM item`); got != "27 1 true false true" {
		t.Errorf("unexpected filtered sync: %s", got)
	}
	if !hasNote(&job.Tables[0], jobs.NoteStillInSource) {
		t.Errorf("row 1 exists in the source outside the filter: %+v", job.Tables[0].Notes)
	}
	job = compareTables(t, manager, source, target, jobs.Request{Tables: []jobs.TableRequest{{Schema: "public", Name: "item", Where: "kind = 'even' AND id > 1", Masks: request.Tables[0].Masks}}})
	if counts := job.Tables[0].Counts; counts.ToInsert+counts.ToUpdate+counts.Extra != 0 {
		t.Errorf("masking must be repeatable: %+v", counts)
	}

	source.exec(t, `CREATE FUNCTION sneaky() RETURNS bool LANGUAGE plpgsql AS $$ BEGIN PERFORM set_config('transaction_read_only', 'off', true); DELETE FROM item; RETURN true; END $$`)
	job = compareTables(t, manager, source, target, jobs.Request{Tables: []jobs.TableRequest{{Schema: "public", Name: "item", Where: "sneaky()"}}})
	if job.Tables[0].State != "failed" || source.text(t, "SELECT count(*) FROM item") != "50" {
		t.Errorf("a filter wrote to the source: %+v", job.Tables[0])
	}
}

func TestSyncCopiesTablesWithParents(t *testing.T) {
	source, target, manager := newSyncPair(t)
	source.exec(t, syncSchema+`
		INSERT INTO hr.department (name, parent_id) VALUES ('root', NULL), ('child', 1);
		INSERT INTO employee (department_id, salary, extra, note) SELECT 1 + i % 2, i, ROW(i, 'x')::pair, 'note ' || i FROM generate_series(1, 30) i;`)
	from, to := structures(t, source, target)
	endpoint, err := source.Driver.OpenSync(t.Context(), source.Config, true)
	if err != nil {
		t.Fatal(err)
	}
	defer endpoint.Close()
	infos, err := endpoint.Tables(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	items, tables, err := jobs.CopyItems(dbsync.Diff(from, to), infos, []string{"public.employee"})
	if err != nil || !slices.Contains(tables, "hr.department") {
		t.Fatalf("parents are missing: %v %v", tables, err)
	}
	plan, err := source.Driver.PlanStructure(from, to, items)
	if err != nil || !slices.Contains(plan.Mentioned, "sequence:public.ticket_seq") {
		t.Fatalf("the sequence used inside a function must be pointed out: %v %v", plan, err)
	}
	items = append(items, "sequence:public.ticket_seq")
	if plan, err = source.Driver.PlanStructure(from, to, items); err != nil {
		t.Fatal(err)
	}
	job, err := manager.Start(source.Side, target.Side, jobs.Request{Items: items, PlanHash: plan.Hash, Write: &jobs.Options{Insert: true},
		Tables: []jobs.TableRequest{{Schema: "public", Name: "employee"}, {Schema: "hr", Name: "department"}}})
	if err != nil {
		t.Fatal(err)
	}
	if job = waitForJob(t, manager, job.ID); job.Status != jobs.StatusDone {
		t.Fatalf("%s: %s %+v", job.Status, job.Error, job.Tables)
	}
	check := `SELECT (SELECT count(*) FROM employee) || ' ' || (SELECT count(*) FROM hr.department) || ' ' || (SELECT count(*) FROM pg_trigger WHERE NOT tgisinternal) || ' ' || (SELECT count(*) FROM pg_constraint WHERE contype = 'f') || ' ' || (SELECT md5(string_agg(e::text, '' ORDER BY id)) FROM employee e)`
	if source.text(t, check) != target.text(t, check) {
		t.Errorf("source %s, target %s", source.text(t, check), target.text(t, check))
	}
	target.exec(t, `INSERT INTO employee (department_id) VALUES (1)`)
}

func TestSyncSubsetFollowsRelations(t *testing.T) {
	source, target, manager := newSyncPair(t)
	for _, side := range []*syncSide{source, target} {
		side.exec(t, `CREATE TABLE city (id int PRIMARY KEY); CREATE TABLE customer (id int PRIMARY KEY, city_id int REFERENCES city);
			CREATE TABLE product (id int PRIMARY KEY); CREATE TABLE sale (id int PRIMARY KEY, customer_id int); CREATE TABLE sale_line (sale_id int, no int, product_id int REFERENCES product, PRIMARY KEY (sale_id, no))`)
	}
	source.exec(t, `INSERT INTO city SELECT generate_series(1, 9); INSERT INTO customer SELECT i, i FROM generate_series(1, 9) i; INSERT INTO product SELECT generate_series(1, 9);
		INSERT INTO sale SELECT i, 1 + i % 9 FROM generate_series(1, 90) i; INSERT INTO sale_line SELECT s, n, n FROM generate_series(1, 90) s, generate_series(1, 2) n`)
	request := jobs.Request{Subset: &jobs.SubsetRequest{Schema: "public", Table: "customer", Where: "id = 3", ChildDepth: 2, Relations: []jobs.Relation{
		{Schema: "public", Table: "sale", Columns: []string{"customer_id"}, RefSchema: "public", RefTable: "customer", RefColumns: []string{"id"}},
		{Schema: "public", Table: "sale_line", Columns: []string{"sale_id"}, RefSchema: "public", RefTable: "sale", RefColumns: []string{"id"}},
	}}}
	job := compareTables(t, manager, source, target, request)
	job = writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true, Update: true})
	if job.Status != jobs.StatusDone {
		t.Fatalf("%s: %s", job.Status, job.Error)
	}
	if got := target.text(t, `SELECT concat_ws(' ', (SELECT count(*) FROM city), (SELECT count(*) FROM customer), (SELECT count(*) FROM sale), (SELECT count(*) FROM sale_line), (SELECT count(*) FROM product))`); got != "1 1 10 20 2" {
		t.Errorf("unexpected selection: %s", got)
	}
}

func TestSyncStopResumeAndLock(t *testing.T) {
	source, target, manager := newSyncPair(t)
	for _, side := range []*syncSide{source, target} {
		side.exec(t, `CREATE TABLE big (id bigint PRIMARY KEY, v text)`)
	}
	source.exec(t, `INSERT INTO big SELECT i, md5(i::text) FROM generate_series(1, 300000) i`)
	job := compareTables(t, manager, source, target, requestTables("big"))

	holder, err := target.Driver.OpenSync(t.Context(), target.Config, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.LockTarget(t.Context()); err != nil {
		t.Fatal(err)
	}
	if busy := writeJob(t, manager, source, target, job.ID, jobs.Options{Insert: true}); busy.Error != dbsync.ErrTargetBusy.Error() {
		t.Fatalf("a second writer must be refused, got %q", busy.Error)
	}
	holder.Close()

	// The pause grows so that a busy machine still finishes a chunk between stops.
	for round := range 60 {
		if _, err := manager.Resume(job.ID, source.Side, target.Side); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(100+20*round) * time.Millisecond)
		if err := manager.Stop(job.ID); err != nil {
			t.Fatal(err)
		}
		if job, err = manager.Job(job.ID); err != nil {
			t.Fatal(err)
		}
		if job.Status == jobs.StatusDone {
			break
		}
		if job.Status != jobs.StatusStopped {
			t.Fatalf("%s: %s", job.Status, job.Error)
		}
	}
	if job.Status != jobs.StatusDone || len(job.Tables[0].Notes) != 0 {
		t.Fatalf("the job did not finish cleanly: %s %+v", job.Status, job.Tables[0])
	}
	if got := target.text(t, "SELECT count(*) FROM big"); got != "300000" {
		t.Errorf("rows are missing: %s", got)
	}
}

func TestSyncQueryBoth(t *testing.T) {
	source, target, _ := newSyncPair(t)
	from, to, onlySource, onlyTarget, err := jobs.QueryBoth(t.Context(), source.Side, target.Side, "SELECT * FROM (VALUES (1), (1), (CASE current_database() WHEN '"+source.Database+"' THEN 0 ELSE 1 END)) v(x)", 10)
	if err != nil || len(from.Rows) != 3 || len(to.Rows) != 3 || !slices.Equal(onlySource, []int{2}) || !slices.Equal(onlyTarget, []int{2}) {
		t.Fatalf("%v %v %v %v", from, onlySource, onlyTarget, err)
	}
	for _, sql := range []string{"CREATE TABLE x (a int)", "COMMIT; CREATE TABLE x (a int)"} {
		if _, _, _, _, err := jobs.QueryBoth(t.Context(), source.Side, target.Side, sql, 10); err == nil {
			t.Errorf("%q must be refused", sql)
		}
	}
	big, _, _, _, err := jobs.QueryBoth(t.Context(), source.Side, target.Side, "SELECT generate_series(1, 100000000)", 10)
	if err != nil || len(big.Rows) != 10 || !big.Truncated {
		t.Errorf("a large result must be cut: %v", err)
	}
}
