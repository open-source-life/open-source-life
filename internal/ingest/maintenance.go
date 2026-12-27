package ingest

import "context"

// IndexStep is shared by the durable runner and command-line maintenance.
func (a *Archive) IndexStep(ctx context.Context) (int, error) {
	if a.records == nil {
		return 0, a.RefreshOverviewStatistics(ctx)
	}
	complete, err := a.indexState(ctx, "complete")
	if err != nil {
		return 0, err
	}
	if complete != "true" {
		if err := a.BuildSearchIndex(ctx, nil); err != nil {
			return 0, err
		}
	}
	overview, err := a.indexState(ctx, "overview_complete")
	if err != nil {
		return 0, err
	}
	if overview != "true" {
		if err := a.BuildOverviewCache(ctx, nil); err != nil {
			return 0, err
		}
	}
	n, err := a.SyncSearchIndex(ctx)
	if err != nil {
		return n, err
	}
	return n, a.RefreshOverviewStatistics(ctx)
}
