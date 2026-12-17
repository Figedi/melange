package parser

import (
	"encoding/json"
	"testing"
)

func TestParseModelJSON(t *testing.T) {
	const input = `model
 schema 1.1
type user
type team
 relations
  define member: [user]
  define read: `
	data, err := ParseModelJSON(input + "member")
	if err != nil {
		t.Fatal(err)
	}
	var model struct {
		Types []struct {
			Relations map[string]struct {
				Ref struct{ Relation string } `json:"computedUserset"`
			} `json:"relations"`
		} `json:"type_definitions"`
	}
	if err := json.Unmarshal(data, &model); err != nil || len(model.Types) != 2 || model.Types[1].Relations["read"].Ref.Relation != "member" {
		t.Fatalf("invalid model %s: %v", data, err)
	}
	if _, err := ParseModelJSON(input + "missing"); err == nil {
		t.Fatal("unresolved reference")
	}
}
