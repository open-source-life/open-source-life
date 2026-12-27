package mesh

import (
	"context"
	"errors"
	"testing"

	"github.com/open-source-life/open-source-life/internal/storage"
)

func TestProjectionRestart(t *testing.T) {
	ctx := context.Background()
	config := func(id string) Config {
		st, err := storage.Open(ctx, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return Config{NodeID: id, KeyDir: t.TempDir(), DB: st.DB}
	}
	src, err := New(config("src"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = src.RecordLocal(ctx, KindItemPut, "x", map[string]string{"body": "ok"}); err != nil {
		t.Fatal(err)
	}
	ops, err := src.OpsAfter(ctx, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config("dst")
	fail := errors.New("interrupted")
	cfg.ApplyOp = func(context.Context, Op) error { return fail }
	dst, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dst.Receive(ctx, ops, ""); !errors.Is(err, fail) {
		t.Fatalf("expected interruption: %v", err)
	}
	count := 0
	cfg.ApplyOp = func(context.Context, Op) error { count++; return nil }
	dst, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = dst.ReplayPending(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = dst.Receive(ctx, ops, ""); err != nil || count != 1 {
		t.Fatalf("replayed %d times: %v", count, err)
	}
}
