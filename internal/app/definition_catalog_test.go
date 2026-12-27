package app

import (
	"context"
	"testing"

	"github.com/open-source-life/open-source-life/internal/model"
)

func TestCollectorCatalogRefreshPreservesHistoricalDefinitions(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	d := model.Definition{ID: "archive.fixture", DefinitionVersion: 1, Label: "Fixture", SchemaRef: "archive.record.v1", Origin: "imported", Fields: []model.Field{}, Filters: []string{}, Capabilities: []string{"read"}, Behaviors: []model.Behavior{}, Display: model.Display{Renderer: "structured"}}
	if err := a.StoreDefinition(ctx, d); err != nil {
		t.Fatal(err)
	}
	old, err := a.Definition(ctx, d.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	d.Label = "Fixture · Transactions"
	d.Metrics = []model.MetricDefinition{{Key: "amount", Label: "Spending", Unit: "USD", Group: "ledger", Aggregate: "sum"}}
	if err := a.StoreDefinition(ctx, d); err != nil {
		t.Fatal(err)
	}
	current, err := a.Definition(ctx, d.ID, 0, "")
	if err != nil || len(current.Metrics) != 1 || current.Label != d.Label || current.Revision == old.Revision {
		t.Fatalf("catalog did not advance: %+v %v", current, err)
	}
	historical, err := a.Definition(ctx, d.ID, 0, old.Revision)
	if err != nil || historical.Label != old.Label || len(historical.Metrics) != 0 {
		t.Fatalf("historical definition changed: %+v %v", historical, err)
	}
	count := rowCount(t, a, "definitions")
	if err := a.StoreDefinition(ctx, d); err != nil {
		t.Fatal(err)
	}
	if rowCount(t, a, "definitions") != count {
		t.Fatal("unchanged catalog created duplicate revisions")
	}
}

func TestStartupPrunesRetiredDefaultAuthoredHeadsOnly(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()

	// Seed a retired bundled default authored stream (hlc='', not in contracts.Defaults()).
	retired := model.Definition{
		ID: "issues", DefinitionVersion: 1, Label: "Issues", SchemaRef: "issue.v1", Origin: "authored",
		Fields: []model.Field{{Path: "title", Label: "Title", Type: "string", Editable: true}},
		Capabilities: []string{"list", "create"},
		Display: model.Display{Renderer: "markdown", TitleField: "title"},
	}
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	retired, err = storeDefinitionTx(ctx, tx, retired, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Keep both an imported collector stream and a user-created authored extension.
	imported := model.Definition{
		ID: "archive.fixture", DefinitionVersion: 1, Label: "Fixture", SchemaRef: "archive.record.v1", Origin: "imported",
		Fields: []model.Field{}, Filters: []string{}, Capabilities: []string{"read"}, Behaviors: []model.Behavior{},
		Display: model.Display{Renderer: "structured"},
	}
	if err := a.StoreDefinition(ctx, imported); err != nil {
		t.Fatal(err)
	}
	custom := model.Definition{
		ID: "custom-journal", DefinitionVersion: 1, Label: "Journal", SchemaRef: "document.v1", Origin: "authored",
		Fields: []model.Field{{Path: "title", Label: "Title", Type: "string", Editable: true, Required: true}},
		Capabilities: []string{"list", "create"},
		Behaviors: []model.Behavior{{Kind: "document", Version: 1}},
		Display: model.Display{Renderer: "markdown", TitleField: "title"},
	}
	applyOK(t, a, command("definition.update", custom.ID, "", object(custom)))

	// Re-open the app on the same store (simulating an upgrade after removing a bundled stream).
	restarted, err := New(ctx, a.Store, "local")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := restarted.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range reg.Streams {
		ids[s.ID] = true
	}
	if ids["issues"] {
		t.Fatal("retired bundled default stream remained in active registry")
	}
	if !ids["archive.fixture"] {
		t.Fatal("imported stream was unexpectedly pruned")
	}
	if !ids["custom-journal"] {
		t.Fatal("user-authored custom stream was unexpectedly pruned")
	}
	if !ids["hypotheses"] || !ids["time_entries"] {
		t.Fatal("bundled default streams missing after restart")
	}
	if hist, err := restarted.Definition(ctx, "issues", 0, retired.Revision); err != nil || hist.ID != "issues" {
		t.Fatalf("historical definition must remain readable by revision: %+v %v", hist, err)
	}
}
