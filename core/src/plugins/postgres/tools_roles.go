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
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/secure/precis"

	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
)

const scramIterations = 4096

// Roles lists the roles of the server without its built-in ones.
func (p *PostgresPlugin) Roles(ctx context.Context, config *engine.PluginConfig) ([]dbtools.Role, error) {
	roles := []dbtools.Role{}
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		return collect(ctx, tx, `
			SELECT r.rolname, r.rolcanlogin, r.rolsuper, r.rolcreatedb, r.rolcreaterole, r.rolreplication, r.rolconnlimit, CASE WHEN isfinite(r.rolvaliduntil) THEN r.rolvaliduntil END,
				COALESCE((SELECT array_agg(DISTINCT g.rolname::text) FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid WHERE m.member = r.oid), '{}'),
				COALESCE((SELECT array_agg(d.datname::text ORDER BY d.datname) FROM pg_database d WHERE d.datdba = r.oid AND NOT d.datistemplate), '{}'), r.rolname = current_user
			FROM pg_roles r WHERE r.rolname !~ '^pg_' ORDER BY r.rolcanlogin DESC, r.rolname`, func(r *dbtools.Role) {
			roles = append(roles, *r)
		})
	})
	return roles, err
}

// scramVerifier hashes a password the way the server stores it, so the
// password itself never reaches a statement or the server's log.
func scramVerifier(password string) (string, error) {
	prepared, err := precis.OpaqueString.String(password)
	if err != nil {
		prepared = password // the server and its clients fall back the same way
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, prepared, salt, scramIterations, sha256.Size)
	if err != nil {
		return "", err
	}
	sign := func(message string) []byte {
		mac := hmac.New(sha256.New, salted)
		mac.Write([]byte(message))
		return mac.Sum(nil)
	}
	stored := sha256.Sum256(sign("Client Key"))
	encode := base64.StdEncoding.EncodeToString
	return "SCRAM-SHA-256$" + strconv.Itoa(scramIterations) + ":" + encode(salt) + "$" + encode(stored[:]) + ":" + encode(sign("Server Key")), nil
}

type schemaOwners struct {
	Name   string
	Owners []string
}

// databaseSchemas lists the schemas of a database with the roles that create
// tables in them and that this login may act for.
func (p *PostgresPlugin) databaseSchemas(ctx context.Context, config *engine.PluginConfig, database string) ([]schemaOwners, error) {
	schemas := []schemaOwners{}
	err := p.readCatalog(ctx, config.ForDatabase(database), func(tx pgx.Tx) error {
		return collect(ctx, tx, `
			SELECT n.nspname, COALESCE((SELECT array_agg(DISTINCT o.rolname::text) FROM pg_roles o WHERE pg_has_role(o.oid, 'USAGE')
				AND (o.oid = n.nspowner OR o.rolname = current_user OR EXISTS (SELECT 1 FROM pg_class c WHERE c.relnamespace = n.oid AND c.relowner = o.oid)) AND o.rolname !~ '^pg_'), '{}')
			FROM pg_namespace n WHERE `+userSchemas+` AND `+notFromExtension("pg_namespace", "n.oid")+` ORDER BY n.nspname`, func(s *schemaOwners) {
			schemas = append(schemas, *s)
		})
	})
	return schemas, err
}

func (p *PostgresPlugin) planAccess(ctx context.Context, config *engine.PluginConfig, change *dbtools.RoleChange) ([]dbtools.RoleStatement, error) {
	role := quoteName("", change.Role)
	tables, sequences := "SELECT", "SELECT"
	switch change.Access {
	case dbtools.AccessRead:
	case dbtools.AccessWrite:
		tables, sequences = "SELECT, INSERT, UPDATE, DELETE", "USAGE, SELECT"
	default:
		if change.Action != dbtools.RoleRevoke {
			return nil, errors.New("choose what the role may do")
		}
	}
	statements := []dbtools.RoleStatement{}
	for _, database := range change.Databases {
		add := func(sql string) {
			statements = append(statements, dbtools.RoleStatement{Database: database, SQL: sql, Shown: sql})
		}
		schemas, err := p.databaseSchemas(ctx, config, database)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", database, err)
		}
		if change.Action != dbtools.RoleRevoke {
			add("GRANT CONNECT ON DATABASE " + quoteName("", database) + " TO " + role)
		}
		for _, schema := range schemas {
			in := " IN SCHEMA " + quoteName("", schema.Name)
			// Start from nothing, so choosing read takes earlier write access away.
			add("REVOKE ALL ON ALL TABLES" + in + " FROM " + role)
			add("REVOKE ALL ON ALL SEQUENCES" + in + " FROM " + role)
			if change.Action == dbtools.RoleRevoke {
				add("REVOKE ALL ON SCHEMA " + quoteName("", schema.Name) + " FROM " + role)
			} else {
				add("GRANT USAGE ON SCHEMA " + quoteName("", schema.Name) + " TO " + role)
				add("GRANT " + tables + " ON ALL TABLES" + in + " TO " + role)
				add("GRANT " + sequences + " ON ALL SEQUENCES" + in + " TO " + role)
			}
			for _, owner := range schema.Owners {
				if owner == change.Role {
					continue
				}
				future := "ALTER DEFAULT PRIVILEGES FOR ROLE " + quoteName("", owner) + in
				add(future + " REVOKE ALL ON TABLES FROM " + role)
				add(future + " REVOKE ALL ON SEQUENCES FROM " + role)
				if change.Action != dbtools.RoleRevoke {
					add(future + " GRANT " + tables + " ON TABLES TO " + role)
					add(future + " GRANT " + sequences + " ON SEQUENCES TO " + role)
				}
			}
		}
		if change.Action == dbtools.RoleRevoke {
			add("REVOKE ALL ON DATABASE " + quoteName("", database) + " FROM " + role)
		}
	}
	return statements, nil
}

// PlanRoleChange builds the statements of a change without running them.
func (p *PostgresPlugin) PlanRoleChange(ctx context.Context, config *engine.PluginConfig, change *dbtools.RoleChange) ([]dbtools.RoleStatement, error) {
	if change.Role == "" || len(change.Role) > 63 {
		return nil, errors.New("the role needs a name of at most 63 bytes")
	}
	role := quoteName("", change.Role)
	switch change.Action {
	case dbtools.RoleCreate, dbtools.RolePassword:
		if change.Password == "" {
			return nil, errors.New("the password is empty")
		}
		verifier, err := scramVerifier(change.Password)
		if err != nil {
			return nil, err
		}
		prefix := "ALTER ROLE " + role + " PASSWORD "
		if change.Action == dbtools.RoleCreate {
			prefix = "CREATE ROLE " + role + " LOGIN PASSWORD "
		}
		login := dbtools.RoleStatement{SQL: prefix + quoteLiteral(verifier), Shown: prefix + "'********'"}
		if change.Action == dbtools.RolePassword || len(change.Databases) == 0 {
			return []dbtools.RoleStatement{login}, nil
		}
		access, err := p.planAccess(ctx, config, change)
		return slices.Insert(access, 0, login), err
	case dbtools.RoleGrant, dbtools.RoleRevoke:
		if len(change.Databases) == 0 {
			return nil, errors.New("choose at least one database")
		}
		return p.planAccess(ctx, config, change)
	case dbtools.RoleDrop:
		return p.planDrop(ctx, config, change.Role)
	}
	return nil, fmt.Errorf("unknown role action %q", change.Action)
}

// planDrop hands everything the role owns to the current login. DROP OWNED then
// only removes privileges, because nothing is owned any more.
func (p *PostgresPlugin) planDrop(ctx context.Context, config *engine.PluginConfig, name string) ([]dbtools.RoleStatement, error) {
	var current string
	databases := []string{}
	err := p.readCatalog(ctx, config, func(tx pgx.Tx) error {
		var here string
		if err := tx.QueryRow(ctx, "SELECT current_user, current_database()").Scan(&current, &here); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT d.datname::text FROM pg_shdepend s JOIN pg_database d ON d.oid = s.dbid
			WHERE s.refclassid = 'pg_authid'::regclass AND s.refobjid = (SELECT oid FROM pg_roles WHERE rolname = $1) ORDER BY 1`, name)
		if err != nil {
			return err
		}
		if databases, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil { // bounded: databases of one server
			return err
		}
		if !slices.Contains(databases, here) {
			databases = append(databases, here) // privileges on databases are shared by all of them
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if name == current {
		return nil, errors.New("you are connected as this role")
	}
	role := quoteName("", name)
	statements := []dbtools.RoleStatement{}
	for _, database := range databases {
		for _, sql := range []string{"REASSIGN OWNED BY " + role + " TO " + quoteName("", current), "DROP OWNED BY " + role} {
			statements = append(statements, dbtools.RoleStatement{Database: database, SQL: sql, Shown: sql})
		}
	}
	drop := "DROP ROLE " + role
	return append(statements, dbtools.RoleStatement{SQL: drop, Shown: drop}), nil
}

// ApplyRoleChange runs consecutive statements of one database in a transaction.
func (p *PostgresPlugin) ApplyRoleChange(ctx context.Context, config *engine.PluginConfig, statements []dbtools.RoleStatement) ([]string, error) {
	warnings := []string{}
	for start := 0; start < len(statements); {
		database := statements[start].Database
		end := start
		for end < len(statements) && statements[end].Database == database {
			end++
		}
		target := config
		if database != "" {
			target = config.ForDatabase(database)
		}
		found, err := p.withWarnings(ctx, target, toolTimeout, func(conn *pgx.Conn) error {
			return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
				for _, statement := range statements[start:end] {
					if _, err := tx.Exec(ctx, statement.SQL); err != nil {
						return fmt.Errorf("%s: %w", statement.Shown, err)
					}
				}
				return nil
			})
		})
		if err != nil {
			if database != "" {
				err = fmt.Errorf("%s: %w", database, err)
			}
			if start > 0 {
				err = fmt.Errorf("%w (the earlier statements were applied)", err)
			}
			return warnings, err
		}
		for _, warning := range found {
			warnings = append(warnings, database+": "+warning)
		}
		start = end
	}
	return warnings, nil
}
