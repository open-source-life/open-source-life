package app

import (
	"context"
	"testing"

	"github.com/open-source-life/open-source-life/internal/model"
)

func TestHypothesisContractTransitions(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	body := "Observations\n\n- Baseline: 10\n- Experiment: 14"
	hypothesis := applyOK(t, a, command("item.create", "hypothesis-confirmed", "", model.Object{
		"stream_id":          "hypotheses",
		"definition_version": 1,
		"fields": model.Object{
			"title":      "A focused test improves retention",
			"status":     "Draft",
			"action":     "Run the focused test",
			"metric":     "Retained results",
			"inference":  "Compare with the baseline",
			"start_date": "2026-11-26",
			"end_date":   "2026-12-03",
		},
		"body": body,
	})).Item
	if hypothesis.Body != body {
		t.Fatal("hypothesis Markdown body was not retained")
	}

	_, err := a.Apply(ctx, command("status.change", hypothesis.ID, hypothesis.Revision, model.Object{"status": "Testing"}))
	requireCode(t, err, "invalid_transition")

	move := func(item *model.Item, status string) *model.Item {
		t.Helper()
		return applyOK(t, a, command("status.change", item.ID, item.Revision, model.Object{"status": status})).Item
	}
	for _, status := range []string{"Action", "Draft", "Action", "Testing", "Action", "Testing", "Inference", "Testing", "Inference", "Confirmed"} {
		hypothesis = move(hypothesis, status)
	}
	_, err = a.Apply(ctx, command("status.change", hypothesis.ID, hypothesis.Revision, model.Object{"status": "Testing"}))
	requireCode(t, err, "invalid_transition")

	refuted := createDocument(t, a, "hypothesis-refuted", "hypotheses", model.Object{"title": "A refuted hypothesis", "status": "Draft"})
	for _, status := range []string{"Action", "Testing", "Inference", "Refuted"} {
		refuted = move(refuted, status)
	}
	_, err = a.Apply(ctx, command("status.change", refuted.ID, refuted.Revision, model.Object{"status": "Inference"}))
	requireCode(t, err, "invalid_transition")
}
