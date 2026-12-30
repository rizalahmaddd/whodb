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
// Package jobs runs database syncs in the background and keeps their progress,
// so a stopped or interrupted sync can continue where it left off.
package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/clidey/whodb/core/src/crypto"
	"github.com/clidey/whodb/core/src/dbsync"
)

const (
	storeFileName = "whodb-sync.db"
	keepJobs      = 30 * 24 * time.Hour
)

// ErrNotFound is returned for jobs and profiles that do not exist or that the
// caller holds no matching connections for.
var ErrNotFound = errors.New("sync not found")

// Status is the state of a job.
type Status string

// The states of a job. Ready means compared and waiting for a decision.
const (
	StatusRunning Status = "RUNNING"
	StatusReady   Status = "READY"
	StatusStopped Status = "STOPPED"
	StatusFailed  Status = "FAILED"
	StatusDone    Status = "DONE"
)

// Stage is the part of the work a job is at.
type Stage string

// The stages of a job, in order.
const (
	StageStructure Stage = "STRUCTURE"
	StageCompare   Stage = "COMPARE"
	StageWrite     Stage = "WRITE"
	StageDelete    Stage = "DELETE"
	StageFinish    Stage = "FINISH"
)

const (
	statePending = "pending"
	stateDone    = "done"
	stateSkipped = "skipped"
	stateFailed  = "failed"
)

type jobRow struct {
	ID           string `gorm:"primaryKey"`
	SourceAccess string `gorm:"index:idx_job_access"`
	TargetAccess string `gorm:"index:idx_job_access"`
	Status       Status
	Stage        Stage
	Payload      []byte
	Error        []byte
	CreatedAt    time.Time `gorm:"index"`
	UpdatedAt    time.Time
}

type tableRow struct {
	JobID   string `gorm:"primaryKey"`
	Ordinal int    `gorm:"primaryKey;autoIncrement:false"`
	// State is pending until the table has been compared.
	State   string
	Payload []byte
	Error   []byte
	Counts
}

// Counts is the progress of one table in rows.
type Counts struct {
	Compared   int64
	ToInsert   int64
	ToUpdate   int64
	Extra      int64
	Inserted   int64
	Updated    int64
	Deleted    int64
	Skipped    int64
	TargetRows int64
}

type chunkRow struct {
	ID      int64  `gorm:"primaryKey"`
	JobID   string `gorm:"index:idx_chunk_table"`
	Ordinal int    `gorm:"index:idx_chunk_table"`
	Payload []byte
	Inserts int64
	Updates int64
	Extra   int64
	// WriteState covers inserted and updated rows, DeleteState deleted ones.
	WriteState  string
	DeleteState string
}

type profileRow struct {
	ID           string `gorm:"primaryKey"`
	SourceAccess string `gorm:"index:idx_profile_access"`
	TargetAccess string `gorm:"index:idx_profile_access"`
	Payload      []byte
	CreatedAt    time.Time
}

func (jobRow) TableName() string     { return "sync_jobs" }
func (tableRow) TableName() string   { return "sync_tables" }
func (chunkRow) TableName() string   { return "sync_chunks" }
func (profileRow) TableName() string { return "sync_profiles" }

// chunk is a range whose rows differed when it was compared.
type chunk struct {
	Range  dbsync.Range    `json:"range"`
	Target dbsync.Checksum `json:"target"`
	// Extra covers only the rows missing from the source, so writing the other
	// rows first does not invalidate the approved deletes.
	Extra dbsync.Checksum `json:"extra"`
}

// store keeps payloads encrypted: key values and filters are user data.
type store struct {
	db  *gorm.DB
	key string
}

func openStore(dataDir, encryptionKey string) (*store, error) {
	dsn := "file:" + filepath.Join(dataDir, storeFileName) + "?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("sync store: open: %w", err)
	}
	if err := db.AutoMigrate(&jobRow{}, &tableRow{}, &chunkRow{}, &profileRow{}); err != nil {
		return nil, fmt.Errorf("sync store: migrate: %w", err)
	}
	s := &store{db: db, key: encryptionKey}
	// No job survives a restart, so whatever claims to run was interrupted.
	if err := db.Model(&jobRow{}).Where("status = ?", StatusRunning).Update("status", StatusStopped).Error; err != nil {
		return nil, err
	}
	return s, s.deleteOldJobs()
}

func (s *store) close() {
	if db, err := s.db.DB(); err == nil {
		_ = db.Close()
	}
}

func (s *store) deleteOldJobs() error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("updated_at < ? AND status <> ?", time.Now().Add(-keepJobs), StatusRunning).Delete(&jobRow{}).Error; err != nil {
			return err
		}
		for _, model := range []any{&tableRow{}, &chunkRow{}} {
			if err := tx.Where("job_id NOT IN (SELECT id FROM sync_jobs)").Delete(model).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *store) seal(value any) ([]byte, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return crypto.Encrypt(s.key, string(plain))
}

func (s *store) open(sealed []byte, value any) error {
	plain, err := crypto.Decrypt(s.key, sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(plain), value)
}

func (s *store) sealError(err error) []byte {
	if err == nil {
		return nil
	}
	sealed, sealErr := s.seal(err.Error())
	if sealErr != nil {
		return nil
	}
	return sealed
}

func (s *store) openError(sealed []byte) string {
	var message string
	if len(sealed) > 0 {
		_ = s.open(sealed, &message)
	}
	return message
}

func (s *store) createJob(row *jobRow, payload *jobPayload) error {
	sealed, err := s.seal(payload)
	if err != nil {
		return err
	}
	row.Payload = sealed
	return s.db.Create(row).Error
}

func (s *store) job(id string) (*jobRow, *jobPayload, error) {
	var row jobRow
	if err := s.db.Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	payload := &jobPayload{}
	return &row, payload, s.open(row.Payload, payload)
}

func (s *store) savePayload(id string, payload *jobPayload) error {
	sealed, err := s.seal(payload)
	if err != nil {
		return err
	}
	return s.updateJob(id, map[string]any{"payload": sealed})
}

func (s *store) updateJob(id string, values map[string]any) error {
	return s.db.Model(&jobRow{}).Where("id = ?", id).Updates(values).Error
}

func (s *store) deleteJob(id string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		for _, model := range []any{&tableRow{}, &chunkRow{}} {
			if err := tx.Where("job_id = ?", id).Delete(model).Error; err != nil {
				return err
			}
		}
		return tx.Where("id = ?", id).Delete(&jobRow{}).Error
	})
}

func (s *store) tables(jobID string) ([]*tableState, error) {
	var rows []tableRow // bounded: tables of one database
	if err := s.db.Where("job_id = ?", jobID).Order("ordinal").Find(&rows).Error; err != nil {
		return nil, err
	}
	tables := make([]*tableState, len(rows))
	for i := range rows {
		tables[i] = &tableState{row: rows[i], plan: &tablePlan{}}
		if err := s.open(rows[i].Payload, tables[i].plan); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

// replaceTables starts a comparison from scratch.
func (s *store) replaceTables(jobID string, plans []*tablePlan) ([]*tableState, error) {
	tables := make([]*tableState, len(plans))
	err := s.db.Transaction(func(tx *gorm.DB) error {
		for _, model := range []any{&tableRow{}, &chunkRow{}} {
			if err := tx.Where("job_id = ?", jobID).Delete(model).Error; err != nil {
				return err
			}
		}
		for i, plan := range plans {
			sealed, err := s.seal(plan)
			if err != nil {
				return err
			}
			tables[i] = &tableState{plan: plan, row: tableRow{JobID: jobID, Ordinal: i, State: statePending, Payload: sealed}}
			if err := tx.Create(&tables[i].row).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return tables, err
}

func (s *store) saveTable(tx *gorm.DB, table *tableState) error {
	sealed, err := s.seal(table.plan)
	if err != nil {
		return err
	}
	table.row.Payload = sealed
	// Save would insert the first table again, taking ordinal 0 for a missing key.
	return tx.Model(&tableRow{}).Where("job_id = ? AND ordinal = ?", table.row.JobID, table.row.Ordinal).Select("*").Updates(&table.row).Error
}

// recordCompared stores a differing chunk together with the cursor behind it.
func (s *store) recordCompared(table *tableState, found *chunk, inserts, updates, extra int64) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if found != nil {
			sealed, err := s.seal(found)
			if err != nil {
				return err
			}
			row := chunkRow{JobID: table.row.JobID, Ordinal: table.row.Ordinal, Payload: sealed, Inserts: inserts, Updates: updates, Extra: extra, WriteState: statePending, DeleteState: statePending}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return s.saveTable(tx, table)
	})
}

func (s *store) chunks(jobID string, ordinal int, condition string, afterID int64, limit int) ([]chunkRow, error) {
	var rows []chunkRow
	err := s.db.Where("job_id = ? AND ordinal = ? AND id > ?", jobID, ordinal, afterID).Where(condition).Order("id").Limit(limit).Find(&rows).Error
	return rows, err
}

// recordChunk stores the outcome of a chunk and the table's counts together.
func (s *store) recordChunk(table *tableState, id int64, column, state string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&chunkRow{}).Where("id = ?", id).Update(column, state).Error; err != nil {
			return err
		}
		return s.saveTable(tx, table)
	})
}
