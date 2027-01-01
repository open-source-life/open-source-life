// Package storage owns the application database. Source archives are opened separately read-only.
package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

const schemaChecksumMetaKey = "schema_sha256"

type Store struct {
	DB     *sql.DB
	ReadDB *sql.DB
	Dir    string
}

// Read returns the concurrent read-only WAL pool so HTTP/UI reads never queue
// behind background mesh or collector write transactions.
func (s *Store) Read() *sql.DB {
	if s != nil && s.ReadDB != nil {
		return s.ReadDB
	}
	if s == nil {
		return nil
	}
	return s.DB
}

func Open(ctx context.Context, dir string) (*Store, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dir = absolute
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "open-source-life.sqlite")
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(15000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "cache_size(-32768)")
	q.Add("_pragma", "temp_store(MEMORY)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	migrationFS, _ := fs.Sub(migrations, "migrations")
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrationFS, goose.WithDisableGlobalRegistry(true))
	if err == nil {
		_, err = provider.Up(ctx)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := reconcileSchema(ctx, db, path); err != nil {
		db.Close()
		return nil, err
	}
	os.Chmod(path, 0600)
	ru := url.URL{Scheme: "file", Path: path}
	rq := ru.Query()
	rq.Add("_pragma", "query_only(ON)")
	rq.Add("_pragma", "busy_timeout(15000)")
	rq.Add("_pragma", "cache_size(-16384)")
	rq.Add("_pragma", "temp_store(MEMORY)")
	ru.RawQuery = rq.Encode()
	readDB, err := sql.Open("sqlite", ru.String())
	if err != nil {
		db.Close()
		return nil, err
	}
	readDB.SetMaxOpenConns(8)
	readDB.SetMaxIdleConns(8)
	return &Store{DB: db, ReadDB: readDB, Dir: dir}, nil
}

func schemaChecksum() (string, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		raw, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return "", err
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(raw)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func reconcileSchema(ctx context.Context, db *sql.DB, path string) error {
	wantHash, err := schemaChecksum()
	if err != nil {
		return fmt.Errorf("read schema checksum: %w", err)
	}
	if ok, err := hasMatchingChecksum(ctx, db, wantHash); err != nil {
		return fmt.Errorf("check schema version: %w", err)
	} else if ok {
		return nil
	}

	expected, err := expectedSchemaSpec(ctx)
	if err != nil {
		return fmt.Errorf("inspect expected schema: %w", err)
	}
	return reconcileSchemaWithSpec(ctx, db, path, expected, wantHash)
}

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func hasMatchingChecksum(ctx context.Context, q sqlQueryer, wantHash string) (bool, error) {
	var hasMeta int
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='meta'").Scan(&hasMeta); err != nil {
		return false, err
	}
	if hasMeta == 0 {
		return false, nil
	}
	var gotHash string
	err := q.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", schemaChecksumMetaKey).Scan(&gotHash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return gotHash == wantHash, nil
}

func reconcileSchemaWithSpec(ctx context.Context, db *sql.DB, path string, expected schemaSpec, wantHash string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire schema connection: %w", err)
	}
	defer conn.Close()

	// PRAGMA foreign_keys only takes effect outside a transaction.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return fmt.Errorf("disable foreign keys for schema reconcile: %w", err)
	}
	defer conn.ExecContext(context.Background(), "PRAGMA foreign_keys = ON")

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin schema reconcile: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	// Re-check under the write lock so concurrent openers do not duplicate work.
	if ok, err := hasMatchingChecksum(ctx, conn, wantHash); err != nil {
		return fmt.Errorf("check schema version: %w", err)
	} else if ok {
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return fmt.Errorf("commit schema check: %w", err)
		}
		committed = true
		return nil
	}

	actual, err := inspectSchemaSpec(ctx, conn)
	if err != nil {
		return fmt.Errorf("inspect database schema: %w", err)
	}

	// Drop expected views/triggers that differ before table changes so table rebuilds
	// never trip over stale view or trigger definitions.
	for name := range actual.views {
		if expView, ok := expected.views[name]; ok && normalizeSQL(actual.views[name].sql) != normalizeSQL(expView.sql) {
			if _, err := conn.ExecContext(ctx, "DROP VIEW IF EXISTS "+quoteIdent(name)); err != nil {
				return fmt.Errorf("drop view %s: %w", name, err)
			}
		}
	}
	for name, actTrig := range actual.triggers {
		if expTrig, ok := expected.triggers[name]; ok && normalizeSQL(actTrig.sql) != normalizeSQL(expTrig.sql) {
			if _, err := conn.ExecContext(ctx, "DROP TRIGGER IF EXISTS "+quoteIdent(name)); err != nil {
				return fmt.Errorf("drop trigger %s: %w", name, err)
			}
		}
	}

	rebuiltTables := make([]string, 0)
	tableNames := sortedKeys(expected.tables)
	for _, name := range tableNames {
		if _, isShadow := expected.shadowTables[name]; isShadow {
			continue
		}
		expTable := expected.tables[name]
		actTable, exists := actual.tables[name]
		if !exists {
			if _, err := conn.ExecContext(ctx, expTable.sql); err != nil {
				return fmt.Errorf("create table %s: %w", name, err)
			}
			continue
		}
		if expTable.isVirtual {
			if !actTable.isVirtual || normalizeSQL(actTable.sql) != normalizeSQL(expTable.sql) {
				if err := rebuildVirtualTable(ctx, conn, expTable, actTable); err != nil {
					return fmt.Errorf("reconcile virtual table %s: %w", name, err)
				}
			}
			continue
		}
		if actTable.isVirtual {
			return fmt.Errorf("cannot auto-reconcile table %s: existing object is a virtual table", name)
		}

		action, missingCols := planTableReconcile(expTable, actTable)
		switch action {
		case tableActionNone:
			continue
		case tableActionAddColumns:
			if err := addMissingColumns(ctx, conn, expTable, missingCols); err != nil {
				// Fall back to a full transactional table rebuild (e.g. non-constant DEFAULT).
				if rebuildErr := rebuildTable(ctx, conn, expTable, actTable); rebuildErr != nil {
					return fmt.Errorf("reconcile table %s: %w (after alter failed: %v)", name, rebuildErr, err)
				}
				rebuiltTables = append(rebuiltTables, name)
			}
		case tableActionRebuild:
			if err := rebuildTable(ctx, conn, expTable, actTable); err != nil {
				return fmt.Errorf("reconcile table %s: %w", name, err)
			}
			rebuiltTables = append(rebuiltTables, name)
		}
	}

	// Re-inspect indexes/views/triggers after table creation and rebuilds.
	actualAfterTables, err := inspectSchemaSpec(ctx, conn)
	if err != nil {
		return fmt.Errorf("inspect database schema after table reconcile: %w", err)
	}

	// Drop stale or changed indexes on expected tables (never touch indexes on unknown/future tables).
	for _, name := range sortedKeys(actualAfterTables.indexes) {
		actIdx := actualAfterTables.indexes[name]
		if _, isExpectedTable := expected.tables[actIdx.tableName]; !isExpectedTable {
			continue
		}
		expIdx, exists := expected.indexes[name]
		if !exists || normalizeSQL(actIdx.sql) != normalizeSQL(expIdx.sql) {
			if _, err := conn.ExecContext(ctx, "DROP INDEX IF EXISTS "+quoteIdent(name)); err != nil {
				return fmt.Errorf("drop index %s: %w", name, err)
			}
			delete(actualAfterTables.indexes, name)
		}
	}
	for _, name := range sortedKeys(expected.indexes) {
		if _, exists := actualAfterTables.indexes[name]; exists {
			continue
		}
		if _, err := conn.ExecContext(ctx, expected.indexes[name].sql); err != nil {
			return fmt.Errorf("create index %s: %w", name, err)
		}
	}

	// Reconcile views.
	for _, name := range sortedKeys(expected.views) {
		if actView, exists := actualAfterTables.views[name]; exists && normalizeSQL(actView.sql) == normalizeSQL(expected.views[name].sql) {
			continue
		}
		if _, err := conn.ExecContext(ctx, "DROP VIEW IF EXISTS "+quoteIdent(name)); err != nil {
			return fmt.Errorf("drop view %s: %w", name, err)
		}
		if _, err := conn.ExecContext(ctx, expected.views[name].sql); err != nil {
			return fmt.Errorf("create view %s: %w", name, err)
		}
	}

	// Reconcile triggers (drop stale triggers on expected tables, recreate changed/missing expected triggers).
	for _, name := range sortedKeys(actualAfterTables.triggers) {
		actTrig := actualAfterTables.triggers[name]
		if _, isExpectedTable := expected.tables[actTrig.tableName]; !isExpectedTable {
			continue
		}
		if _, exists := expected.triggers[name]; !exists {
			if _, err := conn.ExecContext(ctx, "DROP TRIGGER IF EXISTS "+quoteIdent(name)); err != nil {
				return fmt.Errorf("drop stale trigger %s: %w", name, err)
			}
			delete(actualAfterTables.triggers, name)
		}
	}
	for _, name := range sortedKeys(expected.triggers) {
		if actTrig, exists := actualAfterTables.triggers[name]; exists && normalizeSQL(actTrig.sql) == normalizeSQL(expected.triggers[name].sql) {
			continue
		}
		if _, err := conn.ExecContext(ctx, "DROP TRIGGER IF EXISTS "+quoteIdent(name)); err != nil {
			return fmt.Errorf("drop trigger %s: %w", name, err)
		}
		if _, err := conn.ExecContext(ctx, expected.triggers[name].sql); err != nil {
			return fmt.Errorf("create trigger %s: %w", name, err)
		}
	}

	// Verify foreign-key integrity on any rebuilt tables before committing.
	for _, table := range rebuiltTables {
		if err := checkForeignKeys(ctx, conn, table); err != nil {
			return err
		}
	}

	// Final verification against expected schema.
	actualFinal, err := inspectSchemaSpec(ctx, conn)
	if err != nil {
		return fmt.Errorf("verify reconciled database schema: %w", err)
	}
	if diffs := diffSchemaSpec(expected, actualFinal); len(diffs) > 0 {
		return fmt.Errorf("database schema mismatch (%s); reconcile or recreate %s", strings.Join(diffs, ", "), path)
	}

	if _, err := conn.ExecContext(ctx,
		"INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
		schemaChecksumMetaKey, wantHash,
	); err != nil {
		return fmt.Errorf("stamp schema checksum: %w", err)
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit schema reconcile: %w", err)
	}
	committed = true
	return nil
}

type columnSpec struct {
	name        string
	typ         string
	notNull     bool
	defaultExpr sql.NullString
	pk          int
	hidden      int
}

type foreignKeySpec struct {
	table    string
	from     []string
	to       []string
	onUpdate string
	onDelete string
}

type tableSpec struct {
	name              string
	sql               string
	isVirtual         bool
	columns           []columnSpec
	colMap            map[string]columnSpec
	foreignKeys       []foreignKeySpec
	uniqueConstraints []string
	hasAutoincrement  bool
	withoutRowID      bool
	strict            bool
	checkClauses      []string
}

type indexSpec struct {
	name      string
	tableName string
	sql       string
}

type viewSpec struct {
	name string
	sql  string
}

type triggerSpec struct {
	name      string
	tableName string
	sql       string
}

type schemaSpec struct {
	tables       map[string]tableSpec
	shadowTables map[string]string
	indexes      map[string]indexSpec
	views        map[string]viewSpec
	triggers     map[string]triggerSpec
}

func expectedSchemaSpec(ctx context.Context) (schemaSpec, error) {
	mem, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		return schemaSpec{}, err
	}
	defer mem.Close()
	mem.SetMaxOpenConns(1)
	migrationFS, _ := fs.Sub(migrations, "migrations")
	provider, err := goose.NewProvider(goose.DialectSQLite3, mem, migrationFS, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return schemaSpec{}, err
	}
	if _, err := provider.Up(ctx); err != nil {
		return schemaSpec{}, err
	}
	return inspectExpectedSpec(ctx, mem)
}

func expectedSchemaSpecFromSQL(ctx context.Context, ddl string) (schemaSpec, error) {
	mem, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		return schemaSpec{}, err
	}
	defer mem.Close()
	mem.SetMaxOpenConns(1)
	if _, err := mem.ExecContext(ctx, ddl); err != nil {
		return schemaSpec{}, err
	}
	return inspectExpectedSpec(ctx, mem)
}

func inspectExpectedSpec(ctx context.Context, db *sql.DB) (schemaSpec, error) {
	spec, err := inspectSchemaSpec(ctx, db)
	if err != nil {
		return schemaSpec{}, err
	}
	for _, t := range spec.tables {
		if !t.isVirtual {
			continue
		}
		shadows, err := detectVirtualShadowTables(ctx, t.name, t.sql)
		if err != nil {
			return schemaSpec{}, fmt.Errorf("detect shadow tables for %s: %w", t.name, err)
		}
		for _, shadow := range shadows {
			spec.shadowTables[shadow] = t.name
		}
	}
	return spec, nil
}

func detectVirtualShadowTables(ctx context.Context, vtableName, vtableSQL string) ([]string, error) {
	scratch, err := sql.Open("sqlite", "file::memory:")
	if err != nil {
		return nil, err
	}
	defer scratch.Close()
	scratch.SetMaxOpenConns(1)
	if _, err := scratch.ExecContext(ctx, vtableSQL); err != nil {
		return nil, err
	}
	rows, err := scratch.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name != ?", vtableName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var shadows []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		shadows = append(shadows, name)
	}
	return shadows, rows.Err()
}

func inspectSchemaSpec(ctx context.Context, q sqlQueryer) (schemaSpec, error) {
	spec := schemaSpec{
		tables:       map[string]tableSpec{},
		shadowTables: map[string]string{},
		indexes:      map[string]indexSpec{},
		views:        map[string]viewSpec{},
		triggers:     map[string]triggerSpec{},
	}
	rows, err := q.QueryContext(ctx, "SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name != 'goose_db_version'")
	if err != nil {
		return spec, err
	}
	type rawTable struct {
		name string
		sql  string
	}
	var rawTables []rawTable
	for rows.Next() {
		var rt rawTable
		if err := rows.Scan(&rt.name, &rt.sql); err != nil {
			rows.Close()
			return spec, err
		}
		rawTables = append(rawTables, rt)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return spec, err
	}

	for _, rt := range rawTables {
		ts, err := inspectTableSpec(ctx, q, rt.name, rt.sql)
		if err != nil {
			return spec, err
		}
		spec.tables[rt.name] = ts
	}

	iRows, err := q.QueryContext(ctx, "SELECT name, tbl_name, sql FROM sqlite_master WHERE type='index' AND sql IS NOT NULL")
	if err != nil {
		return spec, err
	}
	for iRows.Next() {
		var idx indexSpec
		if err := iRows.Scan(&idx.name, &idx.tableName, &idx.sql); err != nil {
			iRows.Close()
			return spec, err
		}
		spec.indexes[idx.name] = idx
	}
	iRows.Close()
	if err := iRows.Err(); err != nil {
		return spec, err
	}

	vRows, err := q.QueryContext(ctx, "SELECT name, sql FROM sqlite_master WHERE type='view' AND sql IS NOT NULL")
	if err != nil {
		return spec, err
	}
	for vRows.Next() {
		var v viewSpec
		if err := vRows.Scan(&v.name, &v.sql); err != nil {
			vRows.Close()
			return spec, err
		}
		spec.views[v.name] = v
	}
	vRows.Close()
	if err := vRows.Err(); err != nil {
		return spec, err
	}

	tRows, err := q.QueryContext(ctx, "SELECT name, tbl_name, sql FROM sqlite_master WHERE type='trigger' AND sql IS NOT NULL")
	if err != nil {
		return spec, err
	}
	for tRows.Next() {
		var tr triggerSpec
		if err := tRows.Scan(&tr.name, &tr.tableName, &tr.sql); err != nil {
			tRows.Close()
			return spec, err
		}
		spec.triggers[tr.name] = tr
	}
	tRows.Close()
	return spec, tRows.Err()
}

func inspectTableSpec(ctx context.Context, q sqlQueryer, name, ddl string) (tableSpec, error) {
	ts := tableSpec{
		name:      name,
		sql:       ddl,
		isVirtual: isVirtualTableSQL(ddl),
		colMap:    map[string]columnSpec{},
	}
	upper := strings.ToUpper(normalizeSQL(ddl))
	ts.hasAutoincrement = hasSQLKeyword(upper, "AUTOINCREMENT")
	ts.withoutRowID = strings.Contains(upper, "WITHOUT ROWID")
	ts.strict = hasTrailingTableOption(upper, "STRICT")
	ts.checkClauses = extractCheckClauses(upper)

	cRows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA table_xinfo(%s)", quoteIdent(name)))
	if err != nil {
		return ts, err
	}
	for cRows.Next() {
		var cid, notnull, pk, hidden int
		var colName, typ string
		var dflt sql.NullString
		if err := cRows.Scan(&cid, &colName, &typ, &notnull, &dflt, &pk, &hidden); err != nil {
			cRows.Close()
			return ts, err
		}
		if hidden == 1 {
			// Skip internal virtual-table hidden columns (e.g. FTS5 table/rank).
			continue
		}
		cs := columnSpec{
			name:        colName,
			typ:         typ,
			notNull:     notnull != 0,
			defaultExpr: dflt,
			pk:          pk,
			hidden:      hidden,
		}
		ts.columns = append(ts.columns, cs)
		ts.colMap[strings.ToLower(colName)] = cs
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return ts, err
	}

	if ts.isVirtual {
		return ts, nil
	}

	fks, err := inspectForeignKeys(ctx, q, name)
	if err != nil {
		return ts, err
	}
	ts.foreignKeys = fks

	uniques, err := inspectUniqueConstraints(ctx, q, name)
	if err != nil {
		return ts, err
	}
	ts.uniqueConstraints = uniques

	return ts, nil
}

func inspectForeignKeys(ctx context.Context, q sqlQueryer, table string) ([]foreignKeySpec, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA foreign_key_list(%s)", quoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type fkPart struct {
		seq  int
		from string
		to   string
	}
	type fkGroup struct {
		table    string
		onUpdate string
		onDelete string
		parts    []fkPart
	}
	groups := map[int]*fkGroup{}
	for rows.Next() {
		var id, seq int
		var refTable, from, onUpdate, onDelete, match string
		var to sql.NullString
		if err := rows.Scan(&id, &seq, &refTable, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return nil, err
		}
		g, ok := groups[id]
		if !ok {
			g = &fkGroup{
				table:    strings.ToLower(refTable),
				onUpdate: strings.ToUpper(onUpdate),
				onDelete: strings.ToUpper(onDelete),
			}
			groups[id] = g
		}
		g.parts = append(g.parts, fkPart{
			seq:  seq,
			from: strings.ToLower(from),
			to:   strings.ToLower(to.String),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var result []foreignKeySpec
	for _, g := range groups {
		sort.Slice(g.parts, func(i, j int) bool { return g.parts[i].seq < g.parts[j].seq })
		fk := foreignKeySpec{
			table:    g.table,
			onUpdate: g.onUpdate,
			onDelete: g.onDelete,
		}
		for _, p := range g.parts {
			fk.from = append(fk.from, p.from)
			fk.to = append(fk.to, p.to)
		}
		result = append(result, fk)
	}
	sort.Slice(result, func(i, j int) bool {
		return fkKey(result[i]) < fkKey(result[j])
	})
	return result, nil
}

func fkKey(fk foreignKeySpec) string {
	return fk.table + "|" + strings.Join(fk.from, ",") + "|" + strings.Join(fk.to, ",") + "|" + fk.onUpdate + "|" + fk.onDelete
}

func inspectUniqueConstraints(ctx context.Context, q sqlQueryer, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA index_list(%s)", quoteIdent(table)))
	if err != nil {
		return nil, err
	}
	var autoUniques []string
	for rows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			rows.Close()
			return nil, err
		}
		if origin == "u" {
			autoUniques = append(autoUniques, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var constraints []string
	for _, idxName := range autoUniques {
		iRows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA index_info(%s)", quoteIdent(idxName)))
		if err != nil {
			return nil, err
		}
		var cols []string
		for iRows.Next() {
			var seqno, cid int
			var colName sql.NullString
			if err := iRows.Scan(&seqno, &cid, &colName); err != nil {
				iRows.Close()
				return nil, err
			}
			cols = append(cols, strings.ToLower(colName.String))
		}
		iRows.Close()
		if err := iRows.Err(); err != nil {
			return nil, err
		}
		constraints = append(constraints, strings.Join(cols, ","))
	}
	sort.Strings(constraints)
	return constraints, nil
}

type tableAction int

const (
	tableActionNone tableAction = iota
	tableActionAddColumns
	tableActionRebuild
)

func planTableReconcile(exp, act tableSpec) (tableAction, []columnSpec) {
	if exp.hasAutoincrement != act.hasAutoincrement ||
		exp.withoutRowID != act.withoutRowID ||
		exp.strict != act.strict ||
		!reflect.DeepEqual(exp.checkClauses, act.checkClauses) ||
		!reflect.DeepEqual(exp.foreignKeys, act.foreignKeys) ||
		!reflect.DeepEqual(exp.uniqueConstraints, act.uniqueConstraints) {
		return tableActionRebuild, nil
	}

	var missing []columnSpec
	for _, ec := range exp.columns {
		ac, ok := act.colMap[strings.ToLower(ec.name)]
		if !ok {
			missing = append(missing, ec)
			continue
		}
		if !columnsCompatible(ec, ac) {
			return tableActionRebuild, nil
		}
	}

	// Verify primary key column set matches (in case an extra PK column exists in actual).
	for _, ac := range act.columns {
		if ac.pk > 0 {
			if _, ok := exp.colMap[strings.ToLower(ac.name)]; !ok {
				return tableActionRebuild, nil
			}
		}
	}

	if len(missing) == 0 {
		return tableActionNone, nil
	}

	for _, mc := range missing {
		if mc.pk > 0 || mc.hidden != 0 || (mc.notNull && !hasNonNullDefault(mc.defaultExpr)) {
			return tableActionRebuild, nil
		}
	}
	return tableActionAddColumns, missing
}

func columnsCompatible(exp, act columnSpec) bool {
	return normalizeType(exp.typ) == normalizeType(act.typ) &&
		exp.notNull == act.notNull &&
		normalizeDefault(exp.defaultExpr) == normalizeDefault(act.defaultExpr) &&
		exp.pk == act.pk &&
		exp.hidden == act.hidden
}

func addMissingColumns(ctx context.Context, q sqlQueryer, exp tableSpec, missing []columnSpec) error {
	for _, col := range missing {
		var b strings.Builder
		b.WriteString("ALTER TABLE ")
		b.WriteString(quoteIdent(exp.name))
		b.WriteString(" ADD COLUMN ")
		b.WriteString(quoteIdent(col.name))
		if strings.TrimSpace(col.typ) != "" {
			b.WriteString(" ")
			b.WriteString(strings.TrimSpace(col.typ))
		}
		if col.notNull {
			b.WriteString(" NOT NULL")
		}
		if col.defaultExpr.Valid && strings.TrimSpace(col.defaultExpr.String) != "" {
			b.WriteString(" DEFAULT ")
			b.WriteString(strings.TrimSpace(col.defaultExpr.String))
		}
		if _, err := q.ExecContext(ctx, b.String()); err != nil {
			return err
		}
	}
	return nil
}

func rebuildTable(ctx context.Context, q sqlQueryer, exp, act tableSpec) error {
	var hasRows int
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+quoteIdent(exp.name)+" LIMIT 1)").Scan(&hasRows); err != nil {
		return err
	}

	var commonCols []string
	for _, ec := range exp.columns {
		if ec.hidden != 0 {
			continue
		}
		if ac, ok := act.colMap[strings.ToLower(ec.name)]; ok && ac.hidden == 0 {
			commonCols = append(commonCols, ec.name)
			continue
		}
		// New column not present in actual table: if the table has rows, a NOT NULL
		// column without a DEFAULT (and not an INTEGER PRIMARY KEY alias for rowid)
		// cannot be populated safely without guessing data.
		if hasRows != 0 && ec.notNull && !hasNonNullDefault(ec.defaultExpr) && !isRowIDPrimaryKey(exp, ec) {
			return fmt.Errorf("non-empty table %s cannot auto-add NOT NULL column %s without a DEFAULT", exp.name, ec.name)
		}
	}

	prevSeq, hasPrevSeq, err := readAutoincrementSeq(ctx, q, exp.name)
	if err != nil {
		return err
	}

	tmpName := "__osl_reconcile_" + exp.name
	createTmpSQL, err := rewriteCreateTableName(exp.sql, exp.name, tmpName)
	if err != nil {
		return err
	}

	if _, err := q.ExecContext(ctx, "DROP TABLE IF EXISTS "+quoteIdent(tmpName)); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, createTmpSQL); err != nil {
		return err
	}

	if hasRows != 0 && len(commonCols) > 0 {
		quoted := make([]string, len(commonCols))
		for i, c := range commonCols {
			quoted[i] = quoteIdent(c)
		}
		colList := strings.Join(quoted, ", ")
		copySQL := fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s", quoteIdent(tmpName), colList, colList, quoteIdent(exp.name))
		if _, err := q.ExecContext(ctx, copySQL); err != nil {
			return err
		}
	}

	if _, err := q.ExecContext(ctx, "DROP TABLE "+quoteIdent(exp.name)); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s RENAME TO %s", quoteIdent(tmpName), quoteIdent(exp.name))); err != nil {
		return err
	}

	if err := restoreAutoincrementSeq(ctx, q, exp.name, tmpName, prevSeq, hasPrevSeq && exp.hasAutoincrement); err != nil {
		return err
	}
	return nil
}

func rebuildVirtualTable(ctx context.Context, q sqlQueryer, exp, act tableSpec) error {
	var commonCols []string
	for _, ec := range exp.columns {
		if ec.hidden != 0 {
			continue
		}
		if ac, ok := act.colMap[strings.ToLower(ec.name)]; ok && ac.hidden == 0 {
			commonCols = append(commonCols, ec.name)
		}
	}

	tmpName := "__osl_reconcile_vtab_" + exp.name
	copied := false
	if len(commonCols) > 0 {
		quoted := make([]string, len(commonCols))
		for i, c := range commonCols {
			quoted[i] = quoteIdent(c)
		}
		colList := strings.Join(quoted, ", ")
		if _, err := q.ExecContext(ctx, "DROP TABLE IF EXISTS temp."+quoteIdent(tmpName)); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, fmt.Sprintf("CREATE TEMP TABLE %s AS SELECT %s FROM %s", quoteIdent(tmpName), colList, quoteIdent(exp.name))); err == nil {
			copied = true
		}
	}

	if _, err := q.ExecContext(ctx, "DROP TABLE "+quoteIdent(exp.name)); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, exp.sql); err != nil {
		return err
	}

	if copied {
		quoted := make([]string, len(commonCols))
		for i, c := range commonCols {
			quoted[i] = quoteIdent(c)
		}
		colList := strings.Join(quoted, ", ")
		if _, err := q.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM temp.%s", quoteIdent(exp.name), colList, colList, quoteIdent(tmpName))); err != nil {
			return err
		}
		_, _ = q.ExecContext(ctx, "DROP TABLE IF EXISTS temp."+quoteIdent(tmpName))
	}
	return nil
}

func readAutoincrementSeq(ctx context.Context, q sqlQueryer, table string) (int64, bool, error) {
	var hasSeqTable int
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='sqlite_sequence'").Scan(&hasSeqTable); err != nil {
		return 0, false, err
	}
	if hasSeqTable == 0 {
		return 0, false, nil
	}
	var seq int64
	err := q.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name = ?", table).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return seq, true, nil
}

func restoreAutoincrementSeq(ctx context.Context, q sqlQueryer, table, tmpName string, prevSeq int64, restore bool) error {
	var hasSeqTable int
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='sqlite_sequence'").Scan(&hasSeqTable); err != nil {
		return err
	}
	if hasSeqTable == 0 {
		return nil
	}
	if _, err := q.ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name = ?", tmpName); err != nil {
		return err
	}
	if !restore {
		return nil
	}
	var curSeq int64
	err := q.QueryRowContext(ctx, "SELECT seq FROM sqlite_sequence WHERE name = ?", table).Scan(&curSeq)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = q.ExecContext(ctx, "INSERT INTO sqlite_sequence(name, seq) VALUES(?, ?)", table, prevSeq)
		return err
	}
	if err != nil {
		return err
	}
	if curSeq < prevSeq {
		_, err = q.ExecContext(ctx, "UPDATE sqlite_sequence SET seq = ? WHERE name = ?", prevSeq, table)
		return err
	}
	return nil
}

func checkForeignKeys(ctx context.Context, q sqlQueryer, table string) error {
	rows, err := q.QueryContext(ctx, fmt.Sprintf("PRAGMA foreign_key_check(%s)", quoteIdent(table)))
	if err != nil {
		return fmt.Errorf("foreign key check on %s: %w", table, err)
	}
	defer rows.Close()
	if rows.Next() {
		var tbl, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&tbl, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("foreign key violation on %s", table)
		}
		return fmt.Errorf("foreign key violation on %s (rowid=%d references %s)", tbl, rowid.Int64, parent)
	}
	return rows.Err()
}

func diffSchemaSpec(expected, actual schemaSpec) []string {
	var diffs []string
	for _, t := range sortedKeys(expected.tables) {
		if _, isShadow := expected.shadowTables[t]; isShadow {
			continue
		}
		expTable := expected.tables[t]
		actTable, ok := actual.tables[t]
		if !ok {
			diffs = append(diffs, "missing table "+t)
			continue
		}
		if expTable.isVirtual {
			if !actTable.isVirtual || normalizeSQL(expTable.sql) != normalizeSQL(actTable.sql) {
				diffs = append(diffs, "virtual table definition mismatch "+t)
			}
			continue
		}
		for _, ec := range expTable.columns {
			ac, ok := actTable.colMap[strings.ToLower(ec.name)]
			if !ok {
				diffs = append(diffs, "missing column "+t+"."+ec.name)
				continue
			}
			if !columnsCompatible(ec, ac) {
				diffs = append(diffs, "column definition mismatch "+t+"."+ec.name)
			}
		}
		if !reflect.DeepEqual(expTable.foreignKeys, actTable.foreignKeys) {
			diffs = append(diffs, "foreign key mismatch "+t)
		}
		if !reflect.DeepEqual(expTable.uniqueConstraints, actTable.uniqueConstraints) {
			diffs = append(diffs, "unique constraint mismatch "+t)
		}
		if expTable.hasAutoincrement != actTable.hasAutoincrement {
			diffs = append(diffs, "autoincrement mismatch "+t)
		}
		if expTable.withoutRowID != actTable.withoutRowID || expTable.strict != actTable.strict || !reflect.DeepEqual(expTable.checkClauses, actTable.checkClauses) {
			diffs = append(diffs, "table options mismatch "+t)
		}
	}
	for _, idx := range sortedKeys(expected.indexes) {
		actIdx, ok := actual.indexes[idx]
		if !ok {
			diffs = append(diffs, "missing index "+idx)
			continue
		}
		if normalizeSQL(expected.indexes[idx].sql) != normalizeSQL(actIdx.sql) {
			diffs = append(diffs, "index definition mismatch "+idx)
		}
	}
	for _, v := range sortedKeys(expected.views) {
		actView, ok := actual.views[v]
		if !ok {
			diffs = append(diffs, "missing view "+v)
			continue
		}
		if normalizeSQL(expected.views[v].sql) != normalizeSQL(actView.sql) {
			diffs = append(diffs, "view definition mismatch "+v)
		}
	}
	for _, tr := range sortedKeys(expected.triggers) {
		actTrig, ok := actual.triggers[tr]
		if !ok {
			diffs = append(diffs, "missing trigger "+tr)
			continue
		}
		if normalizeSQL(expected.triggers[tr].sql) != normalizeSQL(actTrig.sql) {
			diffs = append(diffs, "trigger definition mismatch "+tr)
		}
	}
	return diffs
}

var createTablePrefixRE = regexp.MustCompile(`(?is)^(\s*CREATE\s+(?:TEMP(?:ORARY)?\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?)(?:"([^"]*(?:""[^"]*)*)"|` + "`" + `([^` + "`" + `]*)` + "`" + `|\[([^\]]*)\]|([A-Za-z_][A-Za-z0-9_$]*))`)

func rewriteCreateTableName(ddl, oldName, newName string) (string, error) {
	loc := createTablePrefixRE.FindStringSubmatchIndex(ddl)
	if loc == nil {
		return "", fmt.Errorf("cannot rewrite CREATE TABLE statement for %s", oldName)
	}
	return ddl[:loc[3]] + quoteIdent(newName) + ddl[loc[1]:], nil
}

func isVirtualTableSQL(ddl string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE VIRTUAL TABLE")
}

func isRowIDPrimaryKey(t tableSpec, col columnSpec) bool {
	if col.pk != 1 || normalizeType(col.typ) != "INTEGER" {
		return false
	}
	pkCount := 0
	for _, c := range t.columns {
		if c.pk > 0 {
			pkCount++
		}
	}
	return pkCount == 1
}

func normalizeType(typ string) string {
	return strings.ToUpper(strings.Join(strings.Fields(typ), " "))
}

func hasNonNullDefault(dflt sql.NullString) bool {
	if !dflt.Valid {
		return false
	}
	trimmed := strings.TrimSpace(dflt.String)
	return trimmed != "" && !strings.EqualFold(trimmed, "NULL")
}

func normalizeDefault(dflt sql.NullString) string {
	if !hasNonNullDefault(dflt) {
		return ""
	}
	return strings.TrimSpace(dflt.String)
}

func normalizeSQL(s string) string {
	// Strip line comments and collapse whitespace outside quoted literals.
	var b strings.Builder
	inSingle := false
	inDouble := false
	lastSpace := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inSingle && !inDouble && c == '-' && i+1 < len(s) && s[i+1] == '-' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			b.WriteByte(c)
			lastSpace = false
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			b.WriteByte(c)
			lastSpace = false
			continue
		}
		if !inSingle && !inDouble && (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteByte(c)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

func hasSQLKeyword(upperNormalized, keyword string) bool {
	idx := 0
	for {
		pos := strings.Index(upperNormalized[idx:], keyword)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(keyword)
		beforeOK := start == 0 || !isIdentChar(upperNormalized[start-1])
		afterOK := end == len(upperNormalized) || !isIdentChar(upperNormalized[end])
		if beforeOK && afterOK {
			return true
		}
		idx = start + 1
	}
}

func hasTrailingTableOption(upperNormalized, option string) bool {
	closeParen := strings.LastIndexByte(upperNormalized, ')')
	if closeParen < 0 || closeParen+1 >= len(upperNormalized) {
		return false
	}
	return hasSQLKeyword(upperNormalized[closeParen+1:], option)
}

func extractCheckClauses(upperNormalized string) []string {
	var clauses []string
	idx := 0
	for {
		pos := strings.Index(upperNormalized[idx:], "CHECK")
		if pos < 0 {
			break
		}
		start := idx + pos
		end := start + len("CHECK")
		beforeOK := start == 0 || !isIdentChar(upperNormalized[start-1])
		afterOK := end == len(upperNormalized) || !isIdentChar(upperNormalized[end])
		if beforeOK && afterOK {
			p := end
			for p < len(upperNormalized) && upperNormalized[p] == ' ' {
				p++
			}
			if p < len(upperNormalized) && upperNormalized[p] == '(' {
				depth := 0
				inSingle := false
				inDouble := false
				q := p
				for ; q < len(upperNormalized); q++ {
					ch := upperNormalized[q]
					if ch == '\'' && !inDouble {
						inSingle = !inSingle
						continue
					}
					if ch == '"' && !inSingle {
						inDouble = !inDouble
						continue
					}
					if inSingle || inDouble {
						continue
					}
					if ch == '(' {
						depth++
					} else if ch == ')' {
						depth--
						if depth == 0 {
							clauses = append(clauses, upperNormalized[p:q+1])
							idx = q + 1
							break
						}
					}
				}
				if depth == 0 {
					continue
				}
			}
		}
		idx = end
	}
	sort.Strings(clauses)
	return clauses
}

func isIdentChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (s *Store) Close() error {
	var first error
	if s.ReadDB != nil {
		first = s.ReadDB.Close()
	}
	if s.DB != nil {
		if err := s.DB.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Backup uses SQLite's online-consistent VACUUM INTO snapshot, not a live file copy.
func (s *Store) Backup(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("backup exists")
	}
	_, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", path)
	if err == nil {
		err = os.Chmod(path, 0600)
	}
	return err
}
