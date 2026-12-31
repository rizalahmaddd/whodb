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
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/clidey/whodb/core/src/dbtools"
	"github.com/clidey/whodb/core/src/engine"
	"github.com/clidey/whodb/core/src/sqlguard"
)

const (
	maxScriptRows = 100
	maxScriptCell = 2000
)

type scriptStatement struct {
	sql string
	// words are the first keywords in upper case.
	words []string
	// parameters is the highest number used as $1, $2, and so on.
	parameters int
	// copiesClient is set for COPY FROM STDIN and COPY TO STDOUT.
	copiesClient bool
}

var transactionWords = []string{"BEGIN", "START", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE", "PREPARE TRANSACTION"}

func (s *scriptStatement) controlsTransaction() bool {
	return len(s.words) > 0 && (slices.Contains(transactionWords, s.words[0]) || slices.Contains(transactionWords, strings.Join(s.words[:min(2, len(s.words))], " ")))
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 0x80 || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

var dollarTag = regexp.MustCompile(`^\$([A-Za-z_\x80-\xff][A-Za-z0-9_\x80-\xff]*)?\$`)

// scriptStatements splits SQL the way the server reads it. A mistake here ends
// in an error, because each part is sent through the extended protocol, which
// takes one statement only.
func scriptStatements(script string) []scriptStatement {
	statements := []scriptStatement{}
	var current scriptStatement
	start, atomic, parentheses, previous := 0, 0, 0, ""
	finish := func(end int) {
		if len(current.words) > 0 || strings.TrimSpace(current.sql) != "" {
			current.sql = strings.TrimSpace(script[start:end])
			statements = append(statements, current)
		}
		current, atomic, parentheses, previous = scriptStatement{}, 0, 0, ""
	}
	for i := 0; i < len(script); {
		rest := script[i:]
		switch c := script[i]; {
		case strings.HasPrefix(rest, "--"):
			if end := strings.IndexByte(rest, '\n'); end >= 0 {
				i += end
			} else {
				i = len(script)
			}
		case strings.HasPrefix(rest, "/*"):
			depth := 0
			for i < len(script) {
				switch {
				case strings.HasPrefix(script[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(script[i:], "*/"):
					depth--
					i += 2
				default:
					i++
				}
				if depth == 0 {
					break
				}
			}
		case c == '\'' || c == '"':
			escapes := c == '\'' && strings.EqualFold(previous, "E") && i > 0 && isWordByte(script[i-1])
			for i++; i < len(script); i++ {
				if escapes && script[i] == '\\' {
					i++
				} else if script[i] == c {
					if !strings.HasPrefix(script[i+1:], string(c)) {
						break
					}
					i++
				}
			}
			i++
			current.sql = "?"
			previous = ""
		case c == '$' && dollarTag.MatchString(rest):
			tag := dollarTag.FindString(rest)
			if end := strings.Index(rest[len(tag):], tag); end >= 0 {
				i += len(tag) + end + len(tag)
			} else {
				i = len(script)
			}
			previous = ""
		case c == '$' && len(rest) > 1 && rest[1] >= '0' && rest[1] <= '9':
			end := i + 1
			for end < len(script) && script[end] >= '0' && script[end] <= '9' {
				end++
			}
			number, _ := strconv.Atoi(script[i+1 : end])
			current.parameters = max(current.parameters, number)
			i = end
		case isWordByte(c):
			end := i
			for end < len(script) && (isWordByte(script[end]) || script[end] == '$') {
				end++
			}
			word := strings.ToUpper(script[i:end])
			switch {
			case word == "ATOMIC" && previous == "BEGIN" && len(current.words) > 0 && current.words[0] == "CREATE", atomic > 0 && word == "CASE":
				atomic++
			case atomic > 0 && word == "END":
				atomic--
			}
			if len(current.words) < 4 {
				current.words = append(current.words, word)
			}
			if current.words[0] == "COPY" && (word == "STDIN" || word == "STDOUT") {
				current.copiesClient = true
			}
			previous = word
			i = end
		case c == ';' && atomic == 0 && parentheses == 0:
			finish(i)
			i++
			start = i
		default:
			if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
				previous = ""
				current.sql = "?"
			}
			switch c { // the actions of CREATE RULE are separated inside of them
			case '(':
				parentheses++
			case ')':
				parentheses = max(0, parentheses-1)
			}
			i++
		}
	}
	finish(len(script))
	return statements
}

// RunScript runs every statement of a script on one connection.
func (p *PostgresPlugin) RunScript(ctx context.Context, config *engine.PluginConfig, script string, mode dbtools.ScriptMode) ([]dbtools.ScriptResult, error) {
	statements := scriptStatements(script)
	if len(statements) == 0 {
		return nil, errors.New("the script is empty")
	}
	for i := range statements {
		switch {
		case mode == dbtools.ScriptReadOnly && !sqlguard.IsPlainRead(statements[i].sql):
			return nil, fmt.Errorf("statement %d is not a read, and the connection is locked as read-only", i+1)
		case statements[i].controlsTransaction():
			return nil, fmt.Errorf("statement %d controls the transaction; remove it, the tool does that itself", i+1)
		case statements[i].copiesClient:
			return nil, fmt.Errorf("statement %d copies from or to a client, which a script cannot do here", i+1)
		}
	}
	results := []dbtools.ScriptResult{}
	err := p.withTools(ctx, config, 0, func(conn *pgx.Conn) error {
		run := func() error {
			for i := range statements {
				result, err := runStatement(ctx, conn.PgConn(), statements[i].sql)
				if err != nil {
					return fmt.Errorf("statement %d: %w", i+1, err)
				}
				results = append(results, *result)
			}
			return nil
		}
		options := pgx.TxOptions{}
		switch mode {
		case dbtools.ScriptSeparate:
			return run()
		case dbtools.ScriptTransaction, dbtools.ScriptDryRun:
		case dbtools.ScriptReadOnly:
			options.AccessMode = pgx.ReadOnly
		default:
			return fmt.Errorf("unknown script mode %q", mode)
		}
		tx, err := conn.BeginTx(ctx, options)
		if err != nil {
			return err
		}
		err = run()
		if err == nil && mode == dbtools.ScriptDryRun {
			// Deferred constraints would otherwise only fail in the real run.
			_, err = tx.Exec(ctx, "SET CONSTRAINTS ALL IMMEDIATE")
		}
		if err != nil || mode != dbtools.ScriptTransaction {
			return errors.Join(err, tx.Rollback(context.WithoutCancel(ctx)))
		}
		return tx.Commit(ctx)
	})
	return results, err
}

func runStatement(ctx context.Context, conn *pgconn.PgConn, sql string) (*dbtools.ScriptResult, error) {
	reader := conn.ExecParams(ctx, sql, nil, nil, nil, nil)
	result := &dbtools.ScriptResult{Columns: []string{}, Rows: [][]*string{}}
	for _, field := range reader.FieldDescriptions() {
		result.Columns = append(result.Columns, field.Name)
	}
	for reader.NextRow() {
		if len(result.Rows) == maxScriptRows {
			result.Truncated = true
			continue
		}
		row := make([]*string, len(reader.Values()))
		for i, value := range reader.Values() {
			if value == nil {
				continue
			}
			text := string(value[:min(len(value), maxScriptCell)])
			if len(value) > maxScriptCell {
				text = strings.ToValidUTF8(text, "") + "…"
			}
			row[i] = &text
		}
		result.Rows = append(result.Rows, row)
	}
	tag, err := reader.Close()
	result.Command = tag.String()
	return result, err
}
