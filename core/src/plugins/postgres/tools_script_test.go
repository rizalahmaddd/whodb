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
	"slices"
	"strings"
	"testing"
)

func TestScriptStatements(t *testing.T) {
	script := `
		-- a comment; with a semicolon
		SELECT ';', E'it\'s; here', "odd;name", $$ body; $$, $tag$ $$; $tag$ /* outer; /* inner; */ still; */;
		CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT CASE WHEN true THEN 1 END; SELECT 2; END;
		;
		SELECT 'back\';
		commit ;
		SELECT $12, $3
	`
	statements := scriptStatements(script)
	got := make([]string, 0, len(statements))
	for i := range statements {
		got = append(got, strings.Join(statements[i].words[:1], " "))
	}
	if !slices.Equal(got, []string{"SELECT", "CREATE", "SELECT", "COMMIT", "SELECT"}) {
		t.Fatalf("unexpected statements %q: %+v", got, statements)
	}
	if !statements[3].controlsTransaction() || statements[1].controlsTransaction() || statements[4].parameters != 12 || statements[0].parameters != 0 {
		t.Fatalf("unexpected details: %+v", statements)
	}
	if len(scriptStatements(" -- nothing\n ; ")) != 0 {
		t.Fatal("a script without statements has none")
	}
	for script, controls := range map[string]bool{"PREPARE TRANSACTION 'x'": true, "PREPARE p AS SELECT 1": false, "/* x */ RollBack": true, "SET x = 1": false} {
		if statements := scriptStatements(script); statements[0].controlsTransaction() != controls {
			t.Fatalf("%s: expected %v", script, controls)
		}
	}
	if !scriptStatements("COPY t FROM STDIN")[0].copiesClient || !scriptStatements("COPY (SELECT a, b, c, d FROM t) TO STDOUT")[0].copiesClient {
		t.Fatal("client copies must be recognized")
	}
}

func TestScriptStatementsKeepsRulesAndEscapesTogether(t *testing.T) {
	for script, want := range map[string]int{
		`SELECT E'it''s \'; still'; SELECT 2; SELECT 3`:                                    3,
		`CREATE RULE r AS ON INSERT TO t DO ALSO (DELETE FROM a; DELETE FROM b); SELECT 2`: 2,
		`SELECT ');'; SELECT (1)`:                                                          2,
	} {
		if got := scriptStatements(script); len(got) != want {
			t.Errorf("%s: got %d statements, want %d", script, len(got), want)
		}
	}
}
