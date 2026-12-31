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
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/clidey/whodb/core/src/dbsync"
	"github.com/clidey/whodb/core/src/sqlident"
)

// syncBackupSchema holds the rows a sync replaced or deleted.
const syncBackupSchema = "whodb_backup"

const (
	kindSchema     = "schema"
	kindType       = "type"
	kindSequence   = "sequence"
	kindTable      = "table"
	kindColumn     = "column"
	kindIndex      = "index"
	kindConstraint = "constraint"
	kindView       = "view"
	kindMatview    = "matview"
	kindFunction   = "function"
	kindTrigger    = "trigger"
	kindPolicy     = "policy"
	kindRule       = "rule"
	kindExtension  = "extension"
)

// userSchemas filters pg_namespace n. The backup schema belongs to WhoDB.
const userSchemas = ` n.nspname !~ '^pg_' AND n.nspname NOT IN ('information_schema', '` + syncBackupSchema + `') `

func notFromExtension(class, oid string) string {
	return ` NOT EXISTS (SELECT 1 FROM pg_depend e WHERE e.classid = '` + class + `'::regclass AND e.objid = ` + oid + ` AND e.deptype = 'e') `
}

// objectAddress is how pg_depend refers to an object.
type objectAddress struct {
	class string
	oid   uint32
	sub   int32
}

type columnDetail struct {
	typeName    string
	collation   string
	notNull     bool
	defaultExpr string
	generated   bool
	identity    string
	position    int16
}

// relationDetail carries what is lost when a view or function is recreated.
type relationDetail struct {
	owner   string
	grants  []string
	comment string
	// shape is the part of the object CREATE OR REPLACE cannot change.
	shape     []string
	populated bool
	// routine is the keyword of a function, procedure or aggregate.
	routine string
	// create is the CREATE clause before the name and options what follows it.
	create, options string
	rowLevel        []string
}

type sequenceDetail struct {
	create string
	owned  string
	column string
}

type triggerDetail struct{ create, state string }

type structureReader struct {
	conn      querier
	structure *dbsync.Structure
	byAddress map[objectAddress]string
	tables    map[uint32]string
}

// quoteName renders names read from the catalog, which are never empty.
func quoteName(schema, name string) string {
	quoted, err := sqlident.New(schema, name)
	if err != nil {
		return ""
	}
	rendered, err := quoted.SQL(sqlident.DoubleQuote)
	if err != nil {
		return ""
	}
	return rendered
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// readStructure MUST run with search_path set to pg_catalog, so the server
// qualifies every name in the definitions it returns.
func readStructure(ctx context.Context, conn querier) (*dbsync.Structure, error) {
	r := &structureReader{
		conn:      conn,
		structure: &dbsync.Structure{Objects: map[string]*dbsync.Object{}},
		byAddress: map[objectAddress]string{},
		tables:    map[uint32]string{},
	}
	for _, read := range []func(context.Context) error{
		r.schemas, r.extensions, r.types, r.relations, r.sequences, r.functions, r.columns,
		r.constraints, r.indexes, r.triggers, r.policies, r.rules, r.dependencies,
	} {
		if err := read(ctx); err != nil {
			return nil, err
		}
	}
	slices.Sort(r.structure.Order)
	return r.structure, nil
}

func (r *structureReader) add(object *dbsync.Object, addresses ...objectAddress) {
	if r.structure.Objects[object.ID] == nil {
		r.structure.Order = append(r.structure.Order, object.ID)
	}
	if object.Table != "" {
		object.DependsOn = append(object.DependsOn, object.Table)
		if parent := r.structure.Objects[object.Table]; parent != nil && parent.Manual != "" {
			object.Manual = parent.Manual
		}
	} else if object.Schema != "" {
		object.DependsOn = append(object.DependsOn, kindSchema+":"+object.Schema)
	}
	r.structure.Objects[object.ID] = object
	for _, address := range addresses {
		r.byAddress[address] = object.ID
	}
}

func collect[T any](ctx context.Context, conn querier, query string, fn func(*T)) error {
	rows, err := conn.Query(ctx, query)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T]) // bounded: catalog entries of one database
	if err != nil {
		return err
	}
	for i := range items {
		fn(&items[i])
	}
	return nil
}

func (r *structureReader) schemas(ctx context.Context) error {
	type row struct {
		OID  uint32
		Name string
	}
	return collect(ctx, r.conn, `SELECT n.oid, n.nspname FROM pg_namespace n WHERE `+userSchemas+` AND `+notFromExtension("pg_namespace", "n.oid"), func(s *row) {
		r.add(&dbsync.Object{ID: kindSchema + ":" + s.Name, Kind: kindSchema, Name: s.Name, Definition: "SCHEMA"},
			objectAddress{"pg_namespace", s.OID, 0})
	})
}

func (r *structureReader) extensions(ctx context.Context) error {
	type row struct {
		OID           uint32
		Name, Version string
	}
	return collect(ctx, r.conn, `SELECT oid, extname, extversion FROM pg_extension`, func(e *row) {
		r.add(&dbsync.Object{ID: kindExtension + ":" + e.Name, Kind: kindExtension, Name: e.Name, Definition: "version " + e.Version, Manual: "extension"},
			objectAddress{"pg_extension", e.OID, 0})
	})
}

func (r *structureReader) types(ctx context.Context) error {
	type row struct {
		OID, ArrayOID uint32
		Schema, Name  string
		Kind          string
		Labels        []string
		Definition    string
	}
	return collect(ctx, r.conn, `
		SELECT t.oid, t.typarray, n.nspname, t.typname, t.typtype::text,
			COALESCE((SELECT array_agg(quote_literal(e.enumlabel) ORDER BY e.enumsortorder) FROM pg_enum e WHERE e.enumtypid = t.oid), '{}'),
			CASE t.typtype
				WHEN 'd' THEN format_type(t.typbasetype, t.typtypmod)
					|| COALESCE((SELECT ' COLLATE ' || quote_ident(cn.nspname) || '.' || quote_ident(c.collname) FROM pg_collation c JOIN pg_namespace cn ON cn.oid = c.collnamespace
						WHERE c.oid = t.typcollation AND t.typcollation <> (SELECT b.typcollation FROM pg_type b WHERE b.oid = t.typbasetype)), '')
					|| COALESCE(' DEFAULT ' || t.typdefault, '') || CASE WHEN t.typnotnull THEN ' NOT NULL' ELSE '' END
					|| COALESCE((SELECT string_agg(' CONSTRAINT ' || quote_ident(k.conname) || ' ' || pg_get_constraintdef(k.oid), '' ORDER BY k.conname)
						FROM pg_constraint k WHERE k.contypid = t.oid AND k.contype = 'c'), '')
				WHEN 'c' THEN COALESCE((SELECT string_agg(quote_ident(a.attname) || ' ' || format_type(a.atttypid, a.atttypmod), ', ' ORDER BY a.attnum)
					FROM pg_attribute a WHERE a.attrelid = t.typrelid AND a.attnum > 0 AND NOT a.attisdropped), '')
				ELSE '' END
		FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
		WHERE `+userSchemas+` AND (t.typtype IN ('e', 'd', 'r')
			OR (t.typtype = 'c' AND (SELECT c.relkind FROM pg_class c WHERE c.oid = t.typrelid) = 'c'))
			AND `+notFromExtension("pg_type", "t.oid"), func(t *row) {
		object := &dbsync.Object{ID: kindType + ":" + dbsync.TableID(t.Schema, t.Name), Kind: kindType, Schema: t.Schema, Name: t.Name}
		switch t.Kind {
		case "e":
			object.Definition = "ENUM (" + strings.Join(t.Labels, ", ") + ")"
			object.Detail = t.Labels
		case "d":
			object.Definition = "DOMAIN " + t.Definition
		case "c":
			object.Definition = "(" + t.Definition + ")"
		default:
			object.Definition, object.Manual = "RANGE", "rangeType"
		}
		r.add(object, objectAddress{"pg_type", t.OID, 0}, objectAddress{"pg_type", t.ArrayOID, 0})
	})
}

const viewIdentifier = `(?:[a-z_][a-z0-9_$]*|"(?:[^"]|"")+")`

var (
	viewToken    = regexp.MustCompile(`'(?:[^']|'')*'|` + viewIdentifier + `\.?`)
	viewRelation = regexp.MustCompile(`(?s)^.?\s*FROM (?:ONLY )?(?:` + viewIdentifier + `\.)?(` + viewIdentifier + `)(?: (` + viewIdentifier + `))?(?:\s+(?:WHERE|GROUP BY|HAVING|LIMIT|WITH)\s.*)?\s*$`)
	viewComplex  = regexp.MustCompile(`\b(?:JOIN|UNION|INTERSECT|EXCEPT|ORDER BY|WINDOW)\b`)
)

// comparableView drops the table name in front of columns when a view reads
// one table only: servers before version 16 always write it, later ones do not.
// Anything less simple stays as it is, so that no difference gets lost.
func comparableView(definition string) string {
	blank := viewToken.ReplaceAllStringFunc(definition, func(token string) string {
		if token[0] == '\'' {
			return "''"
		}
		return token
	})
	from := strings.LastIndex(blank, " FROM ")
	if from < 0 || strings.Count(blank, "SELECT") != 1 || strings.Count(blank, " FROM ") != 1 || viewComplex.MatchString(blank) {
		return definition
	}
	relation := viewRelation.FindStringSubmatch(blank[from-1:])
	if relation == nil {
		return definition
	}
	qualifier := relation[1]
	if relation[2] != "" {
		qualifier = relation[2]
	}
	return viewToken.ReplaceAllStringFunc(definition, func(token string) string {
		if token == qualifier+"." {
			return ""
		}
		return token
	})
}

func (r *structureReader) relations(ctx context.Context) error {
	type row struct {
		OID, TypeOID, ArrayOID uint32
		Schema, Name, Kind     string
		Persistence            string
		Options                []string
		RowSecurity, Forced    bool
		Inherited, Populated   bool
		Definition             string
		Owner, Comment         string
		Grants                 []string
		HasACL                 bool
		Shape                  []string
	}
	return collect(ctx, r.conn, `
		SELECT c.oid, c.reltype, COALESCE((SELECT t.typarray FROM pg_type t WHERE t.oid = c.reltype), 0), n.nspname, c.relname, c.relkind::text,
			c.relpersistence::text, COALESCE((SELECT array_agg(o ORDER BY o) FROM unnest(c.reloptions) o), '{}'), c.relrowsecurity, c.relforcerowsecurity,
			(c.relispartition OR EXISTS (SELECT 1 FROM pg_inherits i WHERE c.oid IN (i.inhrelid, i.inhparent))), c.relispopulated,
			CASE WHEN c.relkind IN ('v', 'm') THEN pg_get_viewdef(c.oid) ELSE '' END,
			quote_ident(pg_get_userbyid(c.relowner)), COALESCE(quote_literal(obj_description(c.oid, 'pg_class')), ''),
			CASE WHEN c.relkind IN ('v', 'm') THEN COALESCE((SELECT array_agg(a.privilege_type || '|' || CASE a.grantee WHEN 0 THEN 'PUBLIC' ELSE quote_ident(pg_get_userbyid(a.grantee)) END || CASE WHEN a.is_grantable THEN ' WITH GRANT OPTION' ELSE '' END)
				FROM aclexplode(c.relacl) a), '{}') ELSE '{}' END, c.relacl IS NOT NULL,
			CASE WHEN c.relkind IN ('v', 'm') THEN COALESCE((SELECT array_agg(a.attname || ' ' || format_type(a.atttypid, a.atttypmod) || ' ' || a.attcollation ORDER BY a.attnum)
				FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped), '{}') ELSE '{}' END
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p', 'f', 'v', 'm') AND `+userSchemas+` AND `+notFromExtension("pg_class", "c.oid"), func(c *row) {
		object := &dbsync.Object{Schema: c.Schema, Name: c.Name}
		options := ""
		if len(c.Options) > 0 {
			options = " WITH (" + strings.Join(c.Options, ", ") + ")"
		}
		detail := &relationDetail{owner: c.Owner, comment: c.Comment, shape: c.Shape, populated: c.Populated}
		target := quoteName(c.Schema, c.Name)
		if c.HasACL {
			detail.grants = grantStatements("TABLE "+target, c.Grants)
		}
		switch c.Kind {
		case "v":
			object.Kind, object.Definition = kindView, options+" AS\n"+strings.TrimSuffix(c.Definition, ";")
			object.Comparable = comparableView(object.Definition)
		case "m":
			object.Kind, object.Definition = kindMatview, options+" AS\n"+strings.TrimSuffix(c.Definition, ";")
			object.Comparable = comparableView(object.Definition)
		default:
			detail.create, detail.options = "TABLE", options
			if c.Persistence == "u" {
				detail.create = "UNLOGGED TABLE"
			}
			object.Kind, object.Definition = kindTable, detail.create+options
			if c.RowSecurity {
				object.Definition += " ENABLE ROW LEVEL SECURITY"
				detail.rowLevel = append(detail.rowLevel, "ENABLE ROW LEVEL SECURITY")
			}
			if c.Forced {
				object.Definition += " FORCE ROW LEVEL SECURITY"
				detail.rowLevel = append(detail.rowLevel, "FORCE ROW LEVEL SECURITY")
			}
			switch {
			case c.Kind == "f":
				object.Manual = "foreignTable"
			case c.Kind == "p" || c.Inherited:
				object.Manual = "partitioned"
			}
		}
		object.Detail = detail
		object.ID = object.Kind + ":" + dbsync.TableID(c.Schema, c.Name)
		r.tables[c.OID] = object.ID
		r.add(object, objectAddress{"pg_class", c.OID, 0}, objectAddress{"pg_type", c.TypeOID, 0}, objectAddress{"pg_type", c.ArrayOID, 0})
	})
}

func grantStatements(target string, grants []string) []string {
	slices.Sort(grants)
	statements := make([]string, 0, len(grants)+1)
	statements = append(statements, "REVOKE ALL ON "+target+" FROM PUBLIC")
	for _, grant := range grants {
		privilege, grantee, _ := strings.Cut(grant, "|")
		statements = append(statements, "GRANT "+privilege+" ON "+target+" TO "+grantee)
	}
	return statements
}

func (r *structureReader) sequences(ctx context.Context) error {
	type row struct {
		OID                 uint32
		Schema, Name        string
		Options, Owned      string
		OwnerOID            uint32
		OwnerColumn         string
		Persistent, IsOwned bool
	}
	return collect(ctx, r.conn, `
		SELECT c.oid, n.nspname, c.relname,
			' AS ' || format_type(s.seqtypid, NULL) || ' INCREMENT BY ' || s.seqincrement || ' MINVALUE ' || s.seqmin || ' MAXVALUE ' || s.seqmax
				|| ' START WITH ' || s.seqstart || ' CACHE ' || s.seqcache || CASE WHEN s.seqcycle THEN ' CYCLE' ELSE ' NO CYCLE' END,
			COALESCE(quote_ident(tn.nspname) || '.' || quote_ident(t.relname) || '.' || quote_ident(a.attname), ''),
			COALESCE(t.oid, 0), COALESCE(a.attname, ''), c.relpersistence = 'p', t.oid IS NOT NULL
		FROM pg_sequence s JOIN pg_class c ON c.oid = s.seqrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_depend d ON d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.refclassid = 'pg_class'::regclass AND d.deptype = 'a' AND d.refobjsubid > 0
		LEFT JOIN pg_class t ON t.oid = d.refobjid LEFT JOIN pg_namespace tn ON tn.oid = t.relnamespace
		LEFT JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
		WHERE `+userSchemas+` AND `+notFromExtension("pg_class", "c.oid")+`
			AND NOT EXISTS (SELECT 1 FROM pg_depend i WHERE i.classid = 'pg_class'::regclass AND i.objid = c.oid AND i.deptype = 'i')`, func(s *row) {
		detail := sequenceDetail{create: s.Options, owned: s.Owned}
		definition := s.Options
		if s.IsOwned {
			definition += " OWNED BY " + s.Owned
			detail.column = columnID(r.tables[s.OwnerOID], s.OwnerColumn)
		}
		r.add(&dbsync.Object{ID: kindSequence + ":" + dbsync.TableID(s.Schema, s.Name), Kind: kindSequence, Schema: s.Schema, Name: s.Name,
			Definition: strings.TrimSpace(definition), Detail: detail}, objectAddress{"pg_class", s.OID, 0})
	})
}

func columnID(table, column string) string {
	_, name, _ := strings.Cut(table, ":")
	return kindColumn + ":" + name + ":" + column
}

func childID(kind, table, name string) string {
	_, parent, _ := strings.Cut(table, ":")
	return kind + ":" + parent + ":" + name
}

const routineAggregate = "AGGREGATE"

// aggregateOptions renders the options of CREATE AGGREGATE. Defaults are left
// out, except for FINALFUNC_MODIFY, whose default depends on the kind.
const aggregateOptions = `concat_ws(E',\n\t',
	'SFUNC = ' || g.aggtransfn::regproc, 'STYPE = ' || format_type(g.aggtranstype, NULL),
	'SSPACE = ' || NULLIF(g.aggtransspace, 0),
	'FINALFUNC = ' || NULLIF(g.aggfinalfn::oid, 0)::regproc, CASE WHEN g.aggfinalextra THEN 'FINALFUNC_EXTRA' END,
	CASE WHEN g.aggfinalfn::oid <> 0 THEN 'FINALFUNC_MODIFY = ' || CASE g.aggfinalmodify WHEN 'r' THEN 'READ_ONLY' WHEN 's' THEN 'SHAREABLE' ELSE 'READ_WRITE' END END,
	'COMBINEFUNC = ' || NULLIF(g.aggcombinefn::oid, 0)::regproc,
	'SERIALFUNC = ' || NULLIF(g.aggserialfn::oid, 0)::regproc, 'DESERIALFUNC = ' || NULLIF(g.aggdeserialfn::oid, 0)::regproc,
	'INITCOND = ' || quote_literal(g.agginitval),
	'MSFUNC = ' || NULLIF(g.aggmtransfn::oid, 0)::regproc, 'MINVFUNC = ' || NULLIF(g.aggminvtransfn::oid, 0)::regproc,
	'MSTYPE = ' || format_type(NULLIF(g.aggmtranstype, 0), NULL), 'MSSPACE = ' || NULLIF(g.aggmtransspace, 0),
	'MFINALFUNC = ' || NULLIF(g.aggmfinalfn::oid, 0)::regproc, CASE WHEN g.aggmfinalextra THEN 'MFINALFUNC_EXTRA' END,
	CASE WHEN g.aggmfinalfn::oid <> 0 THEN 'MFINALFUNC_MODIFY = ' || CASE g.aggmfinalmodify WHEN 'r' THEN 'READ_ONLY' WHEN 's' THEN 'SHAREABLE' ELSE 'READ_WRITE' END END,
	'MINITCOND = ' || quote_literal(g.aggminitval),
	(SELECT 'SORTOP = OPERATOR(' || quote_ident(sn.nspname) || '.' || o.oprname || ')' FROM pg_operator o JOIN pg_namespace sn ON sn.oid = o.oprnamespace WHERE o.oid = g.aggsortop),
	CASE p.proparallel WHEN 's' THEN 'PARALLEL = SAFE' WHEN 'r' THEN 'PARALLEL = RESTRICTED' END,
	CASE WHEN g.aggkind = 'h' THEN 'HYPOTHETICAL' END)`

func (r *structureReader) functions(ctx context.Context) error {
	type row struct {
		OID                        uint32
		Schema, Name, Arguments    string
		Definition, Shape          string
		Kind, Language             string
		Owner, Comment, Identifier string
		Signature                  string
		Grants                     []string
		HasACL                     bool
	}
	return collect(ctx, r.conn, `
		SELECT p.oid, n.nspname, p.proname, oidvectortypes(p.proargtypes),
			CASE WHEN p.prokind = 'a' THEN `+aggregateOptions+` ELSE pg_get_functiondef(p.oid) END,
			pg_get_function_arguments(p.oid) || ' -> ' || COALESCE(pg_get_function_result(p.oid), '') || COALESCE(' ' || g.aggkind::text || g.aggnumdirectargs, ''),
			p.prokind::text, l.lanname, quote_ident(pg_get_userbyid(p.proowner)), COALESCE(quote_literal(obj_description(p.oid, 'pg_proc')), ''),
			quote_ident(n.nspname) || '.' || quote_ident(p.proname) || '(' || CASE WHEN p.prokind = 'a' AND p.pronargs = 0 THEN '*' ELSE pg_get_function_identity_arguments(p.oid) END || ')',
			quote_ident(n.nspname) || '.' || quote_ident(p.proname) || '(' || oidvectortypes(p.proargtypes) || ')',
			COALESCE((SELECT array_agg(a.privilege_type || '|' || CASE a.grantee WHEN 0 THEN 'PUBLIC' ELSE quote_ident(pg_get_userbyid(a.grantee)) END || CASE WHEN a.is_grantable THEN ' WITH GRANT OPTION' ELSE '' END)
				FROM aclexplode(p.proacl) a), '{}'), p.proacl IS NOT NULL
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace JOIN pg_language l ON l.oid = p.prolang LEFT JOIN pg_aggregate g ON g.aggfnoid = p.oid
		WHERE `+userSchemas+` AND `+notFromExtension("pg_proc", "p.oid"), func(p *row) {
		object := &dbsync.Object{
			ID: kindFunction + ":" + dbsync.TableID(p.Schema, p.Name) + "(" + p.Arguments + ")", Kind: kindFunction,
			Schema: p.Schema, Name: p.Name + "(" + p.Arguments + ")", Definition: strings.TrimSpace(p.Definition),
		}
		routine, grantee := "FUNCTION", "FUNCTION "+p.Identifier
		switch {
		case p.Kind == "a":
			routine = routineAggregate
			object.Definition = routine + " " + p.Identifier + " (\n\t" + object.Definition + "\n)"
			// GRANT knows aggregates only as functions with plain argument types.
			grantee = "FUNCTION " + p.Signature
		case p.Language == "c" || p.Language == "internal":
			object.Manual = "nativeFunction"
		case p.Kind == "p":
			routine, grantee = "PROCEDURE", "PROCEDURE "+p.Identifier
		}
		detail := &relationDetail{owner: p.Owner, comment: p.Comment, shape: []string{p.Shape, p.Identifier}, routine: routine}
		if p.HasACL {
			detail.grants = grantStatements(grantee, p.Grants)
		}
		object.Detail = detail
		r.add(object, objectAddress{"pg_proc", p.OID, 0})
	})
}

func (r *structureReader) columns(ctx context.Context) error {
	type row struct {
		TableOID, DefaultOID      uint32
		Number                    int16
		Name, Type, Collation     string
		NotNull                   bool
		Default                   string
		Identity, GeneratedAlways string
	}
	return collect(ctx, r.conn, `
		SELECT c.oid, COALESCE(d.oid, 0), a.attnum, a.attname, format_type(a.atttypid, a.atttypmod),
			COALESCE((SELECT quote_ident(cn.nspname) || '.' || quote_ident(k.collname) FROM pg_collation k JOIN pg_namespace cn ON cn.oid = k.collnamespace
				WHERE k.oid = a.attcollation AND a.attcollation <> t.typcollation), ''),
			a.attnotnull, COALESCE(pg_get_expr(d.adbin, d.adrelid), ''), a.attidentity::text, a.attgenerated::text
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN pg_namespace n ON n.oid = c.relnamespace JOIN pg_type t ON t.oid = a.atttypid
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE c.relkind IN ('r', 'p', 'f') AND a.attnum > 0 AND NOT a.attisdropped AND `+userSchemas+` AND `+notFromExtension("pg_class", "c.oid")+`
		ORDER BY c.oid, a.attnum`, func(c *row) {
		table := r.structure.Objects[r.tables[c.TableOID]]
		if table == nil {
			return
		}
		detail := columnDetail{typeName: c.Type, collation: c.Collation, notNull: c.NotNull, defaultExpr: c.Default, generated: c.GeneratedAlways != "", identity: c.Identity, position: c.Number}
		r.add(&dbsync.Object{ID: columnID(table.ID, c.Name), Kind: kindColumn, Schema: table.Schema, Name: c.Name, Table: table.ID, TableName: table.Name,
			Definition: columnDefinition(detail, true), Detail: detail},
			objectAddress{"pg_class", c.TableOID, int32(c.Number)}, objectAddress{"pg_attrdef", c.DefaultOID, 0})
	})
}

func columnDefinition(c columnDetail, withDefault bool) string {
	definition := c.typeName
	if c.collation != "" {
		definition += " COLLATE " + c.collation
	}
	switch {
	case c.generated:
		definition += " GENERATED ALWAYS AS (" + c.defaultExpr + ") STORED"
	case c.identity == "a":
		definition += " GENERATED ALWAYS AS IDENTITY"
	case c.identity == "d":
		definition += " GENERATED BY DEFAULT AS IDENTITY"
	case c.defaultExpr != "" && withDefault:
		definition += " DEFAULT " + c.defaultExpr
	}
	if c.notNull {
		definition += " NOT NULL"
	}
	return definition
}

type childRow struct {
	OID, TableOID    uint32
	Name, Definition string
	Extra            string
}

func (r *structureReader) children(ctx context.Context, kind, class, query, manual string, detail func(*childRow) any) error {
	return collect(ctx, r.conn, query, func(c *childRow) {
		table := r.structure.Objects[r.tables[c.TableOID]]
		if table == nil {
			return
		}
		object := &dbsync.Object{ID: childID(kind, table.ID, c.Name), Kind: kind, Schema: table.Schema, Name: c.Name, Table: table.ID, TableName: table.Name,
			Definition: c.Definition, Manual: manual}
		if detail != nil {
			object.Detail = detail(c)
		}
		if c.Extra != "" && c.Extra != "O" {
			object.Definition += " [" + c.Extra + "]"
		}
		r.add(object, objectAddress{class, c.OID, 0})
	})
}

func (r *structureReader) constraints(ctx context.Context) error {
	return r.children(ctx, kindConstraint, "pg_constraint", `SELECT oid, conrelid, conname, pg_get_constraintdef(oid), '' FROM pg_constraint
		WHERE conrelid <> 0 AND contype IN ('p', 'u', 'f', 'c', 'x')`, "", nil)
}

func (r *structureReader) indexes(ctx context.Context) error {
	return r.children(ctx, kindIndex, "pg_class", `SELECT i.indexrelid, i.indrelid, c.relname, pg_get_indexdef(i.indexrelid), '' FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE i.indisvalid AND NOT EXISTS (SELECT 1 FROM pg_constraint k WHERE k.conindid = i.indexrelid AND k.contype IN ('p', 'u', 'x'))`, "", nil)
}

func (r *structureReader) triggers(ctx context.Context) error {
	return r.children(ctx, kindTrigger, "pg_trigger", `SELECT oid, tgrelid, tgname, pg_get_triggerdef(oid), tgenabled::text FROM pg_trigger WHERE NOT tgisinternal`, "", func(c *childRow) any {
		return triggerDetail{create: c.Definition, state: c.Extra}
	})
}

func (r *structureReader) policies(ctx context.Context) error {
	return r.children(ctx, kindPolicy, "pg_policy", `
		SELECT oid, polrelid, polname, CASE WHEN polpermissive THEN 'PERMISSIVE' ELSE 'RESTRICTIVE' END || ' ' || polcmd::text
			|| ' TO ' || COALESCE((SELECT string_agg(CASE x WHEN 0 THEN 'PUBLIC' ELSE pg_get_userbyid(x)::text END, ', ' ORDER BY x) FROM unnest(polroles) x), '')
			|| COALESCE(' USING (' || pg_get_expr(polqual, polrelid) || ')', '') || COALESCE(' WITH CHECK (' || pg_get_expr(polwithcheck, polrelid) || ')', ''), ''
		FROM pg_policy`, "policy", nil)
}

func (r *structureReader) rules(ctx context.Context) error {
	return r.children(ctx, kindRule, "pg_rewrite", `SELECT oid, ev_class, rulename, pg_get_ruledef(oid), '' FROM pg_rewrite WHERE rulename <> '_RETURN'`, "rule", nil)
}

// dependencies links the objects through pg_depend. View queries are recorded
// against the view's rewrite rule rather than the view.
func (r *structureReader) dependencies(ctx context.Context) error {
	type ruleRow struct{ OID, View uint32 }
	err := collect(ctx, r.conn, `SELECT oid, ev_class FROM pg_rewrite WHERE rulename = '_RETURN'`, func(row *ruleRow) {
		if view := r.tables[row.View]; view != "" {
			r.byAddress[objectAddress{"pg_rewrite", row.OID, 0}] = view
		}
	})
	if err != nil {
		return err
	}
	type constraintRow struct{ Index, Constraint uint32 }
	err = collect(ctx, r.conn, `SELECT conindid, oid FROM pg_constraint WHERE contype IN ('p', 'u', 'x')`, func(row *constraintRow) {
		if constraint := r.byAddress[objectAddress{"pg_constraint", row.Constraint, 0}]; constraint != "" {
			r.byAddress[objectAddress{"pg_class", row.Index, 0}] = constraint
		}
	})
	if err != nil {
		return err
	}
	type row struct {
		Class    string
		OID      uint32
		Sub      int32
		RefClass string
		RefOID   uint32
		RefSub   int32
	}
	return collect(ctx, r.conn, `SELECT classid::regclass::text, objid, objsubid, refclassid::regclass::text, refobjid, refobjsubid FROM pg_depend
		WHERE deptype IN ('n', 'a') AND objid >= 16384 AND refobjid >= 16384`, func(d *row) {
		from := r.structure.Objects[r.lookup(objectAddress{d.Class, d.OID, d.Sub})]
		to := r.lookup(objectAddress{d.RefClass, d.RefOID, d.RefSub})
		if from == nil || to == "" || to == from.ID || to == from.Table || slices.Contains(from.DependsOn, to) {
			return
		}
		// An owned sequence exists before its table; ownership is set later.
		if from.Kind == kindSequence && r.structure.Objects[to].Kind != kindSchema {
			return
		}
		from.DependsOn = append(from.DependsOn, to)
	})
}

func (r *structureReader) lookup(address objectAddress) string {
	if id := r.byAddress[address]; id != "" {
		return id
	}
	address.sub = 0
	return r.byAddress[address]
}
