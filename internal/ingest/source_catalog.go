package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/open-source-life/open-source-life/internal/model"
	"sort"
	"strings"
)

type sourceCatalog struct {
	sources         map[string]string
	recordSourceIDs map[string]bool
	definitions     []model.Definition
}

func (a *Archive) sourceCatalog() *sourceCatalog {
	if v := a.registry.Load(); v != nil {
		return v
	}
	return &sourceCatalog{}
}
func (a *Archive) RefreshSources(ctx context.Context) error { return a.loadDefinitions(ctx) }

// HasSource reports whether source is already present in the cached source catalog.
func (a *Archive) HasSource(source string) bool {
	if source == "" {
		return true
	}
	_, ok := a.sourceCatalog().sources[StreamID(source)]
	return ok
}

// RawSourceNames discovers input sources independently of derived Timeline lanes.
func (a *Archive) RawSourceNames(ctx context.Context) ([]string, error) {
	names := []string{}
	if a.records == nil {
		return names, nil
	}
	last := ""
	for {
		var name string
		err := a.records.QueryRowContext(ctx, "SELECT source FROM records WHERE source>? ORDER BY source LIMIT 1", last).Scan(&name)
		if err == sql.ErrNoRows {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
		names = append(names, name)
		last = name
	}
}

// The compact daily inventory keeps columns available even on days without data.
// Collector adapters declare measurements in their projection; no UI source switch is needed.
func (a *Archive) loadMetricDefinitions(ctx context.Context, catalog *sourceCatalog) error {
	if a.index == nil || a.records == nil {
		return nil
	}
	var exists int
	if err := a.index.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name='overview_daily'").Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return nil
	}
	rows, err := a.index.QueryContext(ctx, "SELECT source,metric,unit,grp,method,min(sample) FROM overview_daily WHERE metric<>'' GROUP BY source,metric,unit,grp,method ORDER BY source,metric,unit,grp,method")
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[string]*model.Definition{}
	for i := range catalog.definitions {
		byID[catalog.definitions[i].ID] = &catalog.definitions[i]
	}
	seen := map[string]bool{}
	for rows.Next() {
		var source, sample string
		var metric model.MetricDefinition
		if err = rows.Scan(&source, &metric.Key, &metric.Unit, &metric.Group, &metric.Aggregate, &sample); err != nil {
			return err
		}
		d := byID[StreamID(source)]
		if d == nil {
			continue
		}
		for _, calculation := range d.Calculations {
			if calculation.ID == "preferred-source-per-day" {
				metric.Group = "preferred"
			}
		}
		identity := d.ID + "|" + metric.Key + "|" + metric.Unit + "|" + metric.Group
		if seen[identity] {
			continue
		}
		seen[identity] = true
		metric.Label = strings.ReplaceAll(metric.Key, "_", " ")
		var raw string
		if a.records.QueryRowContext(ctx, "SELECT data FROM timeline_index WHERE key=?", strings.TrimPrefix(sample, "record:")).Scan(&raw) == nil {
			var projection struct {
				Metrics []model.MetricDefinition `json:"metrics"`
			}
			if json.Unmarshal([]byte(raw), &projection) == nil {
				for _, value := range projection.Metrics {
					if value.Key == metric.Key && value.Unit == metric.Unit && value.Label != "" {
						metric.Label = value.Label
						break
					}
				}
			}
		}
		d.Metrics = append(d.Metrics, metric)
	}
	for _, d := range byID {
		sort.Slice(d.Metrics, func(i, j int) bool {
			return d.Metrics[i].Key+d.Metrics[i].Unit+d.Metrics[i].Group < d.Metrics[j].Key+d.Metrics[j].Unit+d.Metrics[j].Group
		})
	}
	return rows.Err()
}
