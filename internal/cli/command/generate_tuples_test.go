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
