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
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/clidey/whodb/core/src/dbsync"
)

// maxShownRows bounds the differing rows returned for one chunk.
const maxShownRows = 100

var errSubsetTooLarge = fmt.Errorf("the selection reaches more than %d rows, narrow it down", maxSubsetRows)

type subset struct {
	source catalog
	plans  map[string]*tablePlan
	order  []string
	keys   map[string]dbsync.Hashes
	total  int
	links  []Relation
	plan   func(*TableRequest) *tablePlan
}

type reached struct {
	table string
	keys  []dbsync.Key
	depth int
}

// prepareSubset follows references from the selected rows: always up to the
// rows they need, and down to rows that use them as far as asked.
func (r *runner) prepareSubset(ctx context.Context, sourceTables []dbsync.TableInfo, plan func(*TableRequest) *tablePlan) error {
	request := r.payload.Request.Subset
	s := &subset{source: newCatalog(sourceTables), plans: map[string]*tablePlan{}, keys: map[string]dbsync.Hashes{}, links: slices.Clone(request.Relations), plan: plan}
	for i := range sourceTables {
		table := &sourceTables[i]
		for _, link := range table.ForeignKeys {
			s.links = append(s.links, Relation{Schema: table.Schema, Table: table.Name, Columns: link.Columns, RefSchema: link.RefSchema, RefTable: link.RefTable, RefColumns: link.RefColumns})
		}
	}
	masks := map[string]*TableRequest{}
	for i := range r.payload.Request.Tables {
		table := &r.payload.Request.Tables[i]
		masks[dbsync.TableID(table.Schema, table.Name)] = table
	}
	root := dbsync.TableID(request.Schema, request.Table)
	if s.source[root] == nil {
		return fmt.Errorf("table %s does not exist in the source", root)
	}
	rootPlan, err := s.planFor(root, masks)
	if err != nil {
		return err
	}
	filtered := rootPlan.Source
	filtered.Where = request.Where
	selected, overflow, err := r.from.Hashes(ctx, &filtered, dbsync.Range{}, maxSubsetRows)
	if err != nil {
		return err
	}
	if overflow {
		return errSubsetTooLarge
	}
	queue := []reached{s.add(root, slices.Collect(hashKeys(selected)), request.ChildDepth)}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, link := range s.links {
			next, err := r.followLink(ctx, s, masks, current, link)
			if err != nil {
				return err
			}
			queue = append(queue, next...)
		}
	}

	plans, ids := []*tablePlan{}, []string{}
	for _, id := range s.order {
		if len(s.keys[id]) > 0 {
			plans, ids = append(plans, s.plans[id]), append(ids, id)
		}
	}
	if r.tables, err = r.store.replaceTables(r.id, plans); err != nil {
		return err
	}
	for i, table := range r.tables {
		r.live.enter(table)
		keys := slices.SortedFunc(hashKeys(s.keys[ids[i]]), slices.Compare)
		if table.plan.Blocked != "" {
			table.row.State = stateSkipped
		} else {
			for batch := range slices.Chunk(keys, keyBatch) {
				if err := r.compareRange(ctx, table, dbsync.Range{Keys: batch}); err != nil {
					return err
				}
			}
			table.row.State = stateDone
		}
		if err := r.store.recordCompared(table, nil, 0, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

func hashKeys(hashes dbsync.Hashes) func(func(dbsync.Key) bool) {
	return func(yield func(dbsync.Key) bool) {
		for _, row := range hashes {
			if !yield(row.Key) {
				return
			}
		}
	}
}

func (s *subset) planFor(id string, masks map[string]*TableRequest) (*tablePlan, error) {
	if plan := s.plans[id]; plan != nil {
		return plan, nil
	}
	table := s.source[id]
	if table == nil {
		return nil, fmt.Errorf("table %s cannot be read as a plain table", id)
	}
	request := &TableRequest{Schema: table.Schema, Name: table.Name}
	if configured := masks[id]; configured != nil {
		request.Columns, request.Masks = configured.Columns, configured.Masks
	}
	plan := s.plan(request)
	if plan.Blocked == "" && len(plan.Source.Key) == 0 {
		plan.block(NoteNoKey)
	}
	if len(plan.Source.Key) == 0 {
		return nil, fmt.Errorf("table %s cannot be part of a selection (%s)", id, plan.Blocked)
	}
	s.plans[id] = plan
	s.order = append(s.order, id)
	s.keys[id] = dbsync.Hashes{}
	return plan, nil
}

// add returns the keys not reached before, or reached with fewer levels to
// follow. The hash field holds the levels, since no content is compared here.
func (s *subset) add(id string, keys []dbsync.Key, depth int) reached {
	fresh := reached{table: id, depth: depth}
	for _, key := range keys {
		row, known := s.keys[id][key.ID()]
		if known && row.Hash >= int64(depth) {
			continue
		}
		if !known {
			s.total++
		}
		s.keys[id][key.ID()] = dbsync.RowHash{Key: key, Hash: int64(depth)}
		fresh.keys = append(fresh.keys, key)
	}
	return fresh
}

func (r *runner) followLink(ctx context.Context, s *subset, masks map[string]*TableRequest, from reached, link Relation) ([]reached, error) {
	child, parent := dbsync.TableID(link.Schema, link.Table), dbsync.TableID(link.RefSchema, link.RefTable)
	next := []reached{}
	follow := func(to string, fromColumns, toColumns []string, depth int) error {
		plan, err := s.planFor(to, masks)
		if err != nil {
			return err
		}
		for batch := range slices.Chunk(from.keys, keyBatch) {
			keys, err := r.from.LinkedKeys(ctx, &s.plans[from.table].Source, fromColumns, batch, &plan.Source, toColumns, maxSubsetRows+1)
			if err != nil {
				return err
			}
			if fresh := s.add(to, keys, depth); len(fresh.keys) > 0 {
				next = append(next, fresh)
			}
			if s.total > maxSubsetRows {
				return errSubsetTooLarge
			}
		}
		return nil
	}
	if child == from.table {
		if err := follow(parent, link.Columns, link.RefColumns, 0); err != nil {
			return nil, err
		}
	}
	if parent == from.table && from.depth > 0 {
		if err := follow(child, link.RefColumns, link.Columns, from.depth-1); err != nil {
			return nil, err
		}
	}
	return next, nil
}

// RowDifference is one differing row with its values on both sides.
type RowDifference struct {
	Change dbsync.ChangeKind
	Source []*string
	Target []*string
}

// RowPage holds differing rows of one chunk.
type RowPage struct {
	Columns []string
	Key     []string
	Rows    []RowDifference
	// Next continues the listing, empty at the end.
	Next string
}

// rowPosition is a chunk that was shown completely and how many differing
// rows of the chunk after it were shown too.
type rowPosition struct {
	chunk int64
	rows  int
}

func parseRowPosition(text string) (position rowPosition, err error) {
	if text == "" {
		return position, nil
	}
	if _, err := fmt.Sscanf(text, "%d.%d", &position.chunk, &position.rows); err != nil || position.rows < 0 {
		return position, errors.New("invalid position")
	}
	return position, nil
}

func (p rowPosition) String() string {
	return fmt.Sprintf("%d.%d", p.chunk, p.rows)
}

// RowDifferences reads the current differences that follow the given position.
func (m *Manager) RowDifferences(ctx context.Context, id string, ordinal int, after string, source, target Side) (*RowPage, error) {
	position, err := parseRowPosition(after)
	if err != nil {
		return nil, err
	}
	tables, err := m.store.tables(id)
	if err != nil {
		return nil, err
	}
	if ordinal < 0 || ordinal >= len(tables) {
		return nil, ErrNotFound
	}
	plan := tables[ordinal].plan
	if len(plan.Source.Key) == 0 {
		return nil, errors.New("rows of a table without a key cannot be matched")
	}
	r := &runner{store: m.store, source: source, target: target}
	defer r.closeEndpoints()
	if err := r.connect(ctx, false); err != nil {
		return nil, err
	}
	page := &RowPage{Key: plan.Source.Key, Rows: []RowDifference{}}
	for i := range plan.Source.Columns {
		page.Columns = append(page.Columns, plan.Source.Columns[i].Name)
	}
	for len(page.Rows) == 0 {
		rows, err := m.store.chunks(id, ordinal, "1 = 1", position.chunk, 2)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return page, nil
		}
		work := &chunk{}
		if err := m.store.open(rows[0].Payload, work); err != nil {
			return nil, err
		}
		more, err := r.showChunk(ctx, plan, work, position.rows, page)
		if err != nil {
			return nil, err
		}
		if more {
			position.rows += len(page.Rows)
		} else {
			position = rowPosition{chunk: rows[0].ID}
		}
		if !more && len(rows) == 1 {
			return page, nil
		}
	}
	page.Next = position.String()
	return page, nil
}

// compareForDisplay sorts numbers by value and everything else predictably.
func compareForDisplay(a, b dbsync.Key) int {
	return slices.CompareFunc(a, b, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
}

// showChunk adds a page of the chunk's differences and reports whether more follow.
func (r *runner) showChunk(ctx context.Context, plan *tablePlan, work *chunk, skip int, page *RowPage) (more bool, err error) {
	source, target, err := r.hashes(ctx, plan, work.Range)
	if err != nil {
		return false, err
	}
	difference := compareHashes(source, target)
	changes := map[string]dbsync.ChangeKind{}
	keys := []dbsync.Key{}
	collect := func(change dbsync.ChangeKind, found []dbsync.Key) {
		for _, key := range found {
			changes[key.ID()] = change
			keys = append(keys, key)
		}
	}
	collect(dbsync.ChangeAlter, difference.changed)
	collect(dbsync.ChangeCreate, difference.missing)
	collect(dbsync.ChangeDrop, slices.Collect(hashKeys(difference.extra)))
	slices.SortFunc(keys, compareForDisplay)
	keys = keys[min(skip, len(keys)):]
	if len(keys) == 0 {
		return false, nil
	}
	if len(keys) > maxShownRows {
		keys, more = keys[:maxShownRows], true
	}
	before, after, err := both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, isSource bool) (map[string][]*string, error) {
		table := plan.Target
		if isSource {
			table = plan.Source
		}
		values := map[string][]*string{}
		err := e.Rows(ctx, &table, dbsync.Range{Keys: keys}, func(rows []dbsync.Row) error {
			for _, row := range rows {
				values[row.Key.ID()] = row.Values
			}
			return nil
		})
		return values, err
	})
	if err != nil {
		return false, err
	}
	for _, key := range keys {
		page.Rows = append(page.Rows, RowDifference{Change: changes[key.ID()], Source: before[key.ID()], Target: after[key.ID()]})
	}
	return more, nil
}

// QueryBoth runs the same read on both sides and pairs up equal rows.
func QueryBoth(ctx context.Context, source, target Side, sql string, limit int) (from, to *dbsync.QueryResult, onlySource, onlyTarget []int, err error) {
	r := &runner{source: source, target: target}
	defer r.closeEndpoints()
	if err := r.connect(ctx, false); err != nil {
		return nil, nil, nil, nil, err
	}
	from, to, err = both(ctx, r.from, r.to, func(ctx context.Context, e dbsync.Endpoint, _ bool) (*dbsync.QueryResult, error) {
		return e.Query(ctx, sql, limit)
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	unmatched := map[string][]int{}
	for i, row := range to.Rows {
		unmatched[rowID(row)] = append(unmatched[rowID(row)], i)
	}
	for i, row := range from.Rows {
		id := rowID(row)
		if matches := unmatched[id]; len(matches) > 0 {
			unmatched[id] = matches[1:]
			continue
		}
		onlySource = append(onlySource, i)
	}
	for _, indexes := range slices.Collect(maps.Values(unmatched)) {
		onlyTarget = append(onlyTarget, indexes...)
	}
	slices.Sort(onlyTarget)
	return from, to, onlySource, onlyTarget, nil
}

func rowID(row []*string) string {
	key := make(dbsync.Key, len(row))
	for i, value := range row {
		if value == nil {
			key[i] = "\x01"
		} else {
			key[i] = *value
		}
	}
	return key.ID()
}
