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

package tasks

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/clidey/whodb/core/src/crypto"
)

const (
	storeFileName  = "whodb-tools.db"
	backupDirName  = "backups"
	partialSuffix  = ".part"
	keepTasks      = 30 * 24 * time.Hour
	maxListedTasks = 50
)

type taskRow struct {
	ID        string `gorm:"primaryKey"`
	Kind      Kind   `gorm:"index"`
	Status    Status
	Payload   []byte
	Error     []byte
	CreatedAt time.Time `gorm:"index"`
	UpdatedAt time.Time
}

type stepRow struct {
	TaskID  string `gorm:"primaryKey"`
	Ordinal int    `gorm:"primaryKey;autoIncrement:false"`
	Payload []byte
}

type backupRow struct {
	ID         string `gorm:"primaryKey"`
	ScheduleID string `gorm:"index"`
	Payload    []byte
	CreatedAt  time.Time `gorm:"index"`
}

type scheduleRow struct {
	ID        string `gorm:"primaryKey"`
	Enabled   bool
	NextRunAt time.Time
	Payload   []byte
	CreatedAt time.Time
}

// ownerRow names a login that a task, backup, or schedule needs. Only sessions
// holding all of them see it.
type ownerRow struct {
	OwnerID string `gorm:"primaryKey"`
	Access  string `gorm:"primaryKey"`
}

func (taskRow) TableName() string     { return "tool_tasks" }
func (stepRow) TableName() string     { return "tool_steps" }
func (backupRow) TableName() string   { return "tool_backups" }
func (scheduleRow) TableName() string { return "tool_schedules" }
func (ownerRow) TableName() string    { return "tool_owners" }

// store encrypts payloads: they hold scripts, search results, and logins.
type store struct {
	db      *gorm.DB
	key     string
	backups string
}

func openStore(dataDir, encryptionKey string) (*store, error) {
	backups := filepath.Join(dataDir, backupDirName)
	if err := os.MkdirAll(backups, 0o700); err != nil {
		return nil, fmt.Errorf("tools store: %w", err)
	}
	dsn := "file:" + filepath.Join(dataDir, storeFileName) + "?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("tools store: open: %w", err)
	}
	if err := db.AutoMigrate(&taskRow{}, &stepRow{}, &backupRow{}, &scheduleRow{}, &ownerRow{}); err != nil {
		return nil, fmt.Errorf("tools store: migrate: %w", err)
	}
	s := &store{db: db, key: encryptionKey, backups: backups}
	if err := errors.Join(s.interruptTasks(), s.deleteOldTasks(), s.deletePartialFiles()); err != nil {
		s.close()
		return nil, fmt.Errorf("tools store: %w", err)
	}
	return s, nil
}

func (s *store) close() {
	if db, err := s.db.DB(); err == nil {
		_ = db.Close()
	}
}

// interruptTasks marks what a restart cut short.
func (s *store) interruptTasks() error {
	var rows []taskRow // bounded: tasks that ran when the server stopped
	if err := s.db.Where("status = ?", StatusRunning).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		if err := s.db.Model(&rows[i]).Update("status", StatusStopped).Error; err != nil {
			return err
		}
		_, steps, err := s.task(rows[i].ID)
		if err != nil {
			continue // the encryption key was replaced
		}
		for ordinal := range steps {
			if steps[ordinal].State != StateRunning {
				continue
			}
			steps[ordinal].State = StateStopped
			if err := s.saveStep(rows[i].ID, ordinal, &steps[ordinal]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *store) deleteOldTasks() error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		old := tx.Model(&taskRow{}).Select("id").Where("updated_at < ? AND status <> ?", time.Now().Add(-keepTasks), StatusRunning)
		for _, deletion := range []*gorm.DB{tx.Where("task_id IN (?)", old).Delete(&stepRow{}), tx.Where("owner_id IN (?)", old).Delete(&ownerRow{}), tx.Where("id IN (?)", old).Delete(&taskRow{})} {
			if deletion.Error != nil {
				return deletion.Error
			}
		}
		return nil
	})
}

func (s *store) deletePartialFiles() error {
	files, err := os.ReadDir(s.backups)
	if err != nil {
		return err
	}
	for _, file := range files {
		if strings.HasSuffix(file.Name(), partialSuffix) {
			err = errors.Join(err, os.Remove(filepath.Join(s.backups, file.Name())))
		}
	}
	return err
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

// owned limits a query to what the given logins cover completely.
func (s *store) owned(access []string) *gorm.DB {
	return s.db.Where("id IN (SELECT owner_id FROM tool_owners) AND id NOT IN (SELECT owner_id FROM tool_owners WHERE access NOT IN ?)", access)
}

func (s *store) visible(id string, access []string) bool {
	var foreign, all int64
	err := s.db.Model(&ownerRow{}).Where("owner_id = ?", id).Count(&all).Error
	if err == nil {
		err = s.db.Model(&ownerRow{}).Where("owner_id = ? AND access NOT IN ?", id, access).Count(&foreign).Error
	}
	return err == nil && all > 0 && foreign == 0
}

func setOwners(tx *gorm.DB, id string, logins []LoginInfo) error {
	if err := tx.Where("owner_id = ?", id).Delete(&ownerRow{}).Error; err != nil {
		return err
	}
	for i := range logins {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ownerRow{OwnerID: id, Access: logins[i].Access}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *store) createTask(id string, spec *Spec) error {
	sealed, err := s.seal(spec)
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&taskRow{ID: id, Kind: spec.Kind, Status: StatusStopped, Payload: sealed}).Error; err != nil {
			return err
		}
		if err := setOwners(tx, id, spec.Logins); err != nil {
			return err
		}
		return s.createSteps(tx, id, spec.Items)
	})
}

func (s *store) createSteps(tx *gorm.DB, id string, items []Item) error {
	for ordinal, item := range items {
		sealed, err := s.seal(&Step{Item: item, State: StatePending})
		if err != nil {
			return err
		}
		if err := tx.Create(&stepRow{TaskID: id, Ordinal: ordinal, Payload: sealed}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *store) task(id string) (*Task, []Step, error) {
	var row taskRow
	if err := s.db.Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	task, err := s.toTask(&row)
	if err != nil {
		return nil, nil, err
	}
	var rows []stepRow // bounded: databases of one task
	if err := s.db.Where("task_id = ?", id).Order("ordinal").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	task.Steps = make([]Step, len(rows))
	for i := range rows {
		if err := s.open(rows[i].Payload, &task.Steps[i]); err != nil {
			return nil, nil, err
		}
	}
	return task, task.Steps, nil
}

func (s *store) toTask(row *taskRow) (*Task, error) {
	task := &Task{ID: row.ID, Status: row.Status, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
	if len(row.Error) > 0 {
		_ = s.open(row.Error, &task.Error)
	}
	return task, s.open(row.Payload, &task.Spec)
}

func (s *store) saveStep(taskID string, ordinal int, step *Step) error {
	sealed, err := s.seal(step)
	if err != nil {
		return err
	}
	return s.db.Model(&stepRow{}).Where("task_id = ? AND ordinal = ?", taskID, ordinal).Update("payload", sealed).Error
}

func (s *store) finishTask(id string, status Status, failure error) error {
	return s.db.Model(&taskRow{}).Where("id = ?", id).Updates(map[string]any{"status": status, "error": s.sealError(failure)}).Error
}

func (s *store) deleteTask(id string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		for _, deletion := range []*gorm.DB{tx.Where("task_id = ?", id).Delete(&stepRow{}), tx.Where("owner_id = ?", id).Delete(&ownerRow{}), tx.Where("id = ?", id).Delete(&taskRow{})} {
			if deletion.Error != nil {
				return deletion.Error
			}
		}
		return nil
	})
}

func (s *store) backupPath(id string) string { return filepath.Join(s.backups, id) }

func (s *store) toBackup(row *backupRow) (*Backup, error) {
	backup := &Backup{}
	err := s.open(row.Payload, backup)
	backup.ID, backup.ScheduleID, backup.CreatedAt = row.ID, row.ScheduleID, row.CreatedAt
	return backup, err
}

// addBackup makes a finished partial file available.
func (s *store) addBackup(backup *Backup) error {
	sealed, err := s.seal(backup)
	if err != nil {
		return err
	}
	path := s.backupPath(backup.ID)
	if err := os.Rename(path+partialSuffix, path); err != nil {
		return err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		row := &backupRow{ID: backup.ID, ScheduleID: backup.ScheduleID, Payload: sealed}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		backup.CreatedAt = row.CreatedAt
		return setOwners(tx, backup.ID, []LoginInfo{backup.Login})
	})
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func (s *store) deleteBackup(id string) error {
	if err := os.Remove(s.backupPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("owner_id = ?", id).Delete(&ownerRow{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&backupRow{}).Error
	})
}
