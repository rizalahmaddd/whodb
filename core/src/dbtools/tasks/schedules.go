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
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the container image has no time zone files

	"gorm.io/gorm"

	"github.com/clidey/whodb/core/src/log"
	"github.com/clidey/whodb/core/src/source"
)

const (
	scheduleTick = 15 * time.Second
	cleanupEvery = 24 * time.Hour
)

// Unit is how often a schedule repeats.
type Unit string

// The units of a cadence.
const (
	UnitHours Unit = "HOURS"
	UnitDay   Unit = "DAY"
	UnitWeek  Unit = "WEEK"
)

// Cadence says when a schedule runs. Clock and Weekday are in Zone.
type Cadence struct {
	Unit    Unit   `json:"unit"`
	Every   int    `json:"every,omitempty"` // hours
	Clock   string `json:"clock,omitempty"` // 15:04
	Weekday int    `json:"weekday,omitempty"`
	Zone    string `json:"zone,omitempty"`
}

// Next returns the first run after now.
func (c *Cadence) Next(now time.Time) (time.Time, error) {
	if c.Unit == UnitHours {
		if c.Every < 1 || c.Every > 24*7 {
			return time.Time{}, errors.New("choose between 1 and 168 hours")
		}
		return now.Add(time.Duration(c.Every) * time.Hour), nil
	}
	clock, err := time.Parse("15:04", c.Clock)
	if err != nil {
		return time.Time{}, errors.New("enter a time such as 02:30")
	}
	zone, err := time.LoadLocation(c.Zone)
	if err != nil {
		return time.Time{}, errors.New("unknown time zone")
	}
	if c.Unit != UnitDay && c.Unit != UnitWeek || c.Weekday < 0 || c.Weekday > 6 {
		return time.Time{}, errors.New("choose how often it runs")
	}
	local := now.In(zone)
	for day := range 8 {
		next := time.Date(local.Year(), local.Month(), local.Day()+day, clock.Hour(), clock.Minute(), 0, 0, zone)
		if next.After(now) && (c.Unit == UnitDay || int(next.Weekday()) == c.Weekday) {
			return next, nil
		}
	}
	return time.Time{}, errors.New("no run is due within a week")
}

// following returns the first run after now on the grid that planned lies on, so
// that starting a little late does not add up over the days.
func (c *Cadence) following(planned, now time.Time) (time.Time, error) {
	next, err := c.Next(now)
	if err != nil || c.Unit != UnitHours {
		return next, err
	}
	every := time.Duration(c.Every) * time.Hour
	return planned.Add(now.Sub(planned).Truncate(every) + every), nil
}

// Schedule starts a task again and again.
type Schedule struct {
	ID      string    `json:"-"`
	Name    string    `json:"name"`
	Spec    Spec      `json:"spec"`
	Cadence Cadence   `json:"cadence"`
	Enabled bool      `json:"-"`
	NextRun time.Time `json:"-"`
	// LastTaskID and LastError describe the latest attempt to start.
	LastTaskID string `json:"lastTaskId,omitempty"`
	LastError  string `json:"lastError,omitempty"`
	// LastStatus is empty once the task of the last run was deleted.
	LastStatus Status     `json:"-"`
	LastRun    *time.Time `json:"lastRun,omitempty"`
}

type schedulePayload struct {
	Schedule
	// Credentials keep a schedule running without a browser session.
	Credentials []*source.Credentials `json:"credentials"`

	createdAt time.Time
}

func (m *Manager) schedule(row *scheduleRow) (*schedulePayload, error) {
	payload := &schedulePayload{}
	err := m.store.open(row.Payload, payload)
	payload.ID, payload.Enabled, payload.NextRun, payload.createdAt = row.ID, row.Enabled, row.NextRunAt, row.CreatedAt
	return payload, err
}

func (m *Manager) scheduleByID(id string) (*schedulePayload, error) {
	var row scheduleRow
	if err := m.store.db.Where("id = ?", id).First(&row).Error; err != nil {
		return nil, ErrNotFound
	}
	return m.schedule(&row)
}

// SaveSchedule stores a schedule together with the logins it needs, replacing
// the one with the same ID.
func (m *Manager) SaveSchedule(logins []Login, schedule *Schedule) (*Schedule, error) {
	schedule.Name = strings.TrimSpace(schedule.Name)
	if schedule.Name == "" || len(schedule.Name) > 100 {
		return nil, errors.New("the schedule needs a name of at most 100 characters")
	}
	spec := &schedule.Spec
	if spec.Kind != KindBackup && spec.Kind != KindSync {
		return nil, errors.New("only backups and syncs can be scheduled")
	}
	if spec.Kind == KindSync && !spec.Structure && spec.Data == nil {
		return nil, errors.New("choose what the sync writes")
	}
	if spec.Kind == KindBackup && (spec.KeepLast < 1 || spec.KeepLast > 365) {
		return nil, errors.New("choose between 1 and 365 backups to keep")
	}
	payload := &schedulePayload{Schedule: *schedule}
	payload.Spec.Logins = make([]LoginInfo, len(logins))
	for i := range logins {
		payload.Spec.Logins[i] = logins[i].info()
		payload.Credentials = append(payload.Credentials, logins[i].Credentials)
	}
	if err := payload.Spec.validate(); err != nil {
		return nil, err
	}
	if err := checkWritable(&payload.Spec, logins); err != nil {
		return nil, err
	}
	next, err := payload.Cadence.Next(time.Now())
	if err != nil {
		return nil, err
	}
	if payload.ID == "" {
		if payload.ID, err = newID(); err != nil {
			return nil, err
		}
	}
	payload.Spec.ScheduleID = payload.ID
	payload.Enabled, payload.NextRun = true, next
	m.mu.Lock()
	defer m.mu.Unlock()
	row := &scheduleRow{ID: payload.ID, Enabled: true, NextRunAt: next}
	if stored, err := m.scheduleByID(payload.ID); err == nil {
		payload.Enabled, row.Enabled, row.CreatedAt = stored.Enabled, stored.Enabled, stored.createdAt
		payload.LastTaskID, payload.LastError, payload.LastRun = stored.LastTaskID, stored.LastError, stored.LastRun
	}
	if row.Payload, err = m.store.seal(payload); err != nil {
		return nil, err
	}
	err = m.store.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(row).Error; err != nil {
			return err
		}
		return setOwners(tx, payload.ID, payload.Spec.Logins)
	})
	return &payload.Schedule, err
}

// Schedules lists the schedules of the given logins.
func (m *Manager) Schedules(access []string) ([]*Schedule, error) {
	var rows []scheduleRow // bounded: made by hand
	if err := m.store.owned(access).Order("created_at").Find(&rows).Error; err != nil {
		return nil, err
	}
	schedules := make([]*Schedule, 0, len(rows))
	for i := range rows {
		if payload, err := m.schedule(&rows[i]); err == nil {
			schedules = append(schedules, &payload.Schedule)
		}
	}
	return schedules, m.addLastStatus(schedules)
}

func (m *Manager) addLastStatus(schedules []*Schedule) error {
	ids := make([]string, 0, len(schedules))
	for _, schedule := range schedules {
		ids = append(ids, schedule.LastTaskID)
	}
	var rows []taskRow // bounded: one per schedule
	if err := m.store.db.Select("id", "status").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		for _, schedule := range schedules {
			if schedule.LastTaskID == rows[i].ID {
				schedule.LastStatus = rows[i].Status
			}
		}
	}
	return nil
}

// ScheduleWrites lists the logins a schedule writes through.
func (m *Manager) ScheduleWrites(id string) []string {
	payload, err := m.scheduleByID(id)
	if err != nil {
		return nil
	}
	written := []string{}
	for _, i := range payload.Spec.writes() {
		written = append(written, payload.Spec.Logins[i].Access)
	}
	return written
}

// SetScheduleEnabled turns a schedule on or off.
func (m *Manager) SetScheduleEnabled(id string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	payload, err := m.scheduleByID(id)
	if err != nil {
		return err
	}
	next, err := payload.Cadence.Next(time.Now())
	if err != nil {
		return err
	}
	return m.store.db.Model(&scheduleRow{}).Where("id = ?", id).Updates(map[string]any{"enabled": enabled, "next_run_at": next}).Error
}

// DeleteSchedule removes a schedule and its stored logins. Its backups stay.
func (m *Manager) DeleteSchedule(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.store.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("owner_id = ?", id).Delete(&ownerRow{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&scheduleRow{}).Error
	})
}

// RunSchedule starts the task of a schedule now.
func (m *Manager) RunSchedule(id string) (*Task, error) {
	payload, err := m.scheduleByID(id)
	if err != nil {
		return nil, err
	}
	return m.startScheduled(payload)
}

func (m *Manager) startScheduled(payload *schedulePayload) (*Task, error) {
	if payload.LastTaskID != "" && m.running(payload.LastTaskID) != nil {
		return nil, errors.New("the previous run has not finished yet")
	}
	logins := make([]Login, len(payload.Credentials))
	for i := range logins {
		logins[i] = Login{ConnectionID: payload.Spec.Logins[i].ConnectionID, Label: payload.Spec.Logins[i].Label, Credentials: payload.Credentials[i]}
	}
	spec := payload.Spec
	spec.Items = slices.Clone(spec.Items)
	task, err := m.Start(logins, &spec)
	if errors.Is(err, errBusy) {
		return nil, err
	}
	now := time.Now()
	taskID, failure := "", ""
	if err != nil {
		failure = err.Error()
	} else {
		taskID = task.ID
	}
	return task, errors.Join(err, m.updateSchedule(payload.ID, func(p *schedulePayload) {
		p.LastRun, p.LastTaskID, p.LastError = &now, taskID, failure
	}))
}

// updateSchedule changes a schedule as it is stored now, which may have been
// edited since the caller read it.
func (m *Manager) updateSchedule(id string, change func(*schedulePayload)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	payload, err := m.scheduleByID(id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	change(payload)
	sealed, err := m.store.seal(payload)
	if err != nil {
		return err
	}
	return m.store.db.Model(&scheduleRow{}).Where("id = ?", id).Update("payload", sealed).Error
}

// pauseWrites turns off the schedules that write through a login.
func (m *Manager) pauseWrites(access string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []scheduleRow // bounded: made by hand
	if err := m.store.db.Where("enabled").Find(&rows).Error; err != nil {
		return err
	}
	for i := range rows {
		payload, err := m.schedule(&rows[i])
		if err != nil || !payload.Spec.writesTo(access) {
			continue
		}
		if err := m.store.db.Model(&rows[i]).Update("enabled", false).Error; err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) watchSchedules(ctx context.Context) {
	ticker, cleanup := time.NewTicker(scheduleTick), time.NewTicker(cleanupEvery)
	defer ticker.Stop()
	defer cleanup.Stop()
	for {
		m.RunDue(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-cleanup.C:
			if err := errors.Join(m.store.deleteOldTasks(), m.syncs.DeleteOld()); err != nil {
				log.WithError(err).Warn("Failed to delete old tasks")
			}
		}
	}
}

// RunDue starts what is due. Runs missed while the server was down are made up
// for once.
func (m *Manager) RunDue(now time.Time) {
	var rows []scheduleRow // bounded: made by hand
	if err := m.store.db.Where("enabled AND next_run_at <= ?", now).Find(&rows).Error; err != nil {
		log.WithError(err).Error("Failed to read the schedules")
		return
	}
	for i := range rows {
		payload, err := m.schedule(&rows[i])
		if err != nil {
			continue // the encryption key was replaced
		}
		if _, err = m.startScheduled(payload); errors.Is(err, errBusy) {
			continue // stays due
		}
		if err != nil {
			log.WithError(err).Warn("Failed to start a scheduled task")
		}
		next, err := payload.Cadence.following(rows[i].NextRunAt, now)
		if err == nil {
			err = m.store.db.Model(&scheduleRow{}).Where("id = ? AND next_run_at = ?", rows[i].ID, rows[i].NextRunAt).Update("next_run_at", next).Error
		}
		if err != nil {
			log.WithError(err).Error("Failed to plan the next run of a schedule")
		}
	}
}
