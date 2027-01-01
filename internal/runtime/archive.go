package runtime

import (
	"context"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
)

const metaLastSourceGenKey = "last_source_generation"

func observeArchive(ctx context.Context, a *app.App, archive *ingest.Archive, bridge *ArchiveBridge) {
	lastGen := a.Meta(ctx, metaLastSourceGenKey)
	// Briefly yield on boot so initial HTTP/UI startup hits zero SQLite contention.
	initTimer := time.NewTimer(750 * time.Millisecond)
	select {
	case <-ctx.Done():
		initTimer.Stop()
		return
	case <-initTimer.C:
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if generation, err := archive.Generation(ctx); err == nil && generation != "" && generation != lastGen {
			lastGen = generation
			_ = a.SetMeta(ctx, metaLastSourceGenKey, generation)
			_ = a.ObserveSource(ctx, generation)
			if bridge != nil {
				_, _ = bridge.PublishChanges(ctx)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
