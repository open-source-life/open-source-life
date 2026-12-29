package ingest

import "strings"

func quoteIdentifier(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func values(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	if s, ok := v.(string); ok {
		return []any{s}
	}
	return nil
}
