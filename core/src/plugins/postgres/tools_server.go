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
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
)

var _ dbtools.Driver = (*PostgresPlugin)(nil)

const (
	toolTimeout    = time.Minute
	maxHealthRows  = 200
	maxSessionRows = 500

	maxToolWarnings = 50
)

// noise matches warnings about the catalogs all databases share, which only a
// superuser may maintain, and those that repeat one about a table per column.
var noise = regexp.MustCompile(`"pg_[^"]*"|for column "`)

// withWarnings is withTools for statements that skip what they may not touch and
// only warn about it.
func (p *PostgresPlugin) withWarnings(ctx context.Context, config *engine.PluginConfig, timeout time.Duration, fn func(conn *pgx.Conn) error) ([]string, error) {
	warnings, more := []string{}, false
	conn, err := p.toolConn(ctx, config, timeout, func(notice *pgconn.Notice) {
		switch {
		case notice.SeverityUnlocalized != "WARNING" || noise.MatchString(notice.Message) || slices.Contains(warnings, notice.Message):
		case len(warnings) == maxToolWarnings:
			more = true
		default:
			warnings = append(warnings, notice.Message)
		}
	})
	if err != nil {
		return nil, err
	}
	defer closeSyncConn(conn)
	err = fn(conn)
	if more {
		warnings = append(warnings, "…")
	}
	return warnings, err
}

var leftoverIndex = regexp.MustCompile(`_cc(new|old)\d*$`)

// toolConn opens a connection for one tool call. A timeout of zero lets
// statements run until the context ends.
func (p *PostgresPlugin) toolConn(ctx context.Context, config *engine.PluginConfig, timeout time.Duration, onNotice func(*pgconn.Notice)) (*pgx.Conn, error) {
	connConfig, _, err := p.connectionConfig(config)
	if err != nil {
		return nil, err
	}
	connConfig.OnNotice = func(_ *pgconn.PgConn, notice *pgconn.Notice) { onNotice(notice) }
	conn, err := pgx.ConnectConfig(ctx, connConfig)
	if err != nil {
		return nil, err
	}
	_, err = conn.Exec(ctx, `SELECT set_config('TimeZone', 'UTC', false), set_config('DateStyle', 'ISO, YMD', false),
		set_config('lock_timeout', '15s', false), set_config('statement_timeout', $1, false), set_config('application_name', 'WhoDB', false)`,
		strconv.FormatInt(timeout.Milliseconds(), 10))
	if err != nil {
		closeSyncConn(conn)
		return nil, err
	}
	return conn, nil
}

// withTools runs fn on a connection of its own.
func (p *PostgresPlugin) withTools(ctx context.Context, config *engine.PluginConfig, timeout time.Duration, fn func(conn *pgx.Conn) error) error {
	conn, err := p.toolConn(ctx, config, timeout, func(*pgconn.Notice) {})
	if err != nil {
		return err
	}
	defer closeSyncConn(conn)
	return fn(conn)
}

// readCatalog runs fn read-only with nothing but pg_catalog on the search path.
func (p *PostgresPlugin) readCatalog(ctx context.Context, config *engine.PluginConfig, fn func(tx pgx.Tx) error) error {
	return p.withTools(ctx, config, toolTimeout, func(conn *pgx.Conn) error {
		return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if err := useCatalogNames(ctx, tx); err != nil {
				return err
			}
			return fn(tx)
		})
	})
}

func quoteLiteral(value string) string {
	quoted := "'" + strings.ReplaceAll(value, "'", "''") + "'"
	if strings.Contains(value, `\`) {
		return "E" + strings.ReplaceAll(quoted, `\`, `\\`)
	}
	return quoted
}

// Databases lists the databases that accept connections. Columns that depend
// on the server version are read through JSON.
func (p *PostgresPlugin) Databases(ctx context.Context, config *engine.PluginConfig) ([]dbtools.Database, error) {
	databases := []dbtools.Database{}
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		return collect(ctx, tx, `
			SELECT d.datname, pg_get_userbyid(d.datdba), CASE WHEN has_database_privilege(d.oid, 'CONNECT') OR pg_has_role('pg_read_all_stats', 'USAGE') THEN pg_database_size(d.oid) ELSE -1 END,
				pg_encoding_to_char(d.encoding), COALESCE(d.datcollate, ''), COALESCE(d.datctype, ''), COALESCE(to_jsonb(d)->>'datlocprovider', 'c'),
				COALESCE(to_jsonb(d)->>'datlocale', to_jsonb(d)->>'daticulocale', ''), d.datname = current_database(), has_database_privilege(d.oid, 'CONNECT')
			FROM pg_database d WHERE d.datallowconn AND NOT d.datistemplate ORDER BY d.datname`, func(d *dbtools.Database) {
			databases = append(databases, *d)
		})
	})
	return databases, err
}

// CreateDatabase copies from template0, the only template that accepts another
// encoding or collation than its own.
func (p *PostgresPlugin) CreateDatabase(ctx context.Context, config *engine.PluginConfig, name string, like *dbtools.Database) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("the new database needs a name")
	}
	if len(name) > 63 {
		return errors.New("the database name is longer than 63 bytes")
	}
	statement := "CREATE DATABASE " + quoteName("", name) + " TEMPLATE template0"
	if like != nil {
		statement += " ENCODING " + quoteLiteral(like.Encoding) + " LC_COLLATE " + quoteLiteral(like.Collate) + " LC_CTYPE " + quoteLiteral(like.CType)
		switch like.Provider {
		case "i":
			statement += " LOCALE_PROVIDER icu ICU_LOCALE " + quoteLiteral(like.Locale)
		case "b":
			statement += " LOCALE_PROVIDER builtin BUILTIN_LOCALE " + quoteLiteral(like.Locale)
		}
	}
	return p.withTools(ctx, config, 0, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, statement)
		return err
	})
}

// DropDatabase also ends the sessions a killed program left behind.
func (p *PostgresPlugin) DropDatabase(ctx context.Context, config *engine.PluginConfig, name string) error {
	return p.withTools(ctx, config, 0, func(conn *pgx.Conn) error {
		statement := "DROP DATABASE " + quoteName("", name)
		major, _, _ := strings.Cut(conn.PgConn().ParameterStatus("server_version"), ".")
		if number, err := strconv.Atoi(major); err == nil && number >= 13 {
			statement += " WITH (FORCE)"
		}
		_, err := conn.Exec(ctx, statement)
		return err
	})
}

// Activity reports the sessions of the whole server.
func (p *PostgresPlugin) Activity(ctx context.Context, config *engine.PluginConfig) (*dbtools.Activity, error) {
	activity := &dbtools.Activity{Sessions: []dbtools.Session{}}
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT current_setting('server_version'), pg_postmaster_start_time(), current_setting('max_connections')::int,
				(SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend')::int,
				(SELECT COALESCE(sum(blks_hit) / NULLIF(sum(blks_hit) + sum(blks_read), 0), 1) FROM pg_stat_database)::float8,
				NOT pg_has_role('pg_read_all_stats', 'USAGE')`).
			Scan(&activity.Version, &activity.StartedAt, &activity.MaxConnections, &activity.Connections, &activity.CacheHitRatio, &activity.Limited)
		if err != nil {
			return err
		}
		type row struct {
			PID                                                                int
			Started, User, Database, Application, Client, State, Wait, Queried string
			Seconds                                                            float64
			BlockedBy                                                          []int
		}
		return collect(ctx, tx, `
			SELECT pid, COALESCE(backend_start::text, ''), COALESCE(usename, ''), COALESCE(datname, ''), COALESCE(application_name, ''), COALESCE(host(client_addr), ''),
				COALESCE(state, ''), COALESCE(wait_event_type || ': ' || wait_event, ''), left(COALESCE(query, ''), 4000),
				COALESCE(extract(epoch FROM clock_timestamp() - CASE WHEN state = 'active' THEN query_start ELSE state_change END), 0)::float8, pg_blocking_pids(pid)
			FROM pg_stat_activity WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()
			ORDER BY state = 'active' DESC NULLS LAST, state LIKE 'idle in transaction%' DESC NULLS LAST, 10 DESC LIMIT `+strconv.Itoa(maxSessionRows), func(r *row) {
			activity.Sessions = append(activity.Sessions, dbtools.Session{
				PID: r.PID, StartedAt: r.Started, User: r.User, Database: r.Database, Application: r.Application, Client: r.Client,
				State: r.State, Wait: r.Wait, Query: r.Queried, Seconds: r.Seconds, BlockedBy: r.BlockedBy, Own: r.Application == "WhoDB",
			})
		})
	})
	return activity, err
}

// EndSession compares the start time as well, because the server reuses
// process IDs.
func (p *PostgresPlugin) EndSession(ctx context.Context, config *engine.PluginConfig, pid int, startedAt string, terminate bool) (bool, error) {
	function := "pg_cancel_backend"
	if terminate {
		function = "pg_terminate_backend"
	}
	ended := false
	err := p.withTools(ctx, config, toolTimeout, func(conn *pgx.Conn) error {
		err := conn.QueryRow(ctx, "SELECT "+function+"(pid) FROM pg_stat_activity WHERE pid = $1 AND backend_start = $2::text::timestamptz AND pid <> pg_backend_pid()", pid, startedAt).Scan(&ended)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	return ended, err
}

// Health reads the statistics of the current database.
func (p *PostgresPlugin) Health(ctx context.Context, config *engine.PluginConfig) (*dbtools.Health, error) {
	health := &dbtools.Health{}
	limit := " LIMIT " + strconv.Itoa(maxHealthRows)
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT pg_database_size(d.oid), age(d.datfrozenxid) * 100.0::float8 / 2147483647, s.stats_reset
			FROM pg_database d JOIN pg_stat_database s ON s.datid = d.oid WHERE d.datname = current_database()`).Scan(&health.Bytes, &health.WraparoundPercent, &health.StatsSince)
		if err != nil {
			return err
		}
		err = collect(ctx, tx, `
			SELECT n.nspname, c.relname, COALESCE(NULLIF(s.n_live_tup, 0), greatest(c.reltuples, 0))::bigint, pg_table_size(c.oid), pg_indexes_size(c.oid), COALESCE(s.n_dead_tup, 0)::bigint,
				greatest(s.last_vacuum, s.last_autovacuum), greatest(s.last_analyze, s.last_autoanalyze), COALESCE(s.n_dead_tup > 1000 AND s.n_dead_tup > s.n_live_tup * 0.2, false)
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace LEFT JOIN pg_stat_all_tables s ON s.relid = c.oid
			WHERE c.relkind IN ('r', 'm') AND `+userSchemas+` ORDER BY 9 DESC, pg_total_relation_size(c.oid) DESC`+limit, func(t *dbtools.TableHealth) {
			health.Tables = append(health.Tables, *t)
		})
		if err != nil {
			return err
		}
		// The columns of a duplicate are the leading columns of its twin. An index
		// that enforces something, or belongs to a partitioned one, has to stay.
		err = collect(ctx, tx, `
			WITH indexes AS (
				SELECT i.*, x.relname, x.relam, n.nspname, c.relname AS tablename, pg_relation_size(i.indexrelid) AS bytes,
					i.indisunique OR i.indisexclusion OR x.relispartition OR EXISTS (SELECT 1 FROM pg_constraint k WHERE k.conindid = i.indexrelid) AS needed
				FROM pg_index i JOIN pg_class x ON x.oid = i.indexrelid JOIN pg_class c ON c.oid = i.indrelid JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE x.relkind = 'i' AND `+userSchemas+`
			), found AS (
				SELECT a.*, t.relname AS twin,
					CASE WHEN NOT a.indisvalid THEN 'invalid' WHEN t.relname IS NOT NULL THEN 'duplicate' ELSE 'unused' END AS code
				FROM indexes a LEFT JOIN LATERAL (
					SELECT b.relname FROM indexes b JOIN pg_am m ON m.oid = b.relam WHERE b.indrelid = a.indrelid AND b.indexrelid <> a.indexrelid AND b.relam = a.relam AND b.indisvalid
						AND a.indexprs IS NULL AND b.indexprs IS NULL AND a.indpred IS NULL AND b.indpred IS NULL AND a.indnatts = a.indnkeyatts AND b.indnkeyatts >= a.indnkeyatts
						AND (b.indkey::text = a.indkey::text OR m.amname = 'btree') AND b.indkey::text || ' ' LIKE a.indkey::text || ' %' AND b.indclass::text || ' ' LIKE a.indclass::text || ' %'
						AND b.indcollation::text || ' ' LIKE a.indcollation::text || ' %' AND b.indoption::text || ' ' LIKE a.indoption::text || ' %'
						AND (b.indkey::text <> a.indkey::text OR b.needed OR b.indexrelid < a.indexrelid)
					ORDER BY b.needed DESC, b.indexrelid LIMIT 1) t ON true
				WHERE NOT a.indisvalid OR NOT a.needed AND (t.relname IS NOT NULL
					OR a.bytes > 65536 AND EXISTS (SELECT 1 FROM pg_stat_all_indexes s WHERE s.indexrelid = a.indexrelid AND s.idx_scan = 0))
			)
			SELECT nspname, tablename, relname, bytes, code, COALESCE(twin, ''), pg_get_indexdef(indexrelid), '' FROM found ORDER BY code, bytes DESC`+limit, func(i *dbtools.IndexIssue) {
			name := quoteName(i.Schema, i.Name)
			i.Fix = "DROP INDEX CONCURRENTLY " + name + ";"
			// REINDEX CONCURRENTLY leaves these when it fails; the original still works.
			if i.Code == "invalid" && !leftoverIndex.MatchString(i.Name) {
				i.Fix = "REINDEX INDEX CONCURRENTLY " + name + ";"
			}
			health.Indexes = append(health.Indexes, *i)
		})
		if err != nil {
			return err
		}
		// Partitions are listed instead of their parent, where an index cannot be
		// built concurrently.
		err = collect(ctx, tx, `
			SELECT n.nspname, c.relname, k.conname, (SELECT array_agg(a.attname::text ORDER BY u.ord) FROM unnest(k.conkey) WITH ORDINALITY u(attnum, ord) JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = u.attnum), ''
			FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE k.contype = 'f' AND c.relkind = 'r' AND c.reltuples >= 1000 AND `+userSchemas+` AND NOT EXISTS (SELECT 1 FROM pg_index i WHERE i.indrelid = c.oid AND i.indisvalid AND i.indpred IS NULL
				AND (i.indkey::int2[])[0:cardinality(k.conkey) - 1] @> k.conkey)
			ORDER BY c.reltuples DESC`+limit, func(f *dbtools.ForeignKeyIssue) {
			f.Fix = "CREATE INDEX CONCURRENTLY ON " + quoteName(f.Schema, f.Table) + " (" + columnList(f.Columns, "") + ");"
			health.ForeignKeys = append(health.ForeignKeys, *f)
		})
		if err != nil {
			return err
		}
		// A bigint sequence that fills an integer column runs out with the column.
		return collect(ctx, tx, `
			SELECT * FROM (
				SELECT s.schemaname, s.sequencename, s.last_value, l.max, (s.last_value * 100.0::float8 / l.max)::float8 AS percent
				FROM pg_sequences s JOIN pg_class c ON c.relname = s.sequencename AND c.relkind = 'S' JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = s.schemaname
				CROSS JOIN LATERAL (SELECT least(s.max_value, COALESCE((SELECT min(CASE a.atttypid WHEN 'int2'::regtype THEN 32767 WHEN 'int4'::regtype THEN 2147483647 END)
					FROM pg_depend d JOIN pg_attribute a ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
					WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.refclassid = 'pg_class'::regclass AND d.refobjsubid > 0), s.max_value)) AS max) l
				WHERE s.increment_by > 0 AND NOT s.cycle AND s.last_value IS NOT NULL AND l.max > 0) q
			WHERE percent >= 50 ORDER BY percent DESC`+limit, func(s *dbtools.SequenceIssue) {
			health.Sequences = append(health.Sequences, *s)
		})
	})
	return health, err
}

// Maintain runs upkeep on one table, or on the whole database without one.
func (p *PostgresPlugin) Maintain(ctx context.Context, config *engine.PluginConfig, action dbtools.MaintenanceAction, schema, table string) ([]string, error) {
	statement := ""
	switch action {
	case dbtools.MaintainVacuum:
		statement = "VACUUM (ANALYZE)"
	case dbtools.MaintainAnalyze:
		statement = "ANALYZE"
	case dbtools.MaintainReindex:
		if table == "" {
			return nil, errors.New("choose a table to rebuild its indexes")
		}
		statement = "REINDEX TABLE CONCURRENTLY"
	default:
		return nil, fmt.Errorf("unknown maintenance action %q", action)
	}
	if table != "" {
		statement += " " + quoteName(schema, table)
	}
	return p.withWarnings(ctx, config, 0, func(conn *pgx.Conn) error {
		if action == dbtools.MaintainReindex {
			// Waiting for older transactions blocks nobody, but giving up on it
			// leaves a broken index behind.
			if _, err := conn.Exec(ctx, "SET lock_timeout = 0"); err != nil {
				return err
			}
		}
		_, err := conn.Exec(ctx, statement)
		return err
	})
}

// EnableStatements creates the statistics extension in the current database.
func (p *PostgresPlugin) EnableStatements(ctx context.Context, config *engine.PluginConfig) error {
	return p.withTools(ctx, config, toolTimeout, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS pg_stat_statements")
		return err
	})
}

func statementsState(ctx context.Context, conn pgx.Tx) (schema string, loaded bool, err error) {
	err = conn.QueryRow(ctx, `SELECT COALESCE((SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'pg_stat_statements'), ''),
		EXISTS (SELECT 1 FROM pg_settings WHERE name = 'pg_stat_statements.max')`).Scan(&schema, &loaded)
	return schema, loaded, err
}

// ResetStatements forgets the statistics of the current database only.
func (p *PostgresPlugin) ResetStatements(ctx context.Context, config *engine.PluginConfig) error {
	return p.withTools(ctx, config, toolTimeout, func(conn *pgx.Conn) error {
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			schema, loaded, err := statementsState(ctx, tx)
			if err != nil {
				return err
			}
			if schema == "" || !loaded {
				return dbtools.ErrStatementsUnavailable
			}
			_, err = tx.Exec(ctx, "SELECT "+quoteName(schema, "pg_stat_statements_reset")+"(0, oid, 0) FROM pg_database WHERE datname = current_database()")
			return err
		})
	})
}

// Statements reads pg_stat_statements for the current database.
func (p *PostgresPlugin) Statements(ctx context.Context, config *engine.PluginConfig, order dbtools.StatementOrder) (*dbtools.StatementStats, error) {
	column := map[dbtools.StatementOrder]string{dbtools.OrderTotalTime: "total_exec_time", dbtools.OrderMeanTime: "mean_exec_time", dbtools.OrderCalls: "calls"}[order]
	if column == "" {
		return nil, fmt.Errorf("unknown order %q", order)
	}
	stats := &dbtools.StatementStats{Statements: []dbtools.Statement{}}
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		schema, loaded, err := statementsState(ctx, tx)
		if err != nil {
			return err
		}
		stats.Installed, stats.Loaded = schema != "", loaded
		if !stats.Installed || !stats.Loaded {
			return nil
		}
		return collect(ctx, tx, `
			SELECT left(COALESCE(s.query, ''), 10000), COALESCE(pg_get_userbyid(s.userid), ''), s.calls, s.total_exec_time, s.mean_exec_time, s.max_exec_time, s.rows,
				COALESCE(s.total_exec_time / NULLIF(sum(s.total_exec_time) OVER (), 0), 0)::float8, COALESCE(s.shared_blks_hit::float8 / NULLIF(s.shared_blks_hit + s.shared_blks_read, 0), 1)::float8
			FROM `+quoteName(schema, "pg_stat_statements")+` s WHERE s.dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
			ORDER BY s.`+column+` DESC LIMIT 100`, func(s *dbtools.Statement) {
			stats.Statements = append(stats.Statements, *s)
		})
	})
	return stats, err
}

// Explain sends the query through the extended protocol, which refuses more
// than one statement.
func (p *PostgresPlugin) Explain(ctx context.Context, config *engine.PluginConfig, query string, analyze bool) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", errors.New("enter a query to explain")
	}
	timeout := toolTimeout
	if analyze {
		timeout = 5 * time.Minute
	}
	var lines []string
	err := p.withTools(ctx, config, timeout, func(conn *pgx.Conn) error {
		return pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if analyze {
				query = "(ANALYZE, BUFFERS) " + query
			} else if statements := scriptStatements(query); len(statements) == 1 && statements[0].parameters > 0 {
				// Collected statements hold $1 in place of their values.
				if statements[0].parameters > math.MaxUint16 {
					return errors.New("the query has too many parameters")
				}
				if _, err := conn.PgConn().ExecParams(ctx, "PREPARE whodb_explain AS "+query, nil, nil, nil, nil).Close(); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_generic_plan"); err != nil {
					return err
				}
				query = "EXECUTE whodb_explain (" + strings.TrimSuffix(strings.Repeat("NULL, ", statements[0].parameters), ", ") + ")"
			}
			result := conn.PgConn().ExecParams(ctx, "EXPLAIN "+query, nil, nil, nil, nil)
			for result.NextRow() {
				lines = append(lines, string(result.Values()[0]))
			}
			_, err := result.Close()
			return err
		})
	})
	return strings.Join(lines, "\n"), err
}
