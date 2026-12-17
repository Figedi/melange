package command

import (
	"strings"
	"testing"

	"github.com/pthm/melange/pkg/parser"
)

func TestTupleMapping(t *testing.T) {
	defs, err := parser.ParseSchemaString(`model
 schema 1.1
type user
type team
 relations
  define admin: [user]
type document
 relations
  define owner: [user]
  define parent: [team]
  define read: owner
  define edit: admin from parent
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, config, want string }{
		{"defaults", "{}", "\"document_id\"::text"},
		{"subset", "{table: docs, id: pk, relations: {owner: {column: creator}}}", "\"creator\"::text"},
		{"unknown", "{relations: {missing: {}}}", ""},
		{"computed", "{relations: {edit: {}}}", ""},
		{"invalid", "{id: 'unsafe;'}", ""},
		{"empty", "{relations: {}}", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, err := readMapping([]byte("mapping:\n  view_schema: portal\n  view: mapped_tuples\n  types:\n    team: {relations: {}}\n    document: " + test.config))
			if err != nil {
				t.Fatal(err)
			}
			view, err := m.generate(t.Context(), defs, nil)
			if test.want == "" {
				if err == nil {
					t.Fatalf("unexpected view %s", view)
				}
				return
			}
			if err != nil || !strings.Contains(view, test.want) || !strings.Contains(view, `"portal"."mapped_tuples"`) || strings.Contains(view, "admin") || strings.Contains(view, "UNION ALL") != (test.name == "defaults") {
				t.Fatalf("%v: %s", err, view)
			}
		})
	}
	if _, err := readMapping([]byte("mapping: {types: {document: {relation: {}}}}")); err == nil {
		t.Fatal("accepted misspelled field")
	}
}

func TestReverseAndConstantTuples(t *testing.T) {
	defs, err := parser.ParseSchemaString(`model
 schema 1.1
type organization
type document
 relations
  define parent: [team]
type team
 relations
  define documents: [document]
  define organization: [organization]
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, relations, want string }{
		{"reverse", "documents: {reverse: true, column: owner_id}", `SELECT 'document'::text AS subject_type, "pk"::text AS subject_id,
       'documents'::text AS relation, 'team'::text AS object_type, "owner_id"::text AS object_id
FROM "public"."docs"
WHERE "pk"::text NOT IN ('', '*') AND "owner_id"::text NOT IN ('', '*')`},
		{"conventional", "documents: {reverse: true}", `"team_id"::text AS object_id`},
		{"constant", "organization: {constant: \"O'Brien\"}", `SELECT 'organization'::text AS subject_type, 'O''Brien'::text AS subject_id,
       'organization'::text AS relation, 'team'::text AS object_type, "team_id"::text AS object_id
FROM "public"."team"`},
		{"wildcard", "organization: {constant: '*'}", ""},
		{"userset", "organization: {constant: 'org#admin'}", ""},
		{"empty ID", "organization: {constant: ''}", ""},
		{"constant with column", "organization: {constant: org, column: foo}", ""},
		{"constant with reverse", "organization: {constant: org, reverse: true}", ""},
		{"invalid reverse column", "documents: {reverse: true, column: 'foo;'}", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, err := readMapping([]byte(`mapping:
  types:
    document: {table: docs, id: pk, relations: {}}
    team:
      relations:
        ` + test.relations))
			if err != nil {
				t.Fatal(err)
			}
			view, err := m.generate(t.Context(), defs, nil)
			if test.want == "" {
				if err == nil {
					t.Fatalf("unexpected view %s", view)
				}
			} else if err != nil || !strings.Contains(view, test.want) {
				t.Fatalf("%v: %s", err, view)
			}
		})
	}
}

func TestStateMapping(t *testing.T) {
	defs, err := parser.ParseSchemaString(`model
 schema 1.1
type user
type ticket
 relations
  define owner: [user]
  define open: [user:*]
  define closed: [user:*]
  define read: open and owner
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		states string
		ok     bool
	}{
		{`{status: {closed: ["Won't fix", Done], open: [Pending]}}`, true},
		{"{status: {owner: [Open]}}", false}, {"{status: {read: [Open]}}", false},
		{"{status: {unknown: [Open]}}", false}, {"{status: {open: []}}", false},
		{"{'bad;': {open: [Open]}}", false}, {"{a: {open: [a]}, b: {open: [b]}}", false},
		{"{}", false},
	} {
		m, err := readMapping([]byte("mapping: {types: {ticket: {states: " + tc.states + "}}}"))
		if err != nil {
			t.Fatal(err)
		}
		sql, err := m.generate(t.Context(), defs, nil)
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v %s", tc.states, err, sql)
		}
		if tc.ok && (strings.Count(sql, "FROM ") != 1 || !strings.Contains(sql, "'Won''t fix'") || strings.Contains(sql, "owner")) {
			t.Fatal(sql)
		}
	}
}

func TestMissingMapping(t *testing.T) {
	defs, err := parser.ParseSchemaString(`model
 schema 1.1
type user
type ticket
 relations
  define owner: [user]
  define vacant: [user:*]
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"vacant: owner_id", "owner: owner_id", "vacant: 'bad;'"} {
		m, err := readMapping([]byte("mapping: {types: {ticket: {missing: {" + item + "}}}}"))
		if err != nil {
			t.Fatal(err)
		}
		sql, err := m.generate(t.Context(), defs, nil)
		if item == "vacant: owner_id" {
			if err != nil || !strings.Contains(sql, `src."owner_id" IS NULL`) {
				t.Fatalf("%v %s", err, sql)
			}
		} else if err == nil {
			t.Fatalf("accepted %s", item)
		}
	}
}
