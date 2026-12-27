package contracts

import (
	"github.com/open-source-life/open-source-life/internal/model"
	"testing"
)

func TestLocalSchemaBoundary(t *testing.T) {
	for _, ref := range []string{"https://example.com/schema", "../secret", "document.v1/../../secret", "file:///etc/passwd", "unknown.v1"} {
		if _, err := Schema(ref); err == nil {
			t.Fatalf("accepted unsafe/unknown ref %q", ref)
		}
	}
	if _, err := Schema("document.v1"); err != nil {
		t.Fatal(err)
	}
}

func TestDeclarativeExtensionAndBehaviorBoundary(t *testing.T) {
	defs, err := Defaults()
	if err != nil {
		t.Fatal(err)
	}
	var document model.Definition
	for _, d := range defs {
		if d.ID == "hypotheses" {
			document = d
		}
	}
	document.ID = "another.collection"
	document.Label = "Another collection"
	document.Display.Renderer = "future-renderer"
	if err := ValidateDefinition(document); err != nil {
		t.Fatalf("ordinary extension rejected: %v", err)
	}
	document.Behaviors = append(document.Behaviors, model.Behavior{Kind: "exec", Version: 1})
	if err := ValidateDefinition(document); err == nil {
		t.Fatal("executable behavior accepted")
	}
}

func TestDefinitionRejectsInconsistentTransitionsAndSourceEditing(t *testing.T) {
	defs, err := Defaults()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range defs {
		if d.ID == "hypotheses" {
			for i, b := range d.Behaviors {
				if b.Kind == "status" {
					d.Behaviors[i].Transitions["Confirmed"] = []string{"Undefined"}
				}
			}
			if err := ValidateDefinition(d); err == nil {
				t.Fatal("unknown status destination accepted")
			}
		}
		if d.ID == "observations" {
			d.Fields[0].Editable = true
			if err := ValidateDefinition(d); err == nil {
				t.Fatal("source-owned field made editable")
			}
		}
	}
}
