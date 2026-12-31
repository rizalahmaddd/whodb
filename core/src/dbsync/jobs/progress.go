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
package jobs

import (
	"sync/atomic"
	"time"
)

// tableWeight is added to the rows of a table when sharing out the progress,
// so that small tables and those never analyzed count as well.
const tableWeight = 1000

// Progress is how far a running job is.
type Progress struct {
	Stage Stage
	// Table is being worked on. It is empty while the job prepares.
	Table      string
	Tables     int
	TablesDone int
	// Rows counts the rows of Table that are done. RowsTotal is an estimate
	// while comparing, and 0 when unknown.
	Rows           int64
	RowsTotal      int64
	Statements     int
	StatementsDone int
	// Share is the finished part of the whole run, 0 to 1.
	Share   float64
	Elapsed time.Duration
}

// live is what only the running job knows.
type live struct {
	started time.Time
	first   Stage
	table   atomic.Int64 // ordinal + 1, 0 for none
}

func (l *live) enter(table *tableState) { l.table.Store(int64(table.row.Ordinal) + 1) }

func (l *live) leave() { l.table.Store(0) }

// phase groups the stages that share one part of the progress bar.
func (s Stage) phase() int {
	switch s {
	case StageStructure:
		return 0
	case StageCompare:
		return 1
	}
	return 2
}

func (l *live) progress(stage Stage, payload *jobPayload, tables []*tableState) *Progress {
	p := &Progress{Stage: stage, Statements: len(payload.Statements), StatementsDone: payload.StatementsOK, Elapsed: time.Since(l.started)}
	current := l.table.Load() - 1
	share := 0.0
	switch stage {
	case StageStructure:
		if p.Statements > 0 {
			share = float64(p.StatementsDone) / float64(p.Statements)
		}
	case StageCompare:
		share = p.compared(tables, current, payload.Request.Subset == nil)
	case StageWrite, StageDelete:
		share = p.written(tables, current, payload.Options)
	case StageFinish:
		share = 1
	}
	last := StageCompare.phase()
	switch {
	case len(payload.Request.Tables) == 0 && payload.Request.Subset == nil:
		last = StageStructure.phase()
	case payload.Options != nil:
		last = StageWrite.phase()
	}
	first := l.first.phase()
	p.Share = (float64(stage.phase()-first) + share) / float64(max(last-first, 0)+1)
	return p
}

// compared adds up the comparison. The rows of a subset are not estimated.
func (p *Progress) compared(tables []*tableState, current int64, estimated bool) float64 {
	p.Tables = len(tables)
	done, all := 0.0, 0.0
	for _, table := range tables {
		rows := int64(0)
		if estimated {
			rows = table.plan.Estimated
		}
		weight := float64(rows + tableWeight)
		all += weight
		isCurrent := int64(table.row.Ordinal) == current
		if table.row.State != statePending && (!isCurrent || table.row.State != stateFailed) {
			p.TablesDone++
			done += weight
		} else if rows > 0 {
			done += weight * min(1, float64(table.row.Compared)/float64(rows))
		}
		if isCurrent {
			p.Table = table.plan.Target.ID()
			// A table without a key is compared in one go.
			if len(table.plan.Source.Key) > 0 {
				p.Rows = table.row.Compared
				if rows >= p.Rows {
					p.RowsTotal = rows
				}
			}
		}
	}
	return portion(done, all)
}

func (p *Progress) written(tables []*tableState, current int64, options *Options) float64 {
	done, all := 0.0, 0.0
	for _, table := range tables {
		if !options.writes(table) {
			continue
		}
		counts := &table.row.Counts
		total := int64(0)
		if options.Insert {
			total += counts.ToInsert
		}
		if options.Update {
			total += counts.ToUpdate
		}
		if options.Delete {
			total += counts.Extra
		}
		rows := min(total, counts.Inserted+counts.Updated+counts.Deleted+counts.Skipped)
		if table.row.Error != nil {
			rows = total // given up
		}
		p.Tables++
		if rows == total {
			p.TablesDone++
		}
		done += float64(rows)
		all += float64(total)
		if int64(table.row.Ordinal) == current {
			p.Table, p.Rows, p.RowsTotal = table.plan.Target.ID(), rows, total
		}
	}
	return portion(done, all)
}

func portion(done, all float64) float64 {
	if all == 0 {
		return 0
	}
	return done / all
}
