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
	"fmt"
	"maps"
	"slices"

	"github.com/clidey/whodb/core/src/dbsync"
)

// TableRequest selects what to sync of one table.
type TableRequest struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	// Columns limits the sync to these columns and the key. Empty means all.
	Columns []string                   `json:"columns,omitempty"`
	Where   string                     `json:"where,omitempty"`
	Masks   map[string]dbsync.MaskKind `json:"masks,omitempty"`
}

// Codes that explain a table's situation. The frontend translates them.
const (
	NoteMissingSource    = "missingSource"
	NoteMissingTarget    = "missingTarget"
	NoteNoReadAccess     = "noReadAccess"
	NoteNoKey            = "noKey"
	NoteKeyTypeDiffers   = "keyTypeDiffers"
	NoteFilterNeedsKey   = "filterNeedsKey"
	NoteInvalidMask      = "invalidMask"
	NoteSourceOnly       = "sourceOnlyColumns"
	NoteTargetOnly       = "targetOnlyColumns"
	NoteRequiredMissing  = "requiredColumnsMissing"
	NoteTypeDiffers      = "typeDiffers"
	NoteChanged          = "changedSincePreview"
	NoteReplaceNeeded    = "replaceNeeded"
	NoteNoWriteAccess    = "noWriteAccess"
	NoteNotOwner         = "notOwner"
	NoteTriggersSkipped  = "triggersSkipped"
	NoteUniqueConflict   = "uniqueConflict"
	NoteStillInSource    = "stillInSource"
	NoteSequence         = "sequenceNotAdvanced"
	NoteNothingInCommon  = "noCommonColumns"
	NoteUnknownSelection = "unknownColumns"
)

// Note is a code with the names it concerns.
type Note struct {
	Code  string   `json:"code"`
	Items []string `json:"items,omitempty"`
}

// tablePlan is how both sides read one table.
type tablePlan struct {
	Source   dbsync.TableData `json:"source"`
	Target   dbsync.TableData `json:"target"`
	Notes    []Note           `json:"notes,omitempty"`
	Triggers []string         `json:"triggers,omitempty"`
	// Blocked holds the code that keeps the table from being compared.
	Blocked   string              `json:"blocked,omitempty"`
	CanInsert bool                `json:"canInsert"`
	CanUpdate bool                `json:"canUpdate"`
	CanDelete bool                `json:"canDelete"`
	IsOwner   bool                `json:"isOwner"`
	Links     []dbsync.ForeignKey `json:"links,omitempty"`
	Cursor    dbsync.Key          `json:"cursor,omitempty"`
	Backup    string              `json:"backup,omitempty"`
	// Estimated is about how many rows the source has, or 0 when unknown.
	Estimated int64 `json:"estimated,omitempty"`
}

func (p *tablePlan) note(code string, items ...string) {
	for i := range p.Notes {
		if p.Notes[i].Code == code {
			return
		}
	}
	p.Notes = append(p.Notes, Note{Code: code, Items: items})
}

func (p *tablePlan) block(code string, items ...string) *tablePlan {
	p.Blocked = code
	p.note(code, items...)
	return p
}

type catalog map[string]*dbsync.TableInfo

func newCatalog(tables []dbsync.TableInfo) catalog {
	byID := make(catalog, len(tables))
	for i := range tables {
		byID[tables[i].ID()] = &tables[i]
	}
	return byID
}

func findColumn(columns []dbsync.Column, name string) *dbsync.Column {
	for i := range columns {
		if columns[i].Name == name {
			return &columns[i]
		}
	}
	return nil
}

// planTable matches a table on both sides. sameOrder tells whether both
// databases sort text alike.
func planTable(request *TableRequest, sourceTables, targetTables catalog, sameOrder bool, salt string) *tablePlan {
	id := dbsync.TableID(request.Schema, request.Name)
	source, target := sourceTables[id], targetTables[id]
	base := dbsync.TableData{Schema: request.Schema, Name: request.Name, Where: request.Where}
	plan := &tablePlan{Source: base, Target: base}
	plan.Source.MaskSalt = salt
	switch {
	case source == nil:
		return plan.block(NoteMissingSource)
	case target == nil:
		return plan.block(NoteMissingTarget)
	case !source.CanSelect || !target.CanSelect:
		return plan.block(NoteNoReadAccess)
	}
	plan.Triggers, plan.Links = target.ActiveTriggers, target.ForeignKeys
	plan.CanInsert, plan.CanUpdate, plan.CanDelete, plan.IsOwner = target.CanInsert, target.CanUpdate, target.CanDelete, target.IsOwner

	if request.Where == "" {
		plan.Estimated = max(source.EstimatedRows, 0)
	}
	key := commonKey(source, target)
	if !planColumns(plan, request, source, target, key) {
		return plan
	}
	if key == nil {
		if request.Where != "" {
			return plan.block(NoteFilterNeedsKey)
		}
		plan.note(NoteNoKey)
		return plan
	}
	plan.Source.Key, plan.Target.Key = key, key
	for _, name := range key {
		from, to := findColumn(source.Columns, name), findColumn(target.Columns, name)
		if !comparableKeys(from, to) {
			return plan.block(NoteKeyTypeDiffers, name)
		}
		if from.Collation != "" && (!sameOrder || from.Collation != to.Collation) {
			plan.Source.BytewiseKeys, plan.Target.BytewiseKeys = true, true
		}
	}
	return plan
}

// planColumns fills in the columns both sides share, in the source's order.
func planColumns(plan *tablePlan, request *TableRequest, source, target *dbsync.TableInfo, key []string) bool {
	wanted := func(name string) bool {
		return len(request.Columns) == 0 || slices.Contains(request.Columns, name) || slices.Contains(key, name)
	}
	unknown := []string{}
	for _, name := range slices.Concat(request.Columns, slices.Collect(maps.Keys(request.Masks))) {
		if findColumn(source.Columns, name) == nil {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		plan.block(NoteUnknownSelection, unknown...)
		return false
	}
	sourceOnly, targetOnly, required, retyped := []string{}, []string{}, []string{}, []string{}
	for _, column := range source.Columns {
		other := findColumn(target.Columns, column.Name)
		switch {
		case !wanted(column.Name) || column.Computed:
			continue
		case other == nil:
			sourceOnly = append(sourceOnly, column.Name)
			continue
		case other.Computed:
			continue
		}
		if column.Type != other.Type || column.MaxLength != other.MaxLength {
			retyped = append(retyped, column.Name)
		}
		if mask := request.Masks[column.Name]; mask != "" {
			if !maskFits(mask, &column, other) || slices.Contains(key, column.Name) {
				plan.block(NoteInvalidMask, column.Name)
				return false
			}
			column.Mask = mask
			// A masked value has to fit the column it is written to.
			column.MaxLength = other.MaxLength
		}
		plan.Source.Columns = append(plan.Source.Columns, column)
		plan.Target.Columns = append(plan.Target.Columns, *other)
	}
	for i := range target.Columns {
		column := &target.Columns[i]
		if column.Computed || findColumn(plan.Target.Columns, column.Name) != nil {
			continue
		}
		if findColumn(source.Columns, column.Name) == nil {
			targetOnly = append(targetOnly, column.Name)
		}
		if column.NotNull && !column.HasDefault {
			required = append(required, column.Name)
		}
	}
	for code, items := range map[string][]string{NoteSourceOnly: sourceOnly, NoteTargetOnly: targetOnly, NoteRequiredMissing: required, NoteTypeDiffers: retyped} {
		if len(items) > 0 {
			plan.note(code, items...)
		}
	}
	slices.SortFunc(plan.Notes, func(a, b Note) int { return cmp.Compare(a.Code, b.Code) })
	if len(plan.Source.Columns) == 0 {
		plan.block(NoteNothingInCommon)
		return false
	}
	return true
}

func maskFits(mask dbsync.MaskKind, source, target *dbsync.Column) bool {
	switch mask {
	case dbsync.MaskNull:
		return !target.NotNull
	case dbsync.MaskEmail, dbsync.MaskDigits, dbsync.MaskName, dbsync.MaskHash:
		return source.Text && target.Text
	}
	return false
}

func commonKey(source, target *dbsync.TableInfo) []string {
	for _, key := range source.Keys {
		for _, other := range target.Keys {
			if slices.Equal(slices.Sorted(slices.Values(key)), slices.Sorted(slices.Values(other))) {
				return key
			}
		}
	}
	return nil
}

// comparableKeys reports whether both types sort their values alike.
func comparableKeys(a, b *dbsync.Column) bool {
	integers := []string{"smallint", "integer", "bigint"}
	return a.Type == b.Type || (a.Text && b.Text) || (slices.Contains(integers, a.Type) && slices.Contains(integers, b.Type))
}

// parentsFirst orders tables so that referenced tables come before the tables
// referring to them. Tables in a cycle keep their order.
func parentsFirst(tables []*tableState) []*tableState {
	byID := make(map[string]*tableState, len(tables))
	for _, table := range tables {
		byID[table.plan.Target.ID()] = table
	}
	ordered := make([]*tableState, 0, len(tables))
	visited := map[string]bool{}
	var visit func(table *tableState)
	visit = func(table *tableState) {
		id := table.plan.Target.ID()
		if visited[id] {
			return
		}
		visited[id] = true
		for _, link := range table.plan.Links {
			if parent := byID[dbsync.TableID(link.RefSchema, link.RefTable)]; parent != nil {
				visit(parent)
			}
		}
		ordered = append(ordered, table)
	}
	for _, table := range tables {
		visit(table)
	}
	return ordered
}

// CopyItems returns the structural differences needed to create the tables,
// together with every table they refer to.
func CopyItems(differences []dbsync.Difference, sourceTables []dbsync.TableInfo, tables []string) (items, allTables []string, err error) {
	byID := newCatalog(sourceTables)
	included := map[string]bool{}
	queue := slices.Clone(tables)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if included[id] {
			continue
		}
		table := byID[id]
		if table == nil {
			return nil, nil, fmt.Errorf("table %s does not exist in the source", id)
		}
		included[id] = true
		allTables = append(allTables, id)
		for _, link := range table.ForeignKeys {
			queue = append(queue, dbsync.TableID(link.RefSchema, link.RefTable))
		}
	}
	missing := map[string]bool{}
	for i := range differences {
		difference := &differences[i]
		if difference.Kind == "table" && difference.Change == dbsync.ChangeCreate && included[dbsync.TableID(difference.Schema, difference.Name)] {
			missing[difference.ID] = true
		}
	}
	for i := range differences {
		difference := &differences[i]
		owner := difference.Table
		if difference.Kind == "table" {
			owner = difference.ID
		}
		if missing[owner] && difference.Change == dbsync.ChangeCreate && difference.Manual == "" {
			items = append(items, difference.ID)
		}
	}
	return items, allTables, nil
}
