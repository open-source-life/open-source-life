package app

import (
	"context"
	"testing"

	"github.com/open-source-life/open-source-life/internal/processing"
)

func TestZeroSummaryAllowanceSurvivesSettingsRoundTrip(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	if got := a.ProcessingSettings(ctx, "summaries").DailyLimit; got != 12 {
		t.Fatalf("default allowance = %d", got)
	}
	if err := a.ConfigureProcessing(ctx, "summaries", processing.Settings{DailyLimit: 0}); err != nil {
		t.Fatal(err)
	}
	if got := a.ProcessingSettings(ctx, "summaries").DailyLimit; got != 0 {
		t.Fatalf("explicit zero allowance became %d", got)
	}
}
