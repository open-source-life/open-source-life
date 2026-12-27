package app

import (
	"context"
	"database/sql"
	"errors"
	"github.com/open-source-life/open-source-life/internal/model"
)

// ObserveSource emits only a resumable invalidation after a committed source
// checkpoint changes. It contains no source content and is excluded from exports.
func (a *App) ObserveSource(ctx context.Context, generation string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='observed_archive_generation'").Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if old == generation {
		return nil
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO meta VALUES('observed_archive_generation',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", generation); err != nil {
		return err
	}
	if old != "" {
		if err = saveEvent(ctx, tx, model.Event{ID: "source-checkpoint:" + ID(), ItemID: "archive", Revision: generation, Kind: "source.changed", EventTime: Now()}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if old != "" {
		a.Notify()
	}
	return nil
}
