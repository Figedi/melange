package command

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/lib/pq"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/pthm/melange/pkg/parser"
	"github.com/pthm/melange/pkg/schema"
)

type tupleMapping struct {
	materialized bool
	Schema, View string
	ViewSchema   string `yaml:"view_schema"`
	Conventions  struct{ Table, ID, Column string }
	Types        map[string]tupleTable
	Views        []tupleView
}

// MEL-008. A secondary view can combine several association tables for
// the same object type. Each source explicitly selects its direct edges.
type tupleView struct {
	Schema, View string
	Sources      []struct {
		Type       string
		tupleTable `yaml:",inline"`
	}
}
type tupleTable struct {
	Table, ID string
	Relations map[string]tupleRelation
	States    map[string]map[string][]string
	Missing   map[string]string
}
type tupleRelation struct {
	Column   string
	Reverse  bool
	Constant *string
	When     map[string]tupleBool
}

// Do not accept YAML 1.1 strings such as "on" as permission switches.
type tupleBool bool

func (b *tupleBool) UnmarshalYAML(node *yaml.Node) error {
	if node.ShortTag() != "!!bool" {
		return fmt.Errorf("expected boolean tuple predicate")
	}
	var v bool
	if err := node.Decode(&v); err != nil {
		return err
	}
	*b = tupleBool(v)
	return nil
}

func init() {
	var path, output, dsn string
	cmd := &cobra.Command{Use: "tuples", Short: "Generate a PostgreSQL tuple view from direct relations", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		data, err := os.ReadFile(configPath)
		if err != nil {
			return fmt.Errorf("read tuple mapping config: %w", err)
		}
		m, err := readMapping(data)
		if err != nil {
			return err
		}
		defs, err := parser.ParseSchema(resolveString(path, cfg.Schema))
		if err != nil {
			return err
		}
		var db *sql.DB
		if dsn != "" {
			db, err = sql.Open("postgres", dsn)
			if err != nil {
				return err
			}
			defer db.Close()
		}
		view, err := m.generate(cmd.Context(), defs, db)
		if err != nil {
			return err
		}
		if output == "-" {
			_, err = fmt.Fprint(cmd.OutOrStdout(), view)
			return err
		}
		return os.WriteFile(output, []byte(view), 0644)
	}}
	cmd.Flags().StringVar(&path, "schema", "", "OpenFGA schema path")
	cmd.Flags().StringVar(&output, "output", "-", "SQL file or - for stdout")
	cmd.Flags().StringVar(&dsn, "dsn", "", "PostgreSQL connection for foreign key discovery")
	generateCmd.AddCommand(cmd)
}

// Preserve empty maps and reject misspellings that could broaden a selection.
func readMapping(data []byte) (tupleMapping, error) {
	var root struct{ Mapping yaml.Node }
	var m tupleMapping
	if err := yaml.Unmarshal(data, &root); err != nil {
		return m, err
	}
	// A null selection must never silently become automatic discovery.
	pending := []*yaml.Node{&root.Mapping}
	for len(pending) > 0 {
		node := pending[0]
		pending = pending[1:]
		if node.Kind == yaml.AliasNode || node.ShortTag() == "!!null" {
			return m, fmt.Errorf("mapping requires explicit values, use {} for empty mappings")
		}
		pending = append(pending, node.Content...)
	}
	raw, err := yaml.Marshal(&root.Mapping)
	if err != nil {
		return m, err
	}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	if err = d.Decode(&m); err != nil {
		return m, err
	}
	if len(m.Types) == 0 {
		return m, fmt.Errorf("mapping.types is required")
	}
	return m, nil
}

var tupleName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

func (m tupleMapping) table(name string) tupleTable {
	t := m.Types[name]
	t.Table = cmp.Or(t.Table, strings.ReplaceAll(cmp.Or(m.Conventions.Table, "{type}"), "{type}", name))
	t.ID = cmp.Or(t.ID, strings.ReplaceAll(cmp.Or(m.Conventions.ID, "{table}_id"), "{table}", t.Table))
	return t
}

func (m tupleMapping) generate(ctx context.Context, defs []schema.TypeDefinition, db *sql.DB) (string, error) {
	m.Schema = cmp.Or(m.Schema, "public")
	m.ViewSchema = cmp.Or(m.ViewSchema, m.Schema)
	m.View = cmp.Or(m.View, "melange_tuples")
	parts, err := m.branches(ctx, defs, db)
	if err != nil {
		return "", err
	}
	views := map[string]bool{}
	var out strings.Builder
	emit := func(namespace, name string, parts []string) error {
		if !tupleName.MatchString(namespace) || !tupleName.MatchString(name) || views[namespace+"."+name] || len(parts) == 0 {
			return fmt.Errorf("invalid, duplicate or empty tuple view %q.%q", namespace, name)
		}
		views[namespace+"."+name] = true
		fmt.Fprintf(&out, "CREATE OR REPLACE VIEW %s.%s AS\n%s;\n", pq.QuoteIdentifier(namespace), pq.QuoteIdentifier(name), strings.Join(parts, "\nUNION ALL\n"))
		return nil
	}
	if err := emit(m.ViewSchema, m.View, parts); err != nil {
		return "", err
	}
	for _, view := range m.Views {
		// MEL-009. One materialization for all projections of a repeated
		// association source, including projections into different types.
		scans := map[string]int{}
		for _, src := range view.Sources {
			scans[src.Table] += len(src.Relations)
			if src.States != nil || src.Missing != nil {
				scans[src.Table]++
			}
		}
		var branches, sources []string
		for _, table := range slices.Sorted(maps.Keys(scans)) {
			if scans[table] > 1 {
				q := pq.QuoteIdentifier
				sources = append(sources, fmt.Sprintf("%s AS MATERIALIZED (SELECT * FROM %s.%s)", q(table), q(view.Schema), q(table)))
			}
		}
		for _, src := range view.Sources {
			if src.Table == "" || src.ID == "" || (len(src.Relations) == 0 && len(src.States) == 0 && len(src.Missing) == 0) {
				return "", fmt.Errorf("%s: explicit source table, id and edges required", view.View)
			}
			for _, edge := range src.Relations {
				if edge.Reverse {
					return "", fmt.Errorf("%s: secondary views require forward relations", view.View)
				}
			}
			local := tupleMapping{materialized: scans[src.Table] > 1, Schema: view.Schema, Conventions: m.Conventions, Types: map[string]tupleTable{src.Type: src.tupleTable}}
			// Explicit sources can be views, which have no foreign key catalog.
			p, err := local.branches(ctx, defs, nil)
			if err != nil {
				return "", fmt.Errorf("%s: %w", view.View, err)
			}
			branches = append(branches, p...)
		}
		if len(sources) > 0 && len(branches) > 0 {
			branches[0] = "WITH " + strings.Join(sources, ",\n") + "\n" + branches[0]
		}
		if err := emit(view.Schema, view.View, branches); err != nil {
			return "", err
		}
	}
	return out.String(), nil
}

func (m tupleMapping) branches(ctx context.Context, defs []schema.TypeDefinition, db *sql.DB) ([]string, error) {
	for _, name := range []string{m.Schema} {
		if !tupleName.MatchString(name) {
			return nil, fmt.Errorf("invalid SQL identifier %q", name)
		}
	}
	types := map[string]map[string][]schema.SubjectTypeRef{}
	for _, def := range defs {
		types[def.Name] = map[string][]schema.SubjectTypeRef{}
		for _, r := range def.Relations {
			types[def.Name][r.Name] = r.SubjectTypeRefs
		}
	}
	var parts []string

	for _, name := range slices.Sorted(maps.Keys(m.Types)) {
		t := m.table(name)
		if types[name] == nil {
			return nil, fmt.Errorf("unknown mapped type %q", name)
		}
		if !tupleName.MatchString(t.Table) || !tupleName.MatchString(t.ID) {
			return nil, fmt.Errorf("%s: invalid table or ID", name)
		}
		names := slices.Sorted(maps.Keys(t.Relations))
		if t.States != nil || t.Missing != nil {
			part, err := m.selectStates(name, t, types[name])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			parts = append(parts, part)
		}
		if t.Relations == nil && t.States == nil && t.Missing == nil {
			names = slices.Sorted(maps.Keys(types[name]))
		}
		for _, rel := range names {
			refs := types[name][rel]
			if len(refs) == 0 && t.Relations == nil {
				continue
			}
			if len(refs) != 1 || refs[0].Relation != "" || refs[0].Wildcard {
				return nil, fmt.Errorf("%s.%s: expected one direct subject type", name, rel)
			}
			part, err := m.selectRelation(ctx, db, name, rel, refs[0].Type)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", name, rel, err)
			}
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("no direct relations selected")
	}
	return parts, nil
}

func (m tupleMapping) sourceName(table string) string {
	if m.materialized {
		return pq.QuoteIdentifier(table)
	}
	return pq.QuoteIdentifier(m.Schema) + "." + pq.QuoteIdentifier(table)
}

// selectRelation emits one branch of the view. A reverse edge uses the
// subject's row as the source, so discovery and projection both swap ends.
func (m tupleMapping) selectRelation(ctx context.Context, db *sql.DB, object, rel, subject string) (string, error) {
	source, target := m.table(object), m.table(subject)
	edge := source.Relations[rel]
	q := pq.QuoteIdentifier
	objectID := q(source.ID)
	var subjectID string
	if edge.Constant != nil {
		if edge.Column != "" || edge.Reverse {
			return "", fmt.Errorf("constant cannot be combined with column or reverse")
		}
		id := *edge.Constant
		if strings.TrimSpace(id) == "" || id == "*" || strings.ContainsAny(id, "#\x00") {
			return "", fmt.Errorf("invalid constant subject ID %q", id)
		}
		subjectID = pq.QuoteLiteral(id)
	} else {
		key := rel
		if edge.Reverse {
			source, target = target, source
			if !tupleName.MatchString(source.Table) || !tupleName.MatchString(source.ID) {
				return "", fmt.Errorf("invalid subject table or ID")
			}
			key = object
		}
		col := edge.Column
		if db != nil {
			var err error
			col, err = m.foreignKey(ctx, db, source, target, col)
			if err != nil {
				return "", err
			}
		} else if col == "" {
			col = strings.ReplaceAll(cmp.Or(m.Conventions.Column, "{relation}_id"), "{relation}", key)
		}
		if !tupleName.MatchString(col) {
			return "", fmt.Errorf("invalid column %q", col)
		}
		subjectID = q(col)
		if edge.Reverse {
			subjectID, objectID = q(source.ID), subjectID
		}
	}
	if edge.When != nil && len(edge.When) == 0 {
		return "", fmt.Errorf("empty boolean condition")
	}
	var predicate strings.Builder
	for _, col := range slices.Sorted(maps.Keys(edge.When)) {
		if !tupleName.MatchString(col) {
			return "", fmt.Errorf("invalid boolean condition column %q", col)
		}
		fmt.Fprintf(&predicate, " AND %s IS %t", q(col), edge.When[col])
	}
	return fmt.Sprintf(`SELECT %s::text AS subject_type, %s::text AS subject_id,
       %s::text AS relation, %s::text AS object_type, %s::text AS object_id
FROM %s
WHERE %s::text NOT IN ('', '*') AND %s::text NOT IN ('', '*')%s`, pq.QuoteLiteral(subject), subjectID, pq.QuoteLiteral(rel), pq.QuoteLiteral(object), objectID, m.sourceName(source.Table), subjectID, objectID, predicate.String()), nil
}

func (m tupleMapping) foreignKey(ctx context.Context, db *sql.DB, from, to tupleTable, column string) (string, error) {
	var matches pq.StringArray
	err := db.QueryRowContext(ctx, `
SELECT array_agg(DISTINCT a.attname::text)
FROM pg_catalog.pg_constraint c
JOIN pg_catalog.pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=c.conkey[1]
JOIN pg_catalog.pg_attribute b ON b.attrelid=c.confrelid AND b.attnum=c.confkey[1]
WHERE c.contype='f' AND c.convalidated AND cardinality(c.conkey)=1
AND c.conrelid=to_regclass(format('%I.%I',$1::text,$2::text))
AND c.confrelid=to_regclass(format('%I.%I',$1::text,$3::text))
AND b.attname=$4 AND ($5::text='' OR a.attname::text=$5)
`, m.Schema, from.Table, to.Table, to.ID, column).Scan(&matches)
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("expected one matching foreign key to %s.%s, found %d", to.Table, to.ID, len(matches))
	}
	return matches[0], nil
}

// MEL-006. Explicit column values supply wildcard facts, never a subject ID.
// A single lateral projection keeps the number of source scans independent
// of the number of states. Only an explicit missing mapping matches NULL.
func (m tupleMapping) selectStates(name string, t tupleTable, relations map[string][]schema.SubjectTypeRef) (string, error) {
	var rows []string
	seen := make(map[string]bool)
	add := func(rel, predicate string) error {
		refs := relations[rel]
		if len(refs) != 1 || !refs[0].Wildcard || refs[0].Relation != "" || seen[rel] {
			return fmt.Errorf("%s must map a unique direct wildcard relation", rel)
		}
		seen[rel] = true
		rows = append(rows, fmt.Sprintf("(%s,%s,%s)", pq.QuoteLiteral(refs[0].Type), pq.QuoteLiteral(rel), predicate))
		return nil
	}
	for _, rel := range slices.Sorted(maps.Keys(t.Missing)) {
		col := t.Missing[rel]
		if !tupleName.MatchString(col) {
			return "", fmt.Errorf("invalid nullable column %q", col)
		}
		if err := add(rel, "src."+pq.QuoteIdentifier(col)+" IS NULL"); err != nil {
			return "", err
		}
	}
	for _, column := range slices.Sorted(maps.Keys(t.States)) {
		edges := t.States[column]
		if !tupleName.MatchString(column) || len(edges) == 0 {
			return "", fmt.Errorf("invalid state column %q", column)
		}
		for _, rel := range slices.Sorted(maps.Keys(edges)) {
			if len(edges[rel]) == 0 {
				return "", fmt.Errorf("empty states for %s", rel)
			}
			values := make([]string, len(edges[rel]))
			for i, v := range edges[rel] {
				if strings.ContainsRune(v, 0) || v == "" {
					return "", fmt.Errorf("invalid state for %s", rel)
				}
				values[i] = pq.QuoteLiteral(v)
			}
			if err := add(rel, fmt.Sprintf("src.%s::text IN (%s)", pq.QuoteIdentifier(column), strings.Join(values, ","))); err != nil {
				return "", err
			}
		}
	}
	if len(rows) == 0 {
		return "", fmt.Errorf("empty states mapping")
	}
	return fmt.Sprintf(`SELECT fact.subject_type, '*'::text AS subject_id, fact.relation, %s::text AS object_type, src.%s::text AS object_id
FROM %s src CROSS JOIN LATERAL (VALUES
  %s
) fact(subject_type,relation,active)
WHERE fact.active AND src.%s::text NOT IN ('', '*')`, pq.QuoteLiteral(name), pq.QuoteIdentifier(t.ID), m.sourceName(t.Table), strings.Join(rows, ",\n  "), pq.QuoteIdentifier(t.ID)), nil
}
