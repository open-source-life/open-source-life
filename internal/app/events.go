package app

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/open-source-life/open-source-life/internal/model"
)

func (a *App) Events(ctx context.Context, after int64, limit int) (model.List[model.Event], error) {
	out := model.List[model.Event]{Items: []model.Event{}}
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var through int64
	if err := a.Store.Read().QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM events").Scan(&through); err != nil {
		return out, err
	}
	rows, err := a.Store.Read().QueryContext(ctx, "SELECT seq, json FROM events WHERE seq > ? AND seq <= ? ORDER BY seq ASC LIMIT ?", after, through, limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	last := after
	for rows.Next() {
		var seq int64
		var raw string
		if err := rows.Scan(&seq, &raw); err != nil {
			return out, err
		}
		var event model.Event
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			return out, err
		}
		event.Sequence = seq
		out.Items = append(out.Items, event)
		last = seq
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if last < through && len(out.Items) > 0 {
		cursor := strconv.FormatInt(last, 10)
		out.NextCursor = &cursor
	}
	return out, nil
}
