package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/mesh"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/storage"
)

func testApp(t *testing.T, mode string) (*App, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	a := reopenApp(t, dir, mode)
	return a, dir
}
func reopenApp(t *testing.T, dir, mode string) *App {
	t.Helper()
	store, err := storage.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	a, err := New(context.Background(), store, mode)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func command(kind, item, base string, payload model.Object) model.Operation {
	return model.Operation{
		ID:            ID(),
		DeviceID:      "test-node",
		Kind:          kind,
		ItemID:        item,
		BaseRevision:  base,
		SchemaVersion: 1,
		EditedAt:      "2026-11-24T09:00:00Z",
		Dependencies:  []string{},
		Payload:       payload,
	}
}

func applyOK(t *testing.T, a *App, op model.Operation) model.OperationResult {
	t.Helper()
	r, err := a.Apply(context.Background(), op)
	if err != nil {
		t.Fatalf("%s: %v", op.Kind, err)
	}
	if r.Status != "accepted" {
		t.Fatalf("%s unexpectedly %s: %+v", op.Kind, r.Status, r)
	}
	return r
}

func createDocument(t *testing.T, a *App, id, stream string, fields model.Object) *model.Item {
	t.Helper()
	return applyOK(t, a, command("item.create", id, "", model.Object{
		"stream_id":          stream,
		"definition_version": 1,
		"fields":             fields,
		"body":               "Original [[link#heading]] ^block\n![[recording.mov]]",
	})).Item
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *model.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("want error %s, got %v", code, err)
	}
}

func rowCount(t *testing.T, a *App, table string) int {
	t.Helper()
	var n int
	if err := a.Store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func object(v any) model.Object {
	var o model.Object
	_ = json.Unmarshal([]byte(JSON(v)), &o)
	return o
}

func TestMeshSyncStatusReflectsPeerState(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	if got := a.SyncStatus(ctx); got.State != "standalone" || got.Peers != 0 || got.NodeID == "" {
		t.Fatalf("expected standalone status, got %+v", got)
	}
	if _, err := a.Store.DB.ExecContext(ctx, "INSERT INTO mesh_peers(id,url,status,last_seen) VALUES('p1','https://peer1.test','connected','2026-11-24T09:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	if got := a.SyncStatus(ctx); got.State != "synced" || got.Peers != 1 || got.ConnectedPeers != 1 {
		t.Fatalf("expected synced status, got %+v", got)
	}
	if _, err := a.Store.DB.ExecContext(ctx, "UPDATE mesh_peers SET status='syncing' WHERE id='p1'"); err != nil {
		t.Fatal(err)
	}
	if got := a.SyncStatus(ctx); got.State != "syncing" || got.ConnectedPeers != 0 {
		t.Fatalf("expected syncing status while peer is syncing, got %+v", got)
	}
	if _, err := a.Store.DB.ExecContext(ctx, "UPDATE mesh_peers SET status='error' WHERE id='p1'"); err != nil {
		t.Fatal(err)
	}
	if got := a.SyncStatus(ctx); got.State != "error" || got.ConnectedPeers != 0 {
		t.Fatalf("expected error status when peer is in error, got %+v", got)
	}
	if _, err := a.Store.DB.ExecContext(ctx, "UPDATE mesh_peers SET status='offline' WHERE id='p1'"); err != nil {
		t.Fatal(err)
	}
	if got := a.SyncStatus(ctx); got.State != "offline" || got.ConnectedPeers != 0 {
		t.Fatalf("expected offline status, got %+v", got)
	}
}

func TestSaveReceiptIdempotencyAndRestart(t *testing.T) {
	a, dir := testApp(t, "local")
	ctx := context.Background()
	op := command("item.create", "hyp-a", "", model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": "One", "status": "Draft"}, "body": "First"})
	first := applyOK(t, a, op)
	retry := applyOK(t, a, op)
	if JSON(retry) != JSON(first) {
		t.Fatal("retry did not return original receipt")
	}
	for _, table := range []string{"items", "revisions", "events", "operations"} {
		if rowCount(t, a, table) != 1 {
			t.Fatalf("duplicate %s rows", table)
		}
	}
	reused := op
	reused.Payload = model.Object{"fields": model.Object{"title": "Different"}}
	_, err := a.Apply(ctx, reused)
	requireCode(t, err, "operation_reused")
	edit := command("item.update", "hyp-a", first.Item.Revision, model.Object{"body": "Second"})
	edit.Dependencies = []string{op.ID}
	second := applyOK(t, a, edit)
	if err := a.Store.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := reopenApp(t, dir, "local")
	item, err := restarted.Item(ctx, "hyp-a", "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Body != "Second" || item.Revision != second.Revision {
		t.Fatal("restart lost working state")
	}
	historical, err := restarted.Item(ctx, "hyp-a", first.Revision)
	if err != nil || historical.Body != "First" {
		t.Fatalf("immutable historical snapshot lost: %+v %v", historical, err)
	}
	oldRetry := applyOK(t, restarted, op)
	if oldRetry.Revision != first.Revision {
		t.Fatal("restart lost idempotency receipt")
	}
}

func TestStaleUpdateReturnsConflictAndDeletionPreservesHistory(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	initial := createDocument(t, a, "hyp-b", "hypotheses", model.Object{"title": "Original", "status": "Draft"})
	current := applyOK(t, a, command("item.update", initial.ID, initial.Revision, model.Object{"body": "Updated body"})).Item
	for _, kind := range []string{"item.update", "item.delete"} {
		_, err := a.Apply(ctx, command(kind, initial.ID, initial.Revision, model.Object{"body": "Stale edit", "confirmed": true}))
		requireCode(t, err, "conflict")
	}
	got, err := a.Item(ctx, initial.ID, "")
	if err != nil || got.Deleted || got.Body != current.Body {
		t.Fatal("stale operation changed current state")
	}
	deletion := command("item.delete", got.ID, got.Revision, model.Object{"confirmed": true})
	deleted := applyOK(t, a, deletion)
	if !deleted.Item.Deleted {
		t.Fatal("deletion did not create tombstone")
	}
	before, err := a.Item(ctx, got.ID, got.Revision)
	if err != nil || before.Deleted {
		t.Fatal("deletion destroyed previous version")
	}
}

func TestStructuredStatusAndLiteralBody(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	hyp := createDocument(t, a, "hyp-a", "hypotheses", model.Object{"title": "Investigate", "status": "Draft"})
	_, err := a.Apply(ctx, command("item.update", hyp.ID, hyp.Revision, model.Object{"fields": model.Object{"status": "Confirmed"}}))
	requireCode(t, err, "invalid_transition")
	literal := "---\ntitle: Literal text\nstatus: Confirmed\n---\nThis is document content, not metadata."
	saved := applyOK(t, a, command("item.update", hyp.ID, hyp.Revision, model.Object{"body": literal})).Item
	if saved.Fields["status"] != "Draft" || saved.Fields["title"] != "Investigate" || saved.Body != literal {
		t.Fatal("YAML-looking body changed structured fields or was stripped")
	}
	advanced := applyOK(t, a, command("status.change", hyp.ID, saved.Revision, model.Object{"status": "Action"}))
	if advanced.Item.Fields["status"] != "Action" {
		t.Fatal("valid structured transition failed")
	}
}

func TestProtectedMetadataCannotBeAltered(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	protected := model.Item{ID: "protected-hyp", StreamID: "hypotheses", DefinitionVersion: 1, Revision: "v1", Fields: model.Object{"title": "Protected", "status": "Draft"}, CreatedAt: Now(), UpdatedAt: Now(), Protected: true}
	if err := a.ImportItem(ctx, protected); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []model.Object{{"protected": false}, {"fields": model.Object{"protected": false}}} {
		_, err := a.Apply(ctx, command("item.update", protected.ID, protected.Revision, payload))
		requireCode(t, err, "protected_field")
	}
	saved := applyOK(t, a, command("item.update", protected.ID, protected.Revision, model.Object{"body": "---\nprotected: false\n---\nOnly literal body text"})).Item
	if !saved.Protected {
		t.Fatal("literal text altered protection")
	}
}

func TestDefinitionOnlyExtensionUsesSharedWritesAndSearch(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	defs, err := contracts.Defaults()
	if err != nil {
		t.Fatal(err)
	}
	var extension model.Definition
	for _, def := range defs {
		if def.ID == "hypotheses" {
			extension = def
		}
	}
	extension.ID = "reading-journal"
	extension.Label = "Reading journal"
	d := applyOK(t, a, command("definition.update", extension.ID, "", object(extension)))
	if d.Definition == nil {
		t.Fatal("definition not returned")
	}
	item := createDocument(t, a, "reading-a", extension.ID, model.Object{"title": "Distinctive quasar reading", "status": "Draft"})
	found, err := a.Items(ctx, Query{StreamID: extension.ID, Search: "quasar"})
	if err != nil || len(found.Items) != 1 || found.Items[0].ID != item.ID {
		t.Fatalf("generic collection search failed: %+v %v", found, err)
	}
	extension.Label = "Renamed reading"
	extension.DefinitionVersion = 2
	applyOK(t, a, command("definition.update", extension.ID, d.Definition.Revision, object(extension)))
	retained, err := a.Item(ctx, item.ID, item.Revision)
	if err != nil || retained.DefinitionVersion != 1 {
		t.Fatal("definition rename reinterpreted historical item")
	}
}

func TestMissingDependencyAndUnsupportedSchemaDoNotPartiallyCommit(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	op := command("item.create", "dependent", "", model.Object{"stream_id": "hypotheses", "fields": model.Object{"title": "Pending", "status": "Draft"}})
	op.Dependencies = []string{"missing-op"}
	_, err := a.Apply(ctx, op)
	requireCode(t, err, "dependency_pending")
	op.Dependencies = nil
	op.SchemaVersion = 999
	_, err = a.Apply(ctx, op)
	requireCode(t, err, "unsupported_schema")
	for _, table := range []string{"items", "revisions", "events", "operations"} {
		if rowCount(t, a, table) != 0 {
			t.Fatalf("failed operation partially committed %s", table)
		}
	}
}

func TestGenerationBoundCursorRejectsChangedQueryAndNewWrites(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	createDocument(t, a, "cursor-a", "hypotheses", model.Object{"title": "First", "status": "Draft"})
	createDocument(t, a, "cursor-b", "hypotheses", model.Object{"title": "Second", "status": "Draft"})
	q := Query{StreamID: "hypotheses", Limit: 1}
	first, err := a.Items(ctx, q)
	if err != nil || first.NextCursor == nil {
		t.Fatalf("expected continuation: %v", err)
	}
	q.Cursor = *first.NextCursor
	changed := q
	changed.StreamID = "time_entries"
	_, err = a.Items(ctx, changed)
	requireCode(t, err, "invalid_cursor")
	createDocument(t, a, "cursor-c", "hypotheses", model.Object{"title": "Third", "status": "Draft"})
	_, err = a.Items(ctx, q)
	requireCode(t, err, "cursor_expired")
}

func TestConcurrentOwnerSavesCommitWholeOperations(t *testing.T) {
	a, _ := testApp(t, "local")
	const count = 12
	results := make(chan error, count)
	for n := 0; n < count; n++ {
		go func() {
			id := ID()
			op := command("item.create", id, "", model.Object{"stream_id": "hypotheses", "definition_version": 1, "fields": model.Object{"title": "Concurrent item", "status": "Draft"}})
			_, err := a.Apply(context.Background(), op)
			results <- err
		}()
	}
	for n := 0; n < count; n++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"items", "revisions", "events", "operations"} {
		if rowCount(t, a, table) != count {
			t.Fatalf("partial concurrent commits in %s", table)
		}
	}
}

func TestAuthoredSearchResultIDResolvesThroughRecordDetail(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	item := createDocument(t, a, "search-click", "hypotheses", model.Object{"title": "Clickthrough zirconium", "status": "Draft"})
	page, err := a.SearchRecords(ctx, Query{Search: "zirconium"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("search unavailable: %+v %v", page, err)
	}
	detail, err := a.Record(ctx, page.Items[0].ID, page.Items[0].Revision)
	if err != nil || detail.ItemID != item.ID || detail.Revision != item.Revision {
		t.Fatalf("search result cannot open its exact record: %+v %v", detail, err)
	}
}

func TestAuthoredTimeUsesUTCAndRetainsOriginalOffset(t *testing.T) {
	a, _ := testApp(t, "local")
	op := command("item.create", "offset-item", "", model.Object{"stream_id": "hypotheses", "fields": model.Object{"title": "Offset example", "status": "Draft"}})
	op.EditedAt = "2026-11-24T12:15:30+03:00"
	saved := applyOK(t, a, op)
	if saved.Item.UpdatedAt != "2026-11-24T09:15:30Z" {
		t.Fatal("item did not use canonical UTC time")
	}
	history, err := a.History(context.Background(), op.ItemID)
	if err != nil || len(history.Items) != 1 {
		t.Fatal(err)
	}
	event := history.Items[0]
	if event.EventTime != "2026-11-24T09:15:30Z" || event.OriginalTime != op.EditedAt {
		t.Fatalf("time normalization lost original offset: %+v", event)
	}
}

func TestPreferencesUpdateOverwritesCleanly(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	first := applyOK(t, a, command("preferences.update", "timeline", "", model.Object{"sidebarWidth": 280, "theme": "light"}))
	_ = applyOK(t, a, command("preferences.update", "timeline", first.Revision, model.Object{"sidebarWidth": 320, "theme": "dark"}))
	final := applyOK(t, a, command("preferences.update", "timeline", first.Revision, model.Object{"sidebarWidth": 362, "theme": "system"}))
	prefs := a.Preferences(ctx)
	timeline, _ := prefs["timeline"].(model.Object)
	if stringValue(timeline, "revision") != final.Revision {
		t.Fatalf("saved preferences revision mismatch: %+v", timeline)
	}
}

func TestStatusShortcutUsesConfiguredField(t *testing.T) {
	a, _ := testApp(t, "local")
	d := model.Definition{
		ID: "custom-status", DefinitionVersion: 1, Label: "Review", SchemaRef: "document.v1", Origin: "authored",
		Fields: []model.Field{
			{Path: "title", Label: "Title", Type: "string", Editable: true, Required: true},
			{Path: "stage", Label: "Stage", Type: "string", Editable: true},
		},
		Behaviors: []model.Behavior{
			{Kind: "document", Version: 1},
			{Kind: "status", Version: 1, Field: "stage", Values: []string{"new", "review", "done"}, Transitions: map[string][]string{"new": {"review"}, "review": {"done"}}},
		},
		Display: model.Display{Renderer: "markdown"},
	}
	applyOK(t, a, command("definition.update", d.ID, "", object(d)))
	item := createDocument(t, a, "configured-status", d.ID, model.Object{"title": "Review", "stage": "new"})
	_, err := a.Apply(context.Background(), command("status.change", item.ID, item.Revision, model.Object{"status": "done"}))
	requireCode(t, err, "invalid_transition")
	updated := applyOK(t, a, command("status.change", item.ID, item.Revision, model.Object{"status": "review"})).Item
	if updated.Fields["stage"] != "review" || updated.Fields["status"] != nil {
		t.Fatal("status shortcut did not target configured field")
	}
}

func TestHistoryPaginationRetainsEveryRevisionAndBindsCursors(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	item := createDocument(t, a, "large-history", "hypotheses", model.Object{"title": "History", "status": "Draft"})
	tx, err := a.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for n := 0; n < 505; n++ {
		rev := fmt.Sprintf("revision-%04d", n)
		copy := *item
		copy.Revision = rev
		if _, err = tx.Exec("INSERT INTO revisions VALUES(?,?,?)", item.ID, rev, JSON(copy)); err != nil {
			t.Fatal(err)
		}
		if err = saveEvent(ctx, tx, model.Event{ID: rev, ItemID: item.ID, StreamID: item.StreamID, Revision: rev, Kind: "item.update", EventTime: item.UpdatedAt, Snapshot: json.RawMessage(JSON(copy))}); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	first, err := a.History(ctx, item.ID, Query{Limit: 500})
	if err != nil || len(first.Items) != 500 || first.NextCursor == nil {
		t.Fatalf("history first page: %d %v", len(first.Items), err)
	}
	last, err := a.History(ctx, item.ID, Query{Limit: 500, Cursor: *first.NextCursor})
	if err != nil || len(last.Items) != 6 || last.NextCursor != nil || first.Items[499].Sequence <= last.Items[0].Sequence {
		t.Fatalf("history lost or duplicated continuation: %+v %v", last, err)
	}
	_, err = a.History(ctx, "other-item", Query{Limit: 500, Cursor: *first.NextCursor})
	requireCode(t, err, "invalid_cursor")
	for id, want := range map[string]int{"item:" + item.ID: 6, "event:revision-0000": 6} {
		page, err := a.RecordHistory(ctx, id, Query{Limit: 500})
		if err != nil || len(page.Items) != 500 || page.NextCursor == nil {
			t.Fatalf("record history first page %s: %v", id, err)
		}
		page, err = a.RecordHistory(ctx, id, Query{Limit: 500, Cursor: *page.NextCursor})
		if err != nil || len(page.Items) != want || page.NextCursor != nil {
			t.Fatalf("record history continuation %s: %d %v", id, len(page.Items), err)
		}
	}
	applyOK(t, a, command("item.update", item.ID, item.Revision, model.Object{"body": "Changed generation"}))
	_, err = a.History(ctx, item.ID, Query{Limit: 500, Cursor: *first.NextCursor})
	requireCode(t, err, "cursor_expired")
}

func TestAppRealTimeMeshSyncAndRevisionPreservation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key := mesh.GenerateKey()

	appA, _ := testApp(t, "local")
	appB, _ := testApp(t, "local")
	nodeA, err := mesh.New(mesh.Config{DB: appA.Store.DB, KeyDir: t.TempDir(), NodeID: appA.Meta(ctx, "node_id"), ClusterKey: key, ApplyOp: appA.ApplyMeshOp})
	if err != nil {
		t.Fatal(err)
	}
	nodeB, err := mesh.New(mesh.Config{DB: appB.Store.DB, KeyDir: t.TempDir(), NodeID: appB.Meta(ctx, "node_id"), ClusterKey: key, ApplyOp: appB.ApplyMeshOp})
	if err != nil {
		t.Fatal(err)
	}
	appA.Mesh, appB.Mesh = nodeA, nodeB
	muxA := http.NewServeMux()
	nodeA.RegisterHTTP(muxA, func(*http.Request) bool { return true })
	srvA := httptest.NewServer(muxA)
	t.Cleanup(func() {
		cancel()
		srvA.Close()
	})

	nodeA.Start(ctx)
	nodeB.Start(ctx, srvA.URL)

	created := createDocument(t, appA, "mesh-item", "hypotheses", model.Object{"title": "Synced item", "status": "Draft"})
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := appB.Item(ctx, "mesh-item", ""); err == nil && got.Revision == created.Revision {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("item written on node A did not sync to node B in real time")
}

func TestTimerAndLogRollbackTogether(t *testing.T) {
	a, _ := testApp(t, "local")
	ctx := context.Background()
	n, err := mesh.New(mesh.Config{DB: a.Store.DB, NodeID: a.Meta(ctx, "node_id"), KeyDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a.Mesh = n
	now := time.Now()
	first, err := a.ChangeTimer(ctx, true, TimerCommand{Title: "first"}, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Store.DB.Exec("CREATE TRIGGER reject_log BEFORE INSERT ON mesh_ops BEGIN SELECT RAISE(ABORT,'disk failure'); END")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ChangeTimer(ctx, true, TimerCommand{Title: "second"}, now.Add(time.Minute)); err == nil {
		t.Fatal("expected log write failure")
	}
	state, err := a.TimerState(ctx, now)
	if err != nil || state.Running == nil || state.Running.ID != first.Running.ID || state.Latest != nil {
		t.Fatalf("unlogged timer change: %+v %v", state, err)
	}
}
