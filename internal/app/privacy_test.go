package app

import (
	"context"
	"github.com/open-source-life/open-source-life/internal/model"
	"strings"
	"testing"
)

func TestOperationalContentIsExcludedFromPublicTimelineAndHistory(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	item := createDocument(t, a, "public-item", "hypotheses", model.Object{"title": "Public", "status": "Draft"})
	applyOK(t, a, command("draft.save", item.ID, "", model.Object{"item_id": item.ID, "body": "PRIVATE_DRAFT_TEXT"}))
	applyOK(t, a, command("preferences.update", item.ID, "", model.Object{"internal": "PRIVATE_SETTINGS_TEXT"}))
	page, err := a.Timeline(ctx, Query{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].StreamID != "hypotheses" || strings.Contains(JSON(page), "PRIVATE_") {
		t.Fatalf("private operational content escaped: %s", JSON(page))
	}
	history, err := a.History(ctx, item.ID, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Items) != 1 || strings.Contains(JSON(history), "PRIVATE_") {
		t.Fatalf("private history escaped: %s", JSON(history))
	}
}
