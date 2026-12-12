package sqlgen

import (
	"strings"
	"testing"
)

// MEL-002: Both branches must constrain the linking type and relation.
// An exclusion filters the entire union, including userset subjects.
func TestIntersectionParentUnion(t *testing.T) {
	lookup := composableLookup()
	lookup["folder.reader"] = &RelationAnalysis{
		ObjectType: "folder", Relation: "reader",
		Capabilities: GenerationCapabilities{ListAllowed: true},
		ListStrategy: ListStrategyDirect,
	}
	plan := planWithIntersectionGroup(lookup)
	parent := &ParentRelationInfo{
		Relation: "reader", LinkingRelation: "parent", AllowedLinkingTypes: []string{"folder"},
	}
	part := IntersectionPart{ParentRelation: parent, ExcludedRelation: "banned"}
	render := func() string { return buildIntersectionPartQuery(plan, part).SQL() }
	sql := render()
	left, right, ok := strings.Cut(sql, "UNION")
	if !ok || !strings.Contains(left, "list_folder_reader_obj(") ||
		strings.Contains(left, "position('#'") || !strings.Contains(right, "position('#'") ||
		!strings.Contains(right, "list_doc_banned_obj(") || !strings.Contains(right, "up.object_id") ||
		strings.Count(sql, "child.subject_type = 'folder'") != 2 || strings.Count(sql, "'parent'") != 2 {
		t.Errorf("expected a typed semi-join, guarded fallback and outer exclusion:\n%s", sql)
	}
	parent.AllowedLinkingTypes = []string{"folder", "team"}
	if sql := render(); strings.Contains(sql, "UNION") || !strings.Contains(sql, "'team'") {
		t.Errorf("multiple parent types must keep the original predicates:\n%s", sql)
	}
	parent.AllowedLinkingTypes = []string{"folder"}
	lookup["folder.reader"].Capabilities.ListAllowed = false
	if sql := render(); strings.Contains(sql, "UNION") || strings.Contains(sql, "list_folder_reader_obj(") {
		t.Errorf("noncomposable parent requires the check fallback:\n%s", sql)
	}
}
