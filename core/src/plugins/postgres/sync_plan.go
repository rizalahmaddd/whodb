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
package postgres

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/clidey/whodb/core/src/dbsync"
)

// kindRank orders independent objects the way a person would write the script.
var kindRank = map[string]int{
	kindSchema: 0, kindType: 1, kindSequence: 2, kindFunction: 3, kindTable: 4, kindColumn: 5,
	kindConstraint: 6, kindIndex: 7, kindView: 8, kindMatview: 9, kindTrigger: 10,
}

type planStep struct {
	id         string
	rank       int
	dependsOn  []string
	statements []string
	afterData  bool
	risky      bool
}

type structurePlanner struct {
	source, target *dbsync.Structure
	changes        map[string]dbsync.Difference
	selected       map[string]bool
	added          []string
	// attempt holds what the item being chosen has selected so far.
	attempt []string
	failed  map[string]*manualCause
	skipped []dbsync.SkippedItem
	// recreate holds target objects dropped only because something under them changes.
	recreate   map[string]bool
	dependents map[string][]string
}

// manualCause is an object that has to be synced by hand, and why.
type manualCause struct{ id, reason string }

// PlanStructure turns the selected differences into ordered statements.
func (p *PostgresPlugin) PlanStructure(source, target *dbsync.Structure, items []string) (*dbsync.Plan, error) {
	planner := &structurePlanner{
		source: source, target: target, changes: map[string]dbsync.Difference{},
		selected: map[string]bool{}, failed: map[string]*manualCause{}, recreate: map[string]bool{}, dependents: map[string][]string{},
	}
	differences := dbsync.Diff(source, target)
	for i := range differences {
		planner.changes[differences[i].ID] = differences[i]
	}
	for _, id := range target.Order {
		for _, dependency := range target.Objects[id].DependsOn {
			planner.dependents[dependency] = append(planner.dependents[dependency], id)
		}
	}
	for _, id := range items {
		if err := planner.choose(id); err != nil {
			return nil, err
		}
	}
	if err := planner.findRecreated(); err != nil {
		return nil, err
	}

	plan := &dbsync.Plan{Statements: planner.enumAdditions(), Skipped: planner.skipped, Added: slices.DeleteFunc(planner.added, func(id string) bool { return slices.Contains(items, id) })}
	plan.Statements = append(plan.Statements, planner.drops()...)
	plan.Statements = append(plan.Statements, planner.creations()...)
	plan.Mentioned = planner.mentioned()
	plan.Seal(source, target)
	return plan, nil
}

var identifierWord = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_$]*`)

func (s *structurePlanner) mentioned() []string {
	words := map[string]bool{}
	for id := range s.selected {
		if object := s.source.Objects[id]; object != nil && object.Kind == kindFunction {
			for _, word := range identifierWord.FindAllString(object.Definition, -1) {
				words[strings.ToLower(word)] = true
			}
		}
	}
	found := []string{}
	for _, id := range s.source.Order {
		object := s.source.Objects[id]
		if s.target.Objects[id] != nil || s.selected[id] || s.failed[id] != nil || object.Table != "" {
			continue
		}
		switch object.Kind {
		case kindTable, kindView, kindMatview, kindSequence, kindFunction:
			name, _, _ := strings.Cut(object.Name, "(")
			if words[strings.ToLower(name)] {
				found = append(found, id)
			}
		}
	}
	return found
}

// choose selects an item with everything it needs, or nothing at all when some
// of that has to be synced by hand.
func (s *structurePlanner) choose(id string) error {
	if _, ok := s.changes[id]; !ok {
		return fmt.Errorf("%s no longer differs, compare again", id)
	}
	s.attempt = nil
	cause := s.selectItem(id)
	if cause == nil {
		for _, chosen := range s.attempt {
			if chosen != id {
				s.added = append(s.added, chosen)
			}
		}
		return nil
	}
	for _, undone := range s.attempt {
		delete(s.selected, undone)
	}
	s.skipped = append(s.skipped, dbsync.SkippedItem{ID: id, Cause: cause.id, Reason: cause.reason})
	return nil
}

// manualReason returns why a difference cannot be synced, or "" when it can.
func (s *structurePlanner) manualReason(change *dbsync.Difference) string {
	if change.Manual != "" || change.Change != dbsync.ChangeAlter {
		return change.Manual
	}
	source, target := s.source.Objects[change.ID], s.target.Objects[change.ID]
	switch change.Kind {
	case kindType:
		if _, ok := enumAdditions(source, target); !ok {
			return "typeChange"
		}
	case kindTable:
		return "tableOptions"
	case kindColumn:
		if source.Detail.(columnDetail).generated != target.Detail.(columnDetail).generated {
			return "generatedColumn"
		}
	}
	return ""
}

// selectItem returns what keeps the item from being synced, or nil.
func (s *structurePlanner) selectItem(id string) *manualCause {
	if s.selected[id] {
		return nil
	}
	if cause := s.failed[id]; cause != nil {
		return cause
	}
	change := s.changes[id]
	if reason := s.manualReason(&change); reason != "" {
		s.failed[id] = &manualCause{id: id, reason: reason}
		return s.failed[id]
	}
	s.selected[id] = true
	s.attempt = append(s.attempt, id)
	if change.Change == dbsync.ChangeDrop {
		return nil
	}
	for _, needed := range s.missingFor(id) {
		if cause := s.selectItem(needed); cause != nil {
			s.failed[id] = cause
			return cause
		}
	}
	return nil
}

// missingFor lists what has to be created together with an item.
func (s *structurePlanner) missingFor(id string) []string {
	missing := []string{}
	for _, dependency := range s.sourceDependencies(id) {
		if s.target.Objects[dependency] != nil {
			continue
		}
		if object := s.source.Objects[dependency]; object.Kind == kindColumn && s.target.Objects[object.Table] == nil {
			dependency = object.Table
		}
		if dependency != id {
			missing = append(missing, dependency)
		}
	}
	if s.changes[id].Kind == kindTable {
		for _, child := range s.children(s.source, id) {
			if child.Kind == kindConstraint && strings.HasPrefix(child.Definition, "PRIMARY KEY") {
				missing = append(missing, child.ID)
			}
		}
	}
	return missing
}

func (s *structurePlanner) children(structure *dbsync.Structure, parent string) []*dbsync.Object {
	children := []*dbsync.Object{}
	for _, id := range structure.Order {
		if structure.Objects[id].Table == parent {
			children = append(children, structure.Objects[id])
		}
	}
	return children
}

// sourceDependencies includes those of a new table's columns, since the
// columns are created with it.
func (s *structurePlanner) sourceDependencies(id string) []string {
	object := s.source.Objects[id]
	dependencies := slices.Clone(object.DependsOn)
	if object.Kind == kindTable && s.target.Objects[id] == nil {
		for _, child := range s.children(s.source, id) {
			if child.Kind == kindColumn {
				dependencies = append(dependencies, child.DependsOn...)
			}
		}
	}
	return slices.DeleteFunc(dependencies, func(dependency string) bool {
		return dependency == id || s.source.Objects[dependency] == nil
	})
}

func (s *structurePlanner) isChange(id string, change dbsync.ChangeKind) bool {
	return s.selected[id] && s.changes[id].Change == change
}

// mustReplace reports whether an altered object has to be dropped first.
func (s *structurePlanner) mustReplace(id string) bool {
	if !s.isChange(id, dbsync.ChangeAlter) {
		return false
	}
	source, target := s.source.Objects[id], s.target.Objects[id]
	switch source.Kind {
	case kindMatview, kindIndex, kindConstraint, kindTrigger:
		return true
	case kindFunction:
		return !slices.Equal(source.Detail.(*relationDetail).shape, target.Detail.(*relationDetail).shape)
	case kindView:
		before, after := target.Detail.(*relationDetail).shape, source.Detail.(*relationDetail).shape
		return len(after) < len(before) || !slices.Equal(after[:len(before)], before)
	}
	return false
}

// breaks reports whether dependents of the object cannot stay in place.
func (s *structurePlanner) breaks(id string) bool {
	if s.isChange(id, dbsync.ChangeDrop) || s.mustReplace(id) {
		return true
	}
	if !s.isChange(id, dbsync.ChangeAlter) || s.changes[id].Kind != kindColumn {
		return false
	}
	before, after := s.target.Objects[id].Detail.(columnDetail), s.source.Objects[id].Detail.(columnDetail)
	return before.typeName != after.typeName || before.collation != after.collation
}

func (s *structurePlanner) findRecreated() error {
	queue := []string{}
	for _, id := range slices.Sorted(maps.Keys(s.selected)) {
		if s.breaks(id) {
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		dropped := s.isChange(id, dbsync.ChangeDrop)
		for _, dependent := range s.dependentsOf(id) {
			object := s.target.Objects[dependent]
			if s.recreate[dependent] || s.isChange(dependent, dbsync.ChangeDrop) || s.isChange(object.Table, dbsync.ChangeDrop) {
				continue
			}
			ownPart := object.Table == id || (object.Table != "" && object.Table == s.target.Objects[id].Table)
			switch {
			case object.Kind == kindView || object.Kind == kindMatview || object.Kind == kindTrigger,
				object.Kind == kindIndex && object.Table == id:
				if dropped && !s.isChange(dependent, dbsync.ChangeAlter) {
					return fmt.Errorf("%s is still used by %s; select both or keep it", id, dependent)
				}
				s.recreate[dependent] = true
				queue = append(queue, dependent)
			case dropped && !ownPart && !s.isChange(dependent, dbsync.ChangeAlter):
				return fmt.Errorf("%s is still used by %s; select both or keep it", id, dependent)
			}
		}
	}
	return nil
}

// dependentsOf includes dependents of the columns when a table is dropped.
func (s *structurePlanner) dependentsOf(id string) []string {
	dependents := slices.Clone(s.dependents[id])
	if s.target.Objects[id].Kind == kindTable {
		for _, child := range s.children(s.target, id) {
			if child.Kind == kindColumn {
				dependents = append(dependents, s.dependents[child.ID]...)
			}
		}
	}
	return dependents
}

func enumAdditions(source, target *dbsync.Object) ([]string, bool) {
	after, ok := source.Detail.([]string)
	before, wasEnum := target.Detail.([]string)
	if !ok || !wasEnum {
		return nil, false
	}
	kept := slices.DeleteFunc(slices.Clone(after), func(label string) bool { return !slices.Contains(before, label) })
	if !slices.Equal(kept, before) {
		return nil, false
	}
	statements := []string{}
	for i, label := range after {
		if slices.Contains(before, label) {
			continue
		}
		statement := "ALTER TYPE " + quoteName(source.Schema, source.Name) + " ADD VALUE " + label
		if i > 0 {
			statement += " AFTER " + after[i-1]
		} else {
			statement += " BEFORE " + before[0]
		}
		statements = append(statements, statement)
	}
	return statements, true
}

// enumAdditions run on their own first: a label cannot be used in the
// transaction that adds it.
func (s *structurePlanner) enumAdditions() []dbsync.Statement {
	statements := []dbsync.Statement{}
	for _, id := range slices.Sorted(maps.Keys(s.selected)) {
		if !s.isChange(id, dbsync.ChangeAlter) || s.changes[id].Kind != kindType {
			continue
		}
		additions, _ := enumAdditions(s.source.Objects[id], s.target.Objects[id])
		for _, sql := range additions {
			statements = append(statements, dbsync.Statement{SQL: sql, Items: []string{id}, OutsideTransaction: true})
		}
	}
	return statements
}

func (s *structurePlanner) drops() []dbsync.Statement {
	steps := map[string]*planStep{}
	for _, id := range s.target.Order {
		object := s.target.Objects[id]
		dropped := s.isChange(id, dbsync.ChangeDrop)
		if !dropped && !s.recreate[id] && !s.mustReplace(id) {
			continue
		}
		dependencies := slices.Clone(object.DependsOn)
		if object.Kind == kindTable {
			for _, child := range s.children(s.target, id) {
				dependencies = append(dependencies, child.DependsOn...)
			}
		}
		for _, dependency := range slices.Clone(dependencies) {
			if other := s.target.Objects[dependency]; other != nil && other.Kind == kindColumn {
				dependencies = append(dependencies, other.Table)
			}
		}
		steps[id] = &planStep{id: id, rank: kindRank[object.Kind], dependsOn: dependencies, statements: []string{dropStatement(object)}, risky: dropped}
	}
	ordered := orderSteps(steps)
	slices.Reverse(ordered)
	return toStatements(ordered)
}

func dropStatement(object *dbsync.Object) string {
	name := quoteName(object.Schema, object.Name)
	table := quoteName(object.Schema, object.TableName)
	switch object.Kind {
	case kindSchema:
		return "DROP SCHEMA " + quoteName("", object.Name)
	case kindType:
		if strings.HasPrefix(object.Definition, "DOMAIN") {
			return "DROP DOMAIN " + name
		}
		return "DROP TYPE " + name
	case kindSequence:
		// Dropping the owning table already removes its sequence.
		return "DROP SEQUENCE IF EXISTS " + name
	case kindTable:
		return "DROP TABLE " + name
	case kindIndex:
		return "DROP INDEX " + name
	case kindView:
		return "DROP VIEW " + name
	case kindMatview:
		return "DROP MATERIALIZED VIEW " + name
	case kindFunction:
		detail := object.Detail.(*relationDetail)
		return "DROP " + detail.routine + " " + detail.shape[1]
	case kindTrigger:
		return "DROP TRIGGER " + quoteName("", object.Name) + " ON " + table
	case kindConstraint:
		return "ALTER TABLE " + table + " DROP CONSTRAINT " + quoteName("", object.Name)
	}
	return "ALTER TABLE " + table + " DROP COLUMN " + quoteName("", object.Name)
}

// orderSteps places every step after the steps it depends on. A cycle keeps the
// order by rank, and the transaction fails if that does not work out.
func orderSteps(steps map[string]*planStep) []*planStep {
	waiting := slices.SortedFunc(maps.Values(steps), func(a, b *planStep) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.id, b.id))
	})
	ordered := make([]*planStep, 0, len(steps))
	visited := map[string]bool{}
	var visit func(step *planStep)
	visit = func(step *planStep) {
		if visited[step.id] {
			return
		}
		visited[step.id] = true
		for _, dependency := range step.dependsOn {
			if other := steps[dependency]; other != nil {
				visit(other)
				step.afterData = step.afterData || other.afterData
			}
		}
		ordered = append(ordered, step)
	}
	for _, step := range waiting {
		visit(step)
	}
	return ordered
}

func toStatements(steps []*planStep) []dbsync.Statement {
	statements := []dbsync.Statement{}
	for _, step := range steps {
		item, _, _ := strings.Cut(step.id, "\x00")
		for _, sql := range step.statements {
			statements = append(statements, dbsync.Statement{SQL: sql, Items: []string{item}, AfterData: step.afterData, Destructive: step.risky})
		}
	}
	return statements
}

func (s *structurePlanner) creations() []dbsync.Statement {
	steps := map[string]*planStep{}
	for _, id := range s.source.Order {
		if s.isChange(id, dbsync.ChangeCreate) || s.isChange(id, dbsync.ChangeAlter) {
			s.addCreation(steps, id)
		}
	}
	for _, id := range s.target.Order {
		if s.recreate[id] && steps[id] == nil && !s.isChange(id, dbsync.ChangeDrop) {
			object := s.target.Objects[id]
			steps[id] = &planStep{id: id, rank: kindRank[object.Kind], dependsOn: object.DependsOn, statements: s.createStatements(object, true)}
		}
	}
	return toStatements(orderSteps(steps))
}

func (s *structurePlanner) addCreation(steps map[string]*planStep, id string) {
	object := s.source.Objects[id]
	step := &planStep{id: id, rank: kindRank[object.Kind], dependsOn: s.sourceDependencies(id)}
	for _, dependency := range step.dependsOn {
		if other := s.source.Objects[dependency]; other.Kind == kindColumn {
			step.dependsOn = append(step.dependsOn, other.Table)
		}
	}
	steps[id] = step
	created := s.isChange(id, dbsync.ChangeCreate)
	switch {
	case created && object.Kind == kindTable:
		s.createTable(steps, step, object)
	case created && object.Kind == kindSequence:
		detail := object.Detail.(sequenceDetail)
		step.statements = []string{"CREATE SEQUENCE " + quoteName(object.Schema, object.Name) + detail.create}
		s.ownSequence(steps, object, detail)
	case !created && object.Kind == kindSequence:
		detail := object.Detail.(sequenceDetail)
		step.statements = []string{"ALTER SEQUENCE " + quoteName(object.Schema, object.Name) + detail.create}
		if detail.owned == "" {
			step.statements = append(step.statements, "ALTER SEQUENCE "+quoteName(object.Schema, object.Name)+" OWNED BY NONE")
		}
		s.ownSequence(steps, object, detail)
	case !created && object.Kind == kindColumn:
		step.statements = alterColumn(object, s.target.Objects[id].Detail.(columnDetail), object.Detail.(columnDetail))
		step.risky = s.breaks(id)
	case !created && object.Kind == kindType:
		delete(steps, id)
	default:
		step.statements = s.createStatements(object, s.recreate[id] || s.mustReplace(id))
		step.afterData = object.Kind == kindTrigger || object.Kind == kindMatview ||
			(object.Kind == kindIndex) || (object.Kind == kindConstraint && strings.HasPrefix(object.Definition, "FOREIGN KEY"))
	}
}

// ownSequence links a sequence to its column once that column exists.
func (s *structurePlanner) ownSequence(steps map[string]*planStep, sequence *dbsync.Object, detail sequenceDetail) {
	column := s.source.Objects[detail.column]
	if column == nil || (s.target.Objects[detail.column] == nil && !s.selected[detail.column] && !s.selected[column.Table]) {
		return
	}
	id := sequence.ID + "\x00owner"
	steps[id] = &planStep{id: id, rank: kindRank[kindConstraint], dependsOn: []string{sequence.ID, detail.column, column.Table},
		statements: []string{"ALTER SEQUENCE " + quoteName(sequence.Schema, sequence.Name) + " OWNED BY " + detail.owned}}
}

// createTable leaves defaults that call functions for later, because such a
// function may itself use the table.
func (s *structurePlanner) createTable(steps map[string]*planStep, step *planStep, table *dbsync.Object) {
	name := quoteName(table.Schema, table.Name)
	columns := []*dbsync.Object{}
	for _, child := range s.children(s.source, table.ID) {
		if child.Kind == kindColumn {
			columns = append(columns, child)
		}
	}
	slices.SortFunc(columns, func(a, b *dbsync.Object) int {
		return cmp.Compare(a.Detail.(columnDetail).position, b.Detail.(columnDetail).position)
	})
	definitions := make([]string, 0, len(columns))
	for _, column := range columns {
		detail := column.Detail.(columnDetail)
		functions := slices.DeleteFunc(slices.Clone(column.DependsOn), func(id string) bool { return !strings.HasPrefix(id, kindFunction+":") })
		postponed := len(functions) > 0 && !detail.generated
		definitions = append(definitions, "\t"+quoteName("", column.Name)+" "+columnDefinition(detail, !postponed))
		if postponed {
			id := table.ID + "\x00default\x00" + column.Name
			steps[id] = &planStep{id: id, rank: kindRank[kindColumn], dependsOn: append(functions, table.ID),
				statements: []string{"ALTER TABLE " + name + " ALTER COLUMN " + quoteName("", column.Name) + " SET DEFAULT " + detail.defaultExpr}}
			step.dependsOn = slices.DeleteFunc(step.dependsOn, func(id string) bool { return slices.Contains(functions, id) })
		}
	}
	detail := table.Detail.(*relationDetail)
	step.statements = []string{"CREATE " + detail.create + " " + name + " (\n" + strings.Join(definitions, ",\n") + "\n)" + detail.options}
	for _, option := range detail.rowLevel {
		step.statements = append(step.statements, "ALTER TABLE "+name+" "+option)
	}
}

func alterColumn(object *dbsync.Object, before, after columnDetail) []string {
	prefix := "ALTER TABLE " + quoteName(object.Schema, object.TableName) + " ALTER COLUMN " + quoteName("", object.Name) + " "
	statements := []string{}
	retyped := before.typeName != after.typeName || before.collation != after.collation
	dropped := before.defaultExpr != "" && (retyped || after.defaultExpr == "" || after.identity != "")
	if before.identity != "" && after.identity == "" {
		statements = append(statements, prefix+"DROP IDENTITY")
	}
	if dropped {
		statements = append(statements, prefix+"DROP DEFAULT")
	}
	if retyped {
		statement := prefix + "TYPE " + after.typeName
		if after.collation != "" {
			statement += " COLLATE " + after.collation
		}
		statements = append(statements, statement+" USING "+quoteName("", object.Name)+"::"+after.typeName)
	}
	if after.defaultExpr != "" && (dropped || before.defaultExpr != after.defaultExpr) {
		statements = append(statements, prefix+"SET DEFAULT "+after.defaultExpr)
	}
	if after.notNull && !before.notNull {
		statements = append(statements, prefix+"SET NOT NULL")
	}
	if !after.notNull && before.notNull {
		statements = append(statements, prefix+"DROP NOT NULL")
	}
	if after.identity != before.identity && after.identity != "" {
		generated := "GENERATED BY DEFAULT"
		if after.identity == "a" {
			generated = "GENERATED ALWAYS"
		}
		if before.identity == "" {
			statements = append(statements, prefix+"ADD "+generated+" AS IDENTITY")
		} else {
			statements = append(statements, prefix+"SET "+generated)
		}
	}
	return statements
}

// createStatements renders an object from its definition. With replaced set the
// target's owner, grants and comment are put back.
func (s *structurePlanner) createStatements(object *dbsync.Object, replaced bool) []string {
	name := quoteName(object.Schema, object.Name)
	table := quoteName(object.Schema, object.TableName)
	statements := []string{}
	keyword := ""
	switch object.Kind {
	case kindSchema:
		return []string{"CREATE SCHEMA " + quoteName("", object.Name)}
	case kindType:
		if domain, ok := strings.CutPrefix(object.Definition, "DOMAIN "); ok {
			return []string{"CREATE DOMAIN " + name + " AS " + domain}
		}
		return []string{"CREATE TYPE " + name + " AS " + object.Definition}
	case kindColumn:
		return []string{"ALTER TABLE " + table + " ADD COLUMN " + quoteName("", object.Name) + " " + object.Definition}
	case kindConstraint:
		return []string{"ALTER TABLE " + table + " ADD CONSTRAINT " + quoteName("", object.Name) + " " + object.Definition}
	case kindIndex:
		return []string{object.Definition}
	case kindTrigger:
		detail := object.Detail.(triggerDetail)
		statements = append(statements, detail.create)
		if state := map[string]string{"D": "DISABLE", "R": "ENABLE REPLICA", "A": "ENABLE ALWAYS"}[detail.state]; state != "" {
			statements = append(statements, "ALTER TABLE "+table+" "+state+" TRIGGER "+quoteName("", object.Name))
		}
		return statements
	case kindView:
		keyword = "VIEW " + name
		create := "CREATE OR REPLACE VIEW "
		if replaced {
			create = "CREATE VIEW "
		}
		statements = append(statements, create+name+object.Definition)
	case kindMatview:
		keyword = "MATERIALIZED VIEW " + name
		statement := "CREATE MATERIALIZED VIEW " + name + object.Definition
		if !object.Detail.(*relationDetail).populated {
			statement += "\nWITH NO DATA"
		}
		statements = append(statements, statement)
	case kindFunction:
		detail := object.Detail.(*relationDetail)
		keyword = detail.routine + " " + detail.shape[1]
		statement := object.Definition
		if detail.routine == routineAggregate {
			statement = "CREATE " + statement
			if s.target.Objects[object.ID] != nil && !replaced {
				statement = strings.Replace(statement, "CREATE ", "CREATE OR REPLACE ", 1)
			}
		}
		statements = append(statements, statement)
	}
	existing := s.target.Objects[object.ID]
	if !replaced || existing == nil {
		return statements
	}
	kept := existing.Detail.(*relationDetail)
	statements = append(statements, "ALTER "+keyword+" OWNER TO "+kept.owner)
	if object.Kind != kindFunction || slices.Equal(kept.shape, object.Detail.(*relationDetail).shape) {
		statements = append(statements, kept.grants...)
	} else {
		for _, grant := range kept.grants {
			statements = append(statements, strings.Replace(grant, kept.shape[1], object.Detail.(*relationDetail).shape[1], 1))
		}
	}
	if kept.comment != "" {
		statements = append(statements, "COMMENT ON "+keyword+" IS "+kept.comment)
	}
	return statements
}
