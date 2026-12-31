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
	"errors"
	"io"
	"sync"
	"time"

	"github.com/clidey/whodb/core/src/dbsync/jobs"
)

// The stages of a step besides those of its sync job.
const (
	StageRead jobs.Stage = "READ"
	StageCopy jobs.Stage = "COPY"
)

// Progress is how far a running step is.
type Progress struct {
	jobs.Progress
	// Copied is the size of the compressed copy moved so far.
	Copied int64
}

// live follows the running step of a task, which has only one at a time.
type live struct {
	mu     sync.Mutex
	stage  jobs.Stage
	copied int64
	total  int64
}

func (l *live) enter(stage jobs.Stage, total int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stage, l.copied, l.total = stage, 0, total
}

func (l *live) add(count int, finished bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.copied += int64(count)
	if finished && l.stage == StageCopy {
		l.stage = jobs.StageFinish
	}
}

// progress returns nil for steps that only tell how long they run.
func (l *live) progress() *Progress {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stage == "" {
		return nil
	}
	p := &Progress{Progress: jobs.Progress{Stage: l.stage}, Copied: l.copied}
	if l.total > 0 {
		p.Share = min(1, float64(l.copied)/float64(l.total))
	}
	return p
}

type liveWriter struct {
	io.Writer
	live *live
}

func (w liveWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.live.add(n, false)
	return n, err
}

type liveReader struct {
	io.Reader
	live *live
}

func (r liveReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.live.add(n, errors.Is(err, io.EOF))
	return n, err
}

// addTables sums up what a sync job counted per table.
func (c *Counts) addTables(job *jobs.Job) {
	for i := range job.Tables {
		table := &job.Tables[i]
		c.ToInsert += table.ToInsert
		c.ToUpdate += table.ToUpdate
		c.Extra += table.Extra
		c.Inserted += table.Inserted
		c.Updated += table.Updated
		c.Deleted += table.Deleted
	}
}

// follow adds what is known about the running step of a task.
func (m *Manager) follow(task *Task, active *activeTask) error {
	for i := range task.Steps {
		step := &task.Steps[i]
		if step.State != StateRunning {
			continue
		}
		if step.SyncJobID == "" {
			step.Progress = active.live.progress()
			return nil
		}
		job, err := m.syncs.Job(step.SyncJobID)
		if errors.Is(err, jobs.ErrNotFound) {
			return nil // deleted from its own page
		}
		if err != nil {
			return err
		}
		if step.Counts != nil {
			step.Counts.addTables(job)
		}
		if job.Progress != nil {
			step.Progress = &Progress{Progress: *job.Progress}
		}
		return nil
	}
	return nil
}

// Elapsed is how long the step has been running, or how long it took.
func (s *Step) Elapsed() time.Duration {
	switch {
	case s.StartedAt == nil:
		return 0
	case s.EndedAt != nil:
		return s.EndedAt.Sub(*s.StartedAt)
	case s.State == StateRunning:
		return time.Since(*s.StartedAt)
	}
	return 0
}
