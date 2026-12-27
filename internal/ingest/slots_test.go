package ingest

import (
	"context"
	"testing"
	"time"
)

func TestArchiveSlotsMatchExactRealRecordPositions(t *testing.T) {
	a := fixture(t)
	ctx := context.Background()

	slots, err := a.Slots(ctx, rangeQuery())
	if err != nil {
		t.Fatal(err)
	}
	// Fixture has 2 dated records (10:00, 11:00 UTC); undated is excluded.
	if len(slots) != 2 {
		t.Fatalf("expected 2 slots, got %d: %+v", len(slots), slots)
	}

	gotTimes := map[string]bool{}
	for _, s := range slots {
		gotTimes[s["stream_id"].(string)+"|"+s["start"].(string)] = true
	}
	fixtureID := StreamID("Fixture")
	for _, want := range []string{
		fixtureID + "|2026-11-23T10:00:00Z",
		fixtureID + "|2026-11-23T11:00:00Z",
	} {
		if !gotTimes[want] {
			t.Fatalf("missing expected slot %s in %+v", want, gotTimes)
		}
	}

	// Empty range returns zero slots (no fake placeholders).
	emptyQ := Query{
		Start: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
	}
	emptySlots, err := a.Slots(ctx, emptyQ)
	if err != nil {
		t.Fatal(err)
	}
	if len(emptySlots) != 0 {
		t.Fatalf("expected 0 slots in empty range, got %d", len(emptySlots))
	}
}
