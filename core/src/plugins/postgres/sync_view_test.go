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

import "testing"

func TestComparableView(t *testing.T) {
	same := [][2]string{
		{" AS\n SELECT happy.name,\n    count(*) AS total\n   FROM public.happy\n  GROUP BY happy.name", " AS\n SELECT name,\n    count(*) AS total\n   FROM public.happy\n  GROUP BY name"},
		{" AS\n SELECT e.id\n   FROM employee e\n  WHERE (e.mood = 'e.x'::mood)", " AS\n SELECT id\n   FROM employee e\n  WHERE (mood = 'e.x'::mood)"},
		{" AS\n SELECT \"Odd t\".id\n   FROM \"Odd t\"", " AS\n SELECT id\n   FROM \"Odd t\""},
	}
	for _, pair := range same {
		if a, b := comparableView(pair[0]), comparableView(pair[1]); a != b {
			t.Errorf("must be the same:\n%s\n%s", a, b)
		}
	}
	different := [][2]string{
		{" AS\n SELECT a.id\n   FROM (a\n     JOIN b ON (true))", " AS\n SELECT b.id\n   FROM (a\n     JOIN b ON (true))"},
		{" AS\n SELECT a.id\n   FROM a,\n    b", " AS\n SELECT b.id\n   FROM a,\n    b"},
		{" AS\n SELECT a.n AS id\n   FROM a\n  ORDER BY a.id", " AS\n SELECT a.n AS id\n   FROM a\n  ORDER BY id"},
		{" AS\n SELECT 'a.x' AS v\n   FROM a", " AS\n SELECT 'x' AS v\n   FROM a"},
		{" AS\n SELECT id\n   FROM a", " AS\n SELECT id\n   FROM s.a"},
	}
	for _, pair := range different {
		if comparableView(pair[0]) == comparableView(pair[1]) {
			t.Errorf("must differ:\n%s\n%s", pair[0], pair[1])
		}
	}
}
