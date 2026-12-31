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
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
)

const (
	searchTableTimeout = 30 * time.Second
	searchRowsPerTable = 20
	searchRowsShown    = 5
	maxValueMatches    = 200
	maxSearchRowText   = 4000
)

func likePattern(term string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(term) + "%"
}

// SearchNames finds tables, views, columns, functions, and indexes by name.
func (p *PostgresPlugin) SearchNames(ctx context.Context, config *engine.PluginConfig, term string, limit int) ([]dbtools.NameMatch, error) {
	matches := []dbtools.NameMatch{}
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT * FROM (
				SELECT CASE c.relkind WHEN 'v' THEN 'view' WHEN 'm' THEN 'view' WHEN 'i' THEN 'index' WHEN 'I' THEN 'index' ELSE 'table' END AS kind, n.nspname AS schema,
					COALESCE((SELECT t.relname FROM pg_index i JOIN pg_class t ON t.oid = i.indrelid WHERE i.indexrelid = c.oid), c.relname) AS "table", c.relname AS name, '' AS type
				FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f', 'i', 'I') AND `+userSchemas+` AND c.relname ILIKE $1
				UNION ALL
				SELECT 'column', n.nspname, c.relname, a.attname, format_type(a.atttypid, a.atttypmod)
				FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND NOT c.relispartition AND a.attnum > 0 AND NOT a.attisdropped AND `+userSchemas+` AND a.attname ILIKE $1
				UNION ALL
				SELECT 'function', n.nspname, '', f.proname, pg_get_function_identity_arguments(f.oid)
				FROM pg_proc f JOIN pg_namespace n ON n.oid = f.pronamespace WHERE `+userSchemas+` AND `+notFromExtension("pg_proc", "f.oid")+` AND f.proname ILIKE $1) found
			ORDER BY array_position(ARRAY['table', 'view', 'column', 'function', 'index'], kind), length(name), schema, "table", name LIMIT $2`, likePattern(term), limit)
		if err != nil {
			return err
		}
		matches, err = pgx.CollectRows(rows, pgx.RowToStructByPos[dbtools.NameMatch]) // bounded: LIMIT
		return err
	})
	return matches, err
}

var uuidPattern = regexp.MustCompile(`^(?i)[0-9a-f]{8}-?([0-9a-f]{4}-?){3}[0-9a-f]{12}$`)

var uuidPart = regexp.MustCompile(`^(?i)[0-9a-f-]+$`)

// partPatterns tells by type category which terms numbers and dates can contain
// once they are written as text.
var partPatterns = map[string]*regexp.Regexp{
	"N": regexp.MustCompile(`^(?i)[0-9.,$e+-]+$`),
	"D": regexp.MustCompile(`^[0-9:. +-]+$`),
}

type searchColumn struct {
	Table      uint32
	Schema     string
	Relation   string
	Readable   bool
	Name, Type string
	Category   string
}

// condition matches a column against $1, or returns nothing when the column
// cannot hold the term. Equality keeps the column bare so an index can help.
func (c *searchColumn) condition(term string, exact bool) string {
	column := "whodb_row." + quoteName("", c.Name)
	if !exact {
		if c.Category == "S" || c.Category == "E" || c.Type == "json" || c.Type == "jsonb" || c.Type == "xml" {
			return column + "::text ILIKE $1::text"
		}
		if pattern := partPatterns[c.Category]; pattern != nil && pattern.MatchString(term) || c.Type == "uuid" && uuidPart.MatchString(term) {
			return column + "::text ILIKE $1::text"
		}
		return ""
	}
	switch c.Type {
	case "text", "varchar":
		return column + " = $1::text"
	case "bpchar":
		return column + " = $1::text::bpchar"
	case "uuid":
		if uuidPattern.MatchString(term) {
			return column + " = $1::text::uuid"
		}
		return ""
	case "int2", "int4", "int8":
		if _, err := strconv.ParseInt(term, 10, 64); err == nil {
			return column + " = $1::text::int8"
		}
		return ""
	case "numeric":
		if _, ok := new(big.Rat).SetString(term); ok && !strings.ContainsAny(term, "/eE_xXpP") {
			return column + " = $1::text::numeric"
		}
		return ""
	}
	if pattern := partPatterns[c.Category]; c.Category == "S" || c.Category == "E" || pattern != nil && pattern.MatchString(term) {
		return column + "::text = $1::text"
	}
	return ""
}

// SearchValues looks for a value in every table, giving each one limited time.
func (p *PostgresPlugin) SearchValues(ctx context.Context, config *engine.PluginConfig, term string, exact bool) (*dbtools.ValueSearch, error) {
	search := &dbtools.ValueSearch{Matches: []dbtools.ValueMatch{}, Skipped: []string{}}
	argument := term
	if !exact {
		argument = likePattern(term)
	}
	err := p.withTools(ctx, config, searchTableTimeout, func(conn *pgx.Conn) error {
		columns := []searchColumn{}
		err := collect(ctx, conn, `
			SELECT c.oid, n.nspname, c.relname, has_schema_privilege(n.oid, 'USAGE') AND has_table_privilege(c.oid, 'SELECT'), a.attname, y.typname, y.typcategory::text
			FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid = a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace JOIN pg_catalog.pg_type y ON y.oid = a.atttypid
			WHERE c.relkind IN ('r', 'p', 'm') AND NOT c.relispartition AND a.attnum > 0 AND NOT a.attisdropped AND `+userSchemas+` ORDER BY n.nspname, c.relname, c.oid, a.attnum`, func(c *searchColumn) {
			columns = append(columns, *c)
		})
		if err != nil {
			return err
		}
		for start := 0; start < len(columns) && len(search.Matches) < maxValueMatches; {
			end := start + 1
			for end < len(columns) && columns[end].Table == columns[start].Table {
				end++
			}
			table := columns[start:end]
			start = end
			search.Tables++
			name := relationLabel(table[0].Schema, table[0].Relation)
			if !table[0].Readable {
				search.Skipped = append(search.Skipped, name+": no permission to read it")
				continue
			}
			matches, err := searchTable(ctx, conn, table, term, argument, exact)
			var failure *pgconn.PgError
			switch {
			case errors.As(err, &failure) && failure.Code == "57014" && ctx.Err() == nil:
				search.Skipped = append(search.Skipped, fmt.Sprintf("%s: took longer than %s", name, searchTableTimeout))
			case errors.As(err, &failure) && ctx.Err() == nil:
				search.Skipped = append(search.Skipped, name+": "+failure.Message)
			case err != nil:
				return err
			}
			search.Matches = append(search.Matches, matches...)
		}
		return nil
	})
	return search, err
}

func relationLabel(schema, name string) string { return schema + "." + name }

func searchTable(ctx context.Context, conn *pgx.Conn, columns []searchColumn, term, argument string, exact bool) ([]dbtools.ValueMatch, error) {
	searched := []string{}
	conditions := []string{}
	for i := range columns {
		if condition := columns[i].condition(term, exact); condition != "" {
			searched = append(searched, columns[i].Name)
			conditions = append(conditions, condition)
		}
	}
	if len(searched) == 0 {
		return nil, nil
	}
	flags := make([]string, len(conditions))
	for i, condition := range conditions {
		flags[i] = "COALESCE(" + condition + ", false)"
	}
	query := "SELECT ARRAY[" + strings.Join(flags, ", ") + "], left(row_to_json(whodb_row)::text, " + strconv.Itoa(maxSearchRowText) + ") FROM " +
		quoteName(columns[0].Schema, columns[0].Relation) + " whodb_row WHERE " + strings.Join(conditions, " OR ") + " LIMIT " + strconv.Itoa(searchRowsPerTable)
	matches := []dbtools.ValueMatch{}
	index := map[string]int{}
	err := pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, argument)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var found []bool
			var document string
			if err := rows.Scan(&found, &document); err != nil {
				return err
			}
			for i, hit := range found {
				if !hit {
					continue
				}
				position, ok := index[searched[i]]
				if !ok {
					position = len(matches)
					index[searched[i]] = position
					matches = append(matches, dbtools.ValueMatch{Schema: columns[0].Schema, Table: columns[0].Relation, Column: searched[i]})
				}
				if len(matches[position].Rows) < searchRowsShown {
					matches[position].Rows = append(matches[position].Rows, document)
				}
			}
		}
		return rows.Err()
	})
	return matches, err
}
