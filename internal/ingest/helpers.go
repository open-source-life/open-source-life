package ingest

import (
	"context"
	"io"
	"strings"
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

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
