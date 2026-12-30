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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/engine"
)

const (
	syncBatchRows  = 1000
	syncBatchBytes = 8 << 20
)

var (
	_ dbsync.Driver   = (*PostgresPlugin)(nil)
	_ dbsync.Endpoint = (*syncEndpoint)(nil)
	_ dbsync.WriteTx  = (*syncWrite)(nil)
)

type syncEndpoint struct{ conn *pgx.Conn }

// OpenSync opens a dedicated connection whose text output does not depend on
// server or role settings, so equal rows render equally on both sides.
func (p *PostgresPlugin) OpenSync(ctx context.Context, config *engine.PluginConfig, readOnly bool) (dbsync.Endpoint, error) {
	connConfig, _, err := p.connectionConfig(config)
	if err != nil {
		return nil, err
	}
	conn, err := pgx.ConnectConfig(ctx, connConfig)
	if err != nil {
		return nil, err
	}
	readOnlySetting := "off"
	if readOnly {
		readOnlySetting = "on"
	}
	// row_security = off makes a filtered read fail. Silently hidden source rows
	// would otherwise look like rows to delete from the target.
	_, err = conn.Exec(ctx, `SELECT set_config('TimeZone', 'UTC', false), set_config('DateStyle', 'ISO, YMD', false),
		set_config('IntervalStyle', 'postgres', false), set_config('extra_float_digits', '3', false), set_config('bytea_output', 'hex', false),
		set_config('row_security', 'off', false), set_config('plan_cache_mode', 'force_custom_plan', false), set_config('lock_timeout', '15s', false),
		set_config('statement_timeout', '0', false), set_config('default_transaction_read_only', $1, false)`, readOnlySetting)
	if err != nil {
		closeSyncConn(conn)
		return nil, err
	}
	return &syncEndpoint{conn: conn}, nil
}

func closeSyncConn(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

func (e *syncEndpoint) Close() { closeSyncConn(e.conn) }

func syncError(err error) error {
	var failure *pgconn.PgError
	if !errors.As(err, &failure) {
		return err
	}
	switch failure.Code {
	case "23503":
		return fmt.Errorf("%w: %w", dbsync.ErrForeignKey, err)
	case "40001", "40P01", "55P03":
		return fmt.Errorf("%w: %w", dbsync.ErrTransient, err)
	}
	return err
}

// read runs fn in a transaction that is explicitly read-only, so not even a
// function called from a user's filter can write through it.
func (e *syncEndpoint) read(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, e.conn, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

func useCatalogNames(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SET LOCAL search_path = pg_catalog")
	return err
}

// Identity combines the start time of the server with the database, because
// servers cloned from one base backup share their system identifier.
func (e *syncEndpoint) Identity(ctx context.Context) (string, error) {
	var identity string
	err := e.read(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT extract(epoch FROM pg_postmaster_start_time())::text || '/' || oid::text || '/' || datname FROM pg_database WHERE datname = current_database()`).Scan(&identity)
	})
	return identity, err
}

func (e *syncEndpoint) Ordering(ctx context.Context) (string, error) {
	var ordering string
	err := e.read(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT version() || '/' || datcollate || '/' || datctype || '/' || COALESCE((SELECT pg_collation_actual_version(c.oid) FROM pg_collation c
			WHERE c.collcollate = d.datcollate AND c.collprovider = 'c' ORDER BY c.oid LIMIT 1), '') FROM pg_database d WHERE datname = current_database()`).Scan(&ordering)
	})
	return ordering, err
}

func (e *syncEndpoint) Structure(ctx context.Context) (*dbsync.Structure, error) {
	var structure *dbsync.Structure
	err := pgx.BeginTxFunc(ctx, e.conn, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if err := useCatalogNames(ctx, tx); err != nil {
			return err
		}
		var err error
		structure, err = readStructure(ctx, tx)
		return err
	})
	return structure, err
}

func (e *syncEndpoint) Tables(ctx context.Context) ([]dbsync.TableInfo, error) {
	tables := []dbsync.TableInfo{}
	err := e.read(ctx, func(tx pgx.Tx) error {
		if err := useCatalogNames(ctx, tx); err != nil {
			return err
		}
		var err error
		tables, err = readTables(ctx, tx)
		return err
	})
	return tables, err
}

func readTables(ctx context.Context, tx pgx.Tx) ([]dbsync.TableInfo, error) {
	type tableRow struct {
		OID                                      uint32
		Schema, Name                             string
		Rows, Bytes                              int64
		Select, Insert, Update, Delete, IsMember bool
		Triggers                                 []string
	}
	tables := []dbsync.TableInfo{}
	index := map[uint32]int{}
	// A plain table with inheritance children is left out: reading it returns
	// the children's rows as well.
	err := collect(ctx, tx, `
		SELECT c.oid, n.nspname, c.relname, GREATEST(c.reltuples, 0)::bigint, pg_total_relation_size(c.oid),
			has_table_privilege(c.oid, 'SELECT'), has_table_privilege(c.oid, 'INSERT'), has_table_privilege(c.oid, 'UPDATE'), has_table_privilege(c.oid, 'DELETE'),
			pg_has_role(c.relowner, 'USAGE'),
			COALESCE((SELECT array_agg(t.tgname ORDER BY t.tgname) FROM pg_trigger t WHERE t.tgrelid = c.oid AND NOT t.tgisinternal AND t.tgenabled IN ('O', 'A') AND t.tgtype & 28 <> 0), '{}')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p') AND NOT c.relispartition AND (c.relkind = 'p' OR NOT EXISTS (SELECT 1 FROM pg_inherits i WHERE i.inhparent = c.oid))
			AND `+userSchemas+` AND `+notFromExtension("pg_class", "c.oid")+` ORDER BY n.nspname, c.relname`, func(t *tableRow) {
		index[t.OID] = len(tables)
		tables = append(tables, dbsync.TableInfo{
			Schema: t.Schema, Name: t.Name, EstimatedRows: t.Rows, Bytes: t.Bytes, ActiveTriggers: t.Triggers,
			CanSelect: t.Select, CanInsert: t.Insert, CanUpdate: t.Update, CanDelete: t.Delete, IsOwner: t.IsMember,
		})
	})
	if err != nil {
		return nil, err
	}

	type columnRow struct {
		Table                                 uint32
		Name, Type                            string
		NotNull, Computed, Identity, Defaults bool
		Text                                  bool
		MaxLength                             int32
		Collation                             string
	}
	// A type modifier of -1 names the type without its length, so an oversized
	// value is rejected on assignment where a cast would silently cut it.
	err = collect(ctx, tx, `
		SELECT a.attrelid, a.attname, format_type(a.atttypid, -1), a.attnotnull, a.attgenerated <> '', a.attidentity = 'a', a.atthasdef OR a.attidentity <> '',
			t.typcategory = 'S', CASE WHEN a.atttypid IN ('varchar'::regtype, 'bpchar'::regtype) AND a.atttypmod > 4 THEN a.atttypmod - 4 ELSE 0 END,
			COALESCE((SELECT k.collname || '/' || k.collcollate FROM pg_collation k WHERE k.oid = a.attcollation), '')
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_type t ON t.oid = a.atttypid
		WHERE c.relkind IN ('r', 'p') AND c.oid >= 16384 AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attrelid, a.attnum`, func(c *columnRow) {
		if i, ok := index[c.Table]; ok {
			tables[i].Columns = append(tables[i].Columns, dbsync.Column{
				Name: c.Name, Type: c.Type, NotNull: c.NotNull, Computed: c.Computed, Identity: c.Identity, HasDefault: c.Defaults,
				Text: c.Text, MaxLength: int(c.MaxLength), Collation: c.Collation,
			})
		}
	})
	if err != nil {
		return nil, err
	}

	type keyRow struct {
		Table   uint32
		Columns []string
	}
	err = collect(ctx, tx, `
		SELECT i.indrelid, array_agg(a.attname::text ORDER BY k.ord)
		FROM pg_index i CROSS JOIN LATERAL unnest(i.indkey::int2[]) WITH ORDINALITY k(attnum, ord) JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		WHERE i.indrelid >= 16384 AND i.indisunique AND i.indisvalid AND i.indimmediate AND i.indpred IS NULL AND i.indexprs IS NULL AND k.ord <= i.indnkeyatts
		GROUP BY i.indexrelid, i.indrelid, i.indisprimary HAVING bool_and(a.attnotnull) ORDER BY i.indrelid, i.indisprimary DESC, count(*), i.indexrelid`, func(k *keyRow) {
		if i, ok := index[k.Table]; ok {
			tables[i].Keys = append(tables[i].Keys, k.Columns)
		}
	})
	if err != nil {
		return nil, err
	}

	type foreignKeyRow struct {
		Table               uint32
		Columns             []string
		RefSchema, RefTable string
		RefColumns          []string
	}
	err = collect(ctx, tx, `
		SELECT k.conrelid, (SELECT array_agg(a.attname::text ORDER BY c.ord) FROM unnest(k.conkey) WITH ORDINALITY c(attnum, ord) JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = c.attnum),
			n.nspname, r.relname, (SELECT array_agg(a.attname::text ORDER BY c.ord) FROM unnest(k.confkey) WITH ORDINALITY c(attnum, ord) JOIN pg_attribute a ON a.attrelid = k.confrelid AND a.attnum = c.attnum)
		FROM pg_constraint k JOIN pg_class r ON r.oid = k.confrelid JOIN pg_namespace n ON n.oid = r.relnamespace
		WHERE k.contype = 'f' ORDER BY k.conrelid, k.conname`, func(f *foreignKeyRow) {
		if i, ok := index[f.Table]; ok {
			tables[i].ForeignKeys = append(tables[i].ForeignKeys, dbsync.ForeignKey{Columns: f.Columns, RefSchema: f.RefSchema, RefTable: f.RefTable, RefColumns: f.RefColumns})
		}
	})
	return tables, err
}

// syncQuery collects the parameters of one statement.
type syncQuery struct {
	table *dbsync.TableData
	args  []any
}

func (q *syncQuery) arg(value any) string {
	q.args = append(q.args, value)
	return "$" + strconv.Itoa(len(q.args))
}

func (q *syncQuery) name() string { return quoteName(q.table.Schema, q.table.Name) }

func tableColumn(table *dbsync.TableData, name string) *dbsync.Column {
	for i := range table.Columns {
		if table.Columns[i].Name == name {
			return &table.Columns[i]
		}
	}
	return &dbsync.Column{Name: name, Type: "text"}
}

func columnList(columns []string, suffix string) string {
	quoted := make([]string, len(columns))
	for i, column := range columns {
		quoted[i] = quoteName("", column) + suffix
	}
	return strings.Join(quoted, ", ")
}

// value renders a column as text, masked when the sync asks for it.
func (q *syncQuery) value(column *dbsync.Column) string {
	text := quoteName("", column.Name) + "::text"
	if column.Mask == "" {
		return text
	}
	if column.Mask == dbsync.MaskNull {
		return "NULL::text"
	}
	digest := "encode(sha256(convert_to(" + q.arg(q.table.MaskSalt) + "::text || " + text + ", 'UTF8')), 'hex')"
	masked := "left(" + digest + ", 32)"
	switch column.Mask {
	case dbsync.MaskEmail:
		masked = "'user_' || left(" + digest + ", 12) || '@example.invalid'"
	case dbsync.MaskName:
		masked = "'Name ' || left(" + digest + ", 8)"
	case dbsync.MaskDigits:
		masked = "left(repeat(translate(" + digest + ", 'abcdef', '012345'), 1 + length(" + text + ") / 64), length(" + text + "))"
	}
	if column.MaxLength > 0 {
		masked = "left(" + masked + ", " + strconv.Itoa(column.MaxLength) + ")"
	}
	return "(" + masked + ")"
}

func (q *syncQuery) values() string {
	values := make([]string, len(q.table.Columns))
	for i := range q.table.Columns {
		values[i] = q.value(&q.table.Columns[i])
	}
	return strings.Join(values, ", ")
}

func (q *syncQuery) hash() string {
	return "('x' || left(md5(ROW(" + q.values() + ")::text), 16))::bit(64)::bigint"
}

func (q *syncQuery) keyOrder() string {
	parts := make([]string, len(q.table.Key))
	for i, name := range q.table.Key {
		parts[i] = quoteName("", name)
		if q.table.BytewiseKeys && tableColumn(q.table, name).Collation != "" {
			parts[i] += ` COLLATE "C"`
		}
	}
	return strings.Join(parts, ", ")
}

func (q *syncQuery) keyBound(key dbsync.Key) string {
	parts := make([]string, len(key))
	for i, value := range key {
		parts[i] = q.arg(value) + "::text::" + tableColumn(q.table, q.table.Key[i]).Type
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// arrays renders columns of text arrays as a row source named x(c0, c1, ...).
func (q *syncQuery) arrays(columns []any) string {
	parameters, names := make([]string, len(columns)), make([]string, len(columns))
	for i, column := range columns {
		parameters[i] = q.arg(column) + "::text[]"
		names[i] = "c" + strconv.Itoa(i)
	}
	return "unnest(" + strings.Join(parameters, ", ") + ") AS x(" + strings.Join(names, ", ") + ")"
}

func (q *syncQuery) keySource(keys []dbsync.Key) string {
	columns := make([]any, len(q.table.Key))
	casts := make([]string, len(q.table.Key))
	for i, name := range q.table.Key {
		values := make([]string, len(keys))
		for j, key := range keys {
			values[j] = key[i]
		}
		columns[i] = values
		casts[i] = "x.c" + strconv.Itoa(i) + "::" + tableColumn(q.table, name).Type
	}
	return "SELECT " + strings.Join(casts, ", ") + " FROM " + q.arrays(columns)
}

func (q *syncQuery) keyIn(keys []dbsync.Key) string {
	return "(" + columnList(q.table.Key, "") + ") IN (" + q.keySource(keys) + ")"
}

func (q *syncQuery) where(within dbsync.Range) string {
	conditions := []string{"true"}
	if within.Keys != nil {
		conditions = append(conditions, q.keyIn(within.Keys))
	}
	if within.After != nil {
		conditions = append(conditions, "("+q.keyOrder()+") > "+q.keyBound(within.After))
	}
	if within.Through != nil {
		conditions = append(conditions, "("+q.keyOrder()+") <= "+q.keyBound(within.Through))
	}
	if q.table.Where != "" {
		conditions = append(conditions, "("+q.table.Where+"\n)")
	}
	return " WHERE " + strings.Join(conditions, " AND ")
}

func (e *syncEndpoint) Boundary(ctx context.Context, table *dbsync.TableData, within dbsync.Range, n int) (dbsync.Key, error) {
	q := &syncQuery{table: table}
	// The offset counts within one bounded chunk, not from the start of the table.
	sql := "SELECT ARRAY[" + columnList(table.Key, "::text") + "] FROM " + q.name() + q.where(within) + " ORDER BY " + q.keyOrder() + " OFFSET " + strconv.Itoa(n-1) + " LIMIT 1"
	var key dbsync.Key
	err := e.read(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, sql, q.args...).Scan((*[]string)(&key))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return key, err
}

func readChecksum(ctx context.Context, tx pgx.Tx, table *dbsync.TableData, within dbsync.Range) (dbsync.Checksum, error) {
	q := &syncQuery{table: table}
	sql := "SELECT count(*), COALESCE(sum(h), 0)::text FROM (SELECT " + q.hash() + " AS h FROM " + q.name() + q.where(within) + ") s"
	var checksum dbsync.Checksum
	err := tx.QueryRow(ctx, sql, q.args...).Scan(&checksum.Rows, &checksum.Sum)
	return checksum, err
}

func (e *syncEndpoint) Checksum(ctx context.Context, table *dbsync.TableData, within dbsync.Range) (checksum dbsync.Checksum, err error) {
	err = e.read(ctx, func(tx pgx.Tx) error {
		var err error
		checksum, err = readChecksum(ctx, tx, table, within)
		return err
	})
	return checksum, err
}

func readHashes(ctx context.Context, tx pgx.Tx, table *dbsync.TableData, within dbsync.Range, limit int, lock bool) (dbsync.Hashes, bool, error) {
	q := &syncQuery{table: table}
	sql := "SELECT ARRAY[" + columnList(table.Key, "::text") + "], " + q.hash() + " FROM " + q.name() + q.where(within) + " LIMIT " + strconv.Itoa(limit+1)
	if lock {
		sql += " FOR UPDATE"
	}
	rows, err := tx.Query(ctx, sql, q.args...)
	if err != nil {
		return nil, false, err
	}
	hashes := dbsync.Hashes{}
	var key []string
	var hash int64
	_, err = pgx.ForEachRow(rows, []any{&key, &hash}, func() error {
		row := dbsync.RowHash{Key: key, Hash: hash}
		hashes[row.Key.ID()] = row
		key = nil
		return nil
	})
	return hashes, len(hashes) > limit, err
}

func (e *syncEndpoint) Hashes(ctx context.Context, table *dbsync.TableData, within dbsync.Range, limit int) (hashes dbsync.Hashes, overflow bool, err error) {
	err = e.read(ctx, func(tx pgx.Tx) error {
		var err error
		hashes, overflow, err = readHashes(ctx, tx, table, within, limit, false)
		return err
	})
	return hashes, overflow, err
}

func (e *syncEndpoint) Rows(ctx context.Context, table *dbsync.TableData, within dbsync.Range, fn func([]dbsync.Row) error) error {
	q := &syncQuery{table: table}
	key := "'{}'::text[]"
	if len(table.Key) > 0 {
		key = "ARRAY[" + columnList(table.Key, "::text") + "]"
	}
	sql := "SELECT " + key + ", " + q.values() + " FROM " + q.name() + q.where(within)
	return e.read(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, q.args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		batch, size := []dbsync.Row{}, 0
		for rows.Next() {
			row := dbsync.Row{Values: make([]*string, len(table.Columns))}
			fields := make([]any, 0, len(table.Columns)+1)
			fields = append(fields, (*[]string)(&row.Key))
			for i := range row.Values {
				fields = append(fields, &row.Values[i])
			}
			if err := rows.Scan(fields...); err != nil {
				return err
			}
			for _, value := range row.Values {
				if value != nil {
					size += len(*value)
				}
			}
			batch = append(batch, row)
			if len(batch) >= syncBatchRows || size >= syncBatchBytes {
				if err := fn(batch); err != nil {
					return err
				}
				batch, size = []dbsync.Row{}, 0
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(batch) > 0 {
			return fn(batch)
		}
		return nil
	})
}

func (e *syncEndpoint) collectKeys(ctx context.Context, sql string, args []any) ([]dbsync.Key, error) {
	keys := []dbsync.Key{}
	err := e.read(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		var key []string
		_, err = pgx.ForEachRow(rows, []any{&key}, func() error {
			keys = append(keys, key)
			key = nil
			return nil
		})
		return err
	})
	return keys, err
}

func (e *syncEndpoint) ExistingKeys(ctx context.Context, table *dbsync.TableData, keys []dbsync.Key) (map[string]bool, error) {
	q := &syncQuery{table: table}
	found, err := e.collectKeys(ctx, "SELECT ARRAY["+columnList(table.Key, "::text")+"] FROM "+q.name()+" WHERE "+q.keyIn(keys), q.args)
	existing := make(map[string]bool, len(found))
	for _, key := range found {
		existing[key.ID()] = true
	}
	return existing, err
}

func (e *syncEndpoint) LinkedKeys(ctx context.Context, from *dbsync.TableData, fromColumns []string, keys []dbsync.Key, to *dbsync.TableData, toColumns []string, limit int) ([]dbsync.Key, error) {
	q := &syncQuery{table: from}
	linked := "SELECT " + columnList(fromColumns, "") + " FROM " + q.name() + " WHERE " + q.keyIn(keys)
	q.table = to
	sql := "SELECT DISTINCT ARRAY[" + columnList(to.Key, "::text") + "] FROM " + q.name() + " WHERE (" + columnList(toColumns, "") + ") IN (" + linked + ") LIMIT " + strconv.Itoa(limit)
	return e.collectKeys(ctx, sql, q.args)
}

// Query runs one statement in a read-only transaction. The protocol used here
// accepts a single statement, so the transaction cannot be ended from inside.
func (e *syncEndpoint) Query(ctx context.Context, sql string, limit int) (*dbsync.QueryResult, error) {
	result := &dbsync.QueryResult{Rows: [][]*string{}}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tx, err := e.conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, sql, pgx.QueryResultFormats{pgx.TextFormatCode})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for _, field := range rows.FieldDescriptions() {
		result.Columns = append(result.Columns, field.Name)
	}
	for rows.Next() {
		if len(result.Rows) == limit {
			result.Truncated = true
			// Canceling spares reading the rest of a large result.
			cancel()
			return result, nil
		}
		row := make([]*string, len(result.Columns))
		for i, raw := range rows.RawValues() {
			if raw != nil {
				value := string(raw)
				row[i] = &value
			}
		}
		result.Rows = append(result.Rows, row)
	}
	return result, rows.Err()
}

// lockWait covers the moment the server needs to notice that the connection of
// a sync that was just stopped is gone.
const lockWait = 5 * time.Second

func (e *syncEndpoint) LockTarget(ctx context.Context) error {
	for deadline := time.Now().Add(lockWait); ; {
		var locked bool
		if err := e.conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended('whodb-sync', 0))").Scan(&locked); err != nil {
			return err
		}
		if locked {
			return nil
		}
		if time.Now().After(deadline) {
			return dbsync.ErrTargetBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (e *syncEndpoint) PrepareBackup(ctx context.Context, table *dbsync.TableData, jobID string) (string, error) {
	digest := sha256.Sum256([]byte(table.ID()))
	name := table.Schema + "_" + table.Name
	if len(name) > 40 {
		name = strings.ToValidUTF8(name[:40], "")
	}
	name = jobID[:min(8, len(jobID))] + "_" + name + "_" + hex.EncodeToString(digest[:3])
	backup := quoteName(syncBackupSchema, name)
	err := pgx.BeginFunc(ctx, e.conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+quoteName("", syncBackupSchema)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS "+backup+" AS SELECT ''::text AS whodb_action, now() AS whodb_saved_at, t.* FROM "+quoteName(table.Schema, table.Name)+" AS t WITH NO DATA")
		return err
	})
	return backup, err
}

// AdvanceSequences only ever raises a sequence.
func (e *syncEndpoint) AdvanceSequences(ctx context.Context, table *dbsync.TableData) error {
	type sequence struct{ Column, Schema, Name string }
	rows, err := e.conn.Query(ctx, `
		SELECT DISTINCT a.attname, n.nspname, s.relname
		FROM pg_class t JOIN pg_namespace tn ON tn.oid = t.relnamespace JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum > 0 AND NOT a.attisdropped
		LEFT JOIN pg_attrdef d ON d.adrelid = t.oid AND d.adnum = a.attnum
		JOIN pg_depend p ON (p.classid = 'pg_class'::regclass AND p.refclassid = 'pg_class'::regclass AND p.refobjid = t.oid AND p.refobjsubid = a.attnum AND p.deptype IN ('a', 'i'))
			OR (p.classid = 'pg_attrdef'::regclass AND p.objid = d.oid AND p.refclassid = 'pg_class'::regclass)
		JOIN pg_class s ON s.relkind = 'S' AND s.oid IN (p.objid, p.refobjid) JOIN pg_namespace n ON n.oid = s.relnamespace JOIN pg_sequence q ON q.seqrelid = s.oid AND q.seqincrement > 0
		WHERE tn.nspname = $1 AND t.relname = $2 AND a.atttypid IN ('int2'::regtype, 'int4'::regtype, 'int8'::regtype)`, table.Schema, table.Name)
	if err != nil {
		return err
	}
	sequences, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sequence]) // bounded: sequences of one table
	if err != nil {
		return err
	}
	for _, s := range sequences {
		name := quoteName(s.Schema, s.Name)
		sql := "SELECT setval($1::text::regclass, m) FROM (SELECT max(" + quoteName("", s.Column) + ")::bigint AS m FROM " + quoteName(table.Schema, table.Name) + ") t, " + name + " q WHERE m > q.last_value OR (m = q.last_value AND NOT q.is_called)"
		if _, err := e.conn.Exec(ctx, sql, name); err != nil {
			return err
		}
	}
	return nil
}

func (e *syncEndpoint) ApplyPlan(ctx context.Context, statements []dbsync.Statement, check func(*dbsync.Structure) error, progress func(done int)) error {
	done, outside := 0, 0
	for _, statement := range statements {
		if statement.OutsideTransaction {
			outside++
		}
	}
	run := func(execute func(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error), statement dbsync.Statement) error {
		if _, err := execute(ctx, statement.SQL, pgx.QueryExecModeSimpleProtocol); err != nil {
			return fmt.Errorf("%s: %w", firstLine(statement.SQL), syncError(err))
		}
		done++
		progress(done)
		return nil
	}
	if outside > 0 {
		structure, err := e.Structure(ctx)
		if err != nil {
			return err
		}
		if err := check(structure); err != nil {
			return err
		}
		for _, statement := range statements {
			if statement.OutsideTransaction {
				if err := run(e.conn.Exec, statement); err != nil {
					return err
				}
			}
		}
	}
	return pgx.BeginFunc(ctx, e.conn, func(tx pgx.Tx) error {
		if outside == 0 {
			if err := useCatalogNames(ctx, tx); err != nil {
				return err
			}
			structure, err := readStructure(ctx, tx)
			if err != nil {
				return err
			}
			if err := check(structure); err != nil {
				return err
			}
			// Definitions are fully qualified, but code they run, such as functions
			// behind a materialized view, may rely on the usual search path.
			if _, err := tx.Exec(ctx, "SET LOCAL search_path TO DEFAULT"); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "SET LOCAL check_function_bodies = off"); err != nil {
			return err
		}
		for _, statement := range statements {
			if !statement.OutsideTransaction {
				if err := run(tx.Exec, statement); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func firstLine(sql string) string {
	line, _, _ := strings.Cut(sql, "\n")
	return line
}

type syncWrite struct {
	tx       pgx.Tx
	table    *dbsync.TableData
	options  dbsync.WriteOptions
	triggers []string
}

func (e *syncEndpoint) BeginWrite(ctx context.Context, table *dbsync.TableData, options dbsync.WriteOptions) (dbsync.WriteTx, error) {
	tx, err := e.conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite, IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	w := &syncWrite{tx: tx, table: table, options: options}
	if options.DisableTriggers {
		if err := w.disableTriggers(ctx); err != nil {
			w.Rollback()
			return nil, syncError(err)
		}
	}
	return w, nil
}

func (w *syncWrite) name() string { return quoteName(w.table.Schema, w.table.Name) }

// disableTriggers changes the triggers inside the transaction and Commit turns
// them back on, so no other session ever runs without them.
func (w *syncWrite) disableTriggers(ctx context.Context) error {
	if _, err := w.tx.Exec(ctx, "LOCK TABLE "+w.name()+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	rows, err := w.tx.Query(ctx, `SELECT CASE t.tgenabled WHEN 'A' THEN 'ENABLE ALWAYS TRIGGER ' ELSE 'ENABLE TRIGGER ' END || quote_ident(t.tgname) FROM pg_trigger t
		JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2 AND NOT t.tgisinternal AND t.tgenabled IN ('O', 'A')`, w.table.Schema, w.table.Name)
	if err != nil {
		return err
	}
	if w.triggers, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil { // bounded: triggers of one table
		return err
	}
	for _, enable := range w.triggers {
		_, trigger, _ := strings.Cut(enable, "TRIGGER ")
		if _, err := w.tx.Exec(ctx, "ALTER TABLE "+w.name()+" DISABLE TRIGGER "+trigger); err != nil {
			return err
		}
	}
	return nil
}

func (w *syncWrite) Hashes(ctx context.Context, within dbsync.Range, limit int) (dbsync.Hashes, bool, error) {
	hashes, overflow, err := readHashes(ctx, w.tx, w.table, within, limit, !w.options.InsertOnly)
	return hashes, overflow, syncError(err)
}

func (w *syncWrite) LockTable(ctx context.Context) (dbsync.Checksum, error) {
	if _, err := w.tx.Exec(ctx, "LOCK TABLE "+w.name()+" IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return dbsync.Checksum{}, syncError(err)
	}
	return readChecksum(ctx, w.tx, w.table, dbsync.Range{})
}

func rowArrays(rows []dbsync.Row, indexes []int) []any {
	columns := make([]any, len(indexes))
	for i, index := range indexes {
		values := make([]*string, len(rows))
		for j := range rows {
			values[j] = rows[j].Values[index]
		}
		columns[i] = values
	}
	return columns
}

func (w *syncWrite) Insert(ctx context.Context, rows []dbsync.Row) (int64, error) {
	q := &syncQuery{table: w.table}
	indexes, names, casts, overriding := []int{}, []string{}, []string{}, ""
	for i := range w.table.Columns {
		column := &w.table.Columns[i]
		if column.Computed {
			continue
		}
		if column.Identity {
			overriding = " OVERRIDING SYSTEM VALUE"
		}
		casts = append(casts, "x.c"+strconv.Itoa(len(indexes))+"::"+column.Type)
		names = append(names, column.Name)
		indexes = append(indexes, i)
	}
	sql := "INSERT INTO " + w.name() + " (" + columnList(names, "") + ")" + overriding + " SELECT " + strings.Join(casts, ", ") + " FROM " + q.arrays(rowArrays(rows, indexes))
	if len(w.table.Key) > 0 {
		sql += " ON CONFLICT DO NOTHING"
	}
	return w.exec(ctx, sql, q.args)
}

func (w *syncWrite) exec(ctx context.Context, sql string, args []any) (int64, error) {
	tag, err := w.tx.Exec(ctx, sql, args...)
	return tag.RowsAffected(), syncError(err)
}

func (w *syncWrite) backup(ctx context.Context, action string, keys []dbsync.Key) error {
	if w.options.BackupTable == "" {
		return nil
	}
	q := &syncQuery{table: w.table}
	sql := "INSERT INTO " + w.options.BackupTable + " SELECT " + q.arg(action) + "::text, now(), t.* FROM " + w.name() + " AS t"
	if keys != nil {
		sql += " WHERE " + q.keyIn(keys)
	}
	_, err := w.exec(ctx, sql, q.args)
	return err
}

func (w *syncWrite) Update(ctx context.Context, rows []dbsync.Row) (int64, error) {
	keys := make([]dbsync.Key, len(rows))
	for i := range rows {
		keys[i] = rows[i].Key
	}
	if err := w.backup(ctx, "update", keys); err != nil {
		return 0, err
	}
	q := &syncQuery{table: w.table}
	indexes, sets, matches := []int{}, []string{}, []string{}
	for i := range w.table.Columns {
		column := &w.table.Columns[i]
		reference := "x.c" + strconv.Itoa(len(indexes)) + "::" + column.Type
		switch {
		case isKeyColumn(w.table, column.Name):
			matches = append(matches, "t."+quoteName("", column.Name)+" = "+reference)
		case column.Computed || column.Identity:
			continue
		default:
			sets = append(sets, quoteName("", column.Name)+" = "+reference)
		}
		indexes = append(indexes, i)
	}
	if len(sets) == 0 {
		return 0, nil
	}
	sql := "UPDATE " + w.name() + " AS t SET " + strings.Join(sets, ", ") + " FROM " + q.arrays(rowArrays(rows, indexes)) + " WHERE " + strings.Join(matches, " AND ")
	return w.exec(ctx, sql, q.args)
}

func isKeyColumn(table *dbsync.TableData, name string) bool {
	for _, key := range table.Key {
		if key == name {
			return true
		}
	}
	return false
}

func (w *syncWrite) Delete(ctx context.Context, keys []dbsync.Key) (int64, error) {
	if err := w.backup(ctx, "delete", keys); err != nil {
		return 0, err
	}
	q := &syncQuery{table: w.table}
	return w.exec(ctx, "DELETE FROM "+w.name()+" WHERE "+q.keyIn(keys), q.args)
}

func (w *syncWrite) DeleteAll(ctx context.Context) (int64, error) {
	if err := w.backup(ctx, "delete", nil); err != nil {
		return 0, err
	}
	return w.exec(ctx, "DELETE FROM "+w.name(), nil)
}

func (w *syncWrite) Commit(ctx context.Context) error {
	if len(w.triggers) > 0 {
		// Deferred checks still pending would block the ALTER TABLE.
		if _, err := w.tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
			return syncError(err)
		}
		for _, enable := range w.triggers {
			if _, err := w.tx.Exec(ctx, "ALTER TABLE "+w.name()+" "+enable); err != nil {
				return syncError(err)
			}
		}
	}
	return syncError(w.tx.Commit(ctx))
}

func (w *syncWrite) Rollback() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.tx.Rollback(ctx)
}
