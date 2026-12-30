/*
 * Copyright 2025 Clidey, Inc.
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
	"gorm.io/gorm"

	"github.com/clidey/whodb/core/src/engine"
	"github.com/clidey/whodb/core/src/log"
)

func (p *PostgresPlugin) GetPrimaryKeyColQuery() string {
	return `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		JOIN pg_class c ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = ? AND c.relname = ? AND i.indisprimary;
	`
}

// GetPageOrderBy orders pages by the primary key. Without it an edited row
// moves to the end, and pages can repeat or miss rows. Databases built on this
// plugin keep their own order, because some hash their keys.
func (p *PostgresPlugin) GetPageOrderBy(db *gorm.DB, schema string, storageUnit string) string {
	if p.Type != engine.DatabaseType_Postgres {
		return ""
	}
	var columns []string
	// The columns must be in index order, otherwise every page sorts the whole table.
	err := db.Raw(`SELECT a.attname::text FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		CROSS JOIN unnest(i.indkey::int2[]) WITH ORDINALITY k(attnum, position)
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
		WHERE n.nspname = ? AND c.relname = ? AND i.indisprimary AND k.position <= i.indnkeyatts
		ORDER BY k.position`, schema, storageUnit).Scan(&columns).Error
	if err != nil {
		log.WithError(err).Warn("Failed to read the primary key for the row order")
		return ""
	}
	return columnList(columns, "")
}
