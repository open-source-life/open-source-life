package runtime

import (
	"context"
	"time"

	"github.com/open-source-life/open-source-life/internal/app"
	"github.com/open-source-life/open-source-life/internal/ingest"
)

func observeArchive(ctx context.Context, a *app.App, archive *ingest.Archive, bridge *ArchiveBridge) {
	lastGen := ""
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if generation, err := archive.Generation(ctx); err == nil && generation != "" && generation != lastGen {
			lastGen = generation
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
