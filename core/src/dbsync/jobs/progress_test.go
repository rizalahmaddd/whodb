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
	"math"
	"testing"
	"time"

	"github.com/clidey/whodb/core/src/dbsync"
)

func progressTable(ordinal int, name, state string, estimated int64, counts Counts) *tableState {
	data := dbsync.TableData{Schema: "public", Name: name, Key: []string{"id"}}
	return &tableState{row: tableRow{Ordinal: ordinal, State: state, Counts: counts}, plan: &tablePlan{Source: data, Target: data, Estimated: estimated}}
}

func TestProgress(t *testing.T) {
	near := func(got, want float64) bool { return math.Abs(got-want) < 0.001 }
	tables := []*tableState{
		progressTable(0, "done", stateDone, 1000, Counts{Compared: 1000, ToInsert: 100, Inserted: 100}),
		progressTable(1, "big", statePending, 7000, Counts{Compared: 3500, ToInsert: 200, ToUpdate: 100, Inserted: 90, Skipped: 10}),
	}
	payload := &jobPayload{Request: Request{Tables: []TableRequest{{}, {}}}}
	l := &live{started: time.Now().Add(-time.Minute), first: StageCompare}
	l.enter(tables[1])

	p := l.progress(StageCompare, payload, tables)
	if p.Table != "public.big" || p.Rows != 3500 || p.RowsTotal != 7000 || p.TablesDone != 1 || p.Tables != 2 || !near(p.Share, 0.6) || p.Elapsed < time.Minute {
		t.Errorf("unexpected comparison %+v", p)
	}
	payload.Options = &Options{Insert: true}
	if p := l.progress(StageCompare, payload, tables); !near(p.Share, 0.3) {
		t.Errorf("writing comes after comparing, got %v", p.Share)
	}
	if p := l.progress(StageWrite, payload, tables); p.Rows != 100 || p.RowsTotal != 200 || p.TablesDone != 1 || !near(p.Share, 0.5+100.0/300) {
		t.Errorf("unexpected write %+v", p)
	}
	l.first = StageWrite
	if p := l.progress(StageWrite, payload, tables); !near(p.Share, 200.0/300) {
		t.Errorf("a run that only writes starts at 0, got %v", p.Share)
	}
	if p := l.progress(StageFinish, payload, tables); p.Share != 1 {
		t.Errorf("finishing is the end, got %v", p.Share)
	}

	tables[1].plan.Estimated = 2000
	l.first, payload.Options = StageCompare, nil
	if p := l.progress(StageCompare, payload, tables); p.RowsTotal != 0 || p.Share > 1 {
		t.Errorf("an outdated estimate must not be shown as the total: %+v", p)
	}
	l.leave()
	if p := l.progress(StageCompare, payload, nil); p.Table != "" || p.Share != 0 {
		t.Errorf("unexpected progress while preparing %+v", p)
	}
	structure := &jobPayload{Request: Request{Items: []string{"a"}}, Statements: make([]dbsync.Statement, 4), StatementsOK: 1}
	l.first = StageStructure
	if p := l.progress(StageStructure, structure, nil); !near(p.Share, 0.25) {
		t.Errorf("unexpected structure %+v", p)
	}
}
