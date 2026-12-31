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
	"testing"
	"time"

	"github.com/clidey/whodb/core/src/dbtools"
)

func TestCadenceNext(t *testing.T) {
	now := time.Date(2026, 12, 31, 19, 45, 0, 0, time.UTC) // Friday 02:45 in Jakarta
	for name, test := range map[string]struct {
		cadence Cadence
		want    string
	}{
		"hours":            {Cadence{Unit: UnitHours, Every: 6}, "2027-01-01T01:45:00Z"},
		"later today":      {Cadence{Unit: UnitDay, Clock: "03:00", Zone: "Asia/Jakarta"}, "2026-12-31T20:00:00Z"},
		"tomorrow":         {Cadence{Unit: UnitDay, Clock: "02:45", Zone: "Asia/Jakarta"}, "2027-01-01T19:45:00Z"},
		"same weekday":     {Cadence{Unit: UnitWeek, Weekday: 5, Clock: "02:00", Zone: "Asia/Jakarta"}, "2027-01-07T19:00:00Z"},
		"another weekday":  {Cadence{Unit: UnitWeek, Weekday: 0, Clock: "02:00", Zone: "Asia/Jakarta"}, "2027-01-02T19:00:00Z"},
		"bad clock":        {Cadence{Unit: UnitDay, Clock: "25:00", Zone: "UTC"}, ""},
		"bad zone":         {Cadence{Unit: UnitDay, Clock: "02:00", Zone: "Mars/Base"}, ""},
		"too many hours":   {Cadence{Unit: UnitHours, Every: 1000}, ""},
		"unknown unit":     {Cadence{Clock: "02:00", Zone: "UTC"}, ""},
		"weekday overflow": {Cadence{Unit: UnitWeek, Weekday: 9, Clock: "02:00", Zone: "UTC"}, ""},
	} {
		next, err := test.cadence.Next(now)
		if test.want == "" {
			if err == nil {
				t.Errorf("%s: expected an error, got %s", name, next)
			}
			continue
		}
		if err != nil || next.UTC().Format(time.RFC3339) != test.want {
			t.Errorf("%s: got %s, %v, want %s", name, next.UTC().Format(time.RFC3339), err, test.want)
		}
	}
}

func TestCadenceDoesNotDrift(t *testing.T) {
	planned := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	hourly := Cadence{Unit: UnitHours, Every: 6}
	for now, want := range map[time.Duration]time.Duration{14 * time.Second: 6 * time.Hour, 6 * time.Hour: 12 * time.Hour, 20 * time.Hour: 24 * time.Hour} {
		if next, err := hourly.following(planned, planned.Add(now)); err != nil || !next.Equal(planned.Add(want)) {
			t.Errorf("%s late: got %s, %v", now, next, err)
		}
	}
}

func TestStoreOpensAfterKeyChange(t *testing.T) {
	const first, second = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "ff0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	directory := t.TempDir()
	s, err := openStore(directory, first)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		spec := &Spec{Kind: KindScript, Mode: dbtools.ScriptDryRun, Logins: []LoginInfo{{Access: "x"}}, Items: []Item{{Database: "d"}}}
		if err := s.createTask(id, spec); err != nil {
			t.Fatal(err)
		}
		if err := s.finishTask(id, StatusRunning, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.close()
	if s, err = openStore(directory, second); err != nil {
		t.Fatalf("tasks of an old key keep the tools from starting: %v", err)
	}
	s.close()
}
