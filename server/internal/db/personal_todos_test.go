package db

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"path"
	"slices"
	"testing"
	"time"
)

func TestPersonalTodoDetailsAndLedgerEditRollBackTogether(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	todo := TodoRow{ID: "legacy-note", Title: "An existing note", CreatedAt: now, UpdatedAt: now}
	if err := d.CreateTodo(ctx, todo); err != nil {
		t.Fatal(err)
	}
	_, err := d.EditTodo(ctx, todo.ID, TodoEdit{
		Title: new("A changed title"), PersonalFields: &PersonalTodoFieldsEdit{Checklist: json.RawMessage(`{`)},
	}, now)
	if err == nil {
		t.Fatal("invalid JSONB unexpectedly committed")
	}
	item, err := d.GetTodo(ctx, todo.ID)
	if err != nil || item.Title != todo.Title {
		t.Fatalf("ledger row after rollback: %+v, %v", item, err)
	}
	details, err := d.PersonalTodoDetails(ctx, []string{todo.ID})
	if err != nil || len(details) != 0 {
		t.Fatalf("checklist details after rollback: %+v, %v", details, err)
	}
}

func TestPersonalTodoMigration(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_personal_todos.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("personal to-do manager migration: %v, %v", files, err)
	}
	if !slices.Contains(ManagerTables(), "pt_items") || slices.Contains(HubTables(), "pt_items") {
		t.Fatal("pt_items must belong to the manager")
	}
	version, err := migrationVersion(path.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	d, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v < version }, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ('legacy-item', 'An existing note')`); err != nil {
		t.Fatal(err)
	}
	const read = `SELECT to_jsonb(todos) FROM todos WHERE id = 'legacy-item'`
	var before, after []byte
	if err := d.pool.QueryRow(ctx, read).Scan(&before); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	row := TodoRow{ID: "personal-item", Title: "Buy milk", CreatedAt: now, UpdatedAt: now}
	if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{}); err == nil {
		t.Fatal("capture succeeded without its membership table")
	}
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM todos WHERE id = $1)`, row.ID).Scan(&exists); err != nil || exists {
		t.Fatalf("failed capture left a todo: %v, %v", exists, err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, read).Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy row after upgrade = %s, want %s, err = %v", after, before, err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO pt_items (todo_id) VALUES ('legacy-item')`); err != nil {
		t.Fatal(err)
	}
	detailFiles, err := fs.Glob(migrations, "migrations/manager/*_personal_todo_details.sql")
	if err != nil || len(detailFiles) != 1 {
		t.Fatalf("personal checklist details migration: %v, %v", detailFiles, err)
	}
	detailVersion, err := migrationVersion(path.Base(detailFiles[0]))
	if err != nil {
		t.Fatal(err)
	}
	// The details arrive late, after every other migration; the storage checks on their tables (#21857) can only come
	// with them or after, never before, so they stay out of the earlier pass too.
	checkFiles, err := fs.Glob(migrations, "migrations/manager/*_personal_todo_storage_checks.sql")
	if err != nil || len(checkFiles) != 1 {
		t.Fatalf("personal to-do storage checks migration: %v, %v", checkFiles, err)
	}
	checkVersion, err := migrationVersion(path.Base(checkFiles[0]))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v != detailVersion && v != checkVersion }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, read).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return true }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, read).Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy row after checklist details upgrade = %s, want %s, err = %v", after, before, err)
	}
	if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{}); err != nil {
		t.Fatal(err)
	}
	ids := []string{"legacy-item", row.ID}
	details, err := d.PersonalTodoDetails(ctx, ids)
	if err != nil || len(details) != 2 {
		t.Fatalf("personal details = %v, err = %v", details, err)
	}
	for _, id := range ids {
		fields := details[id]
		if fields.Section != "" || string(fields.Checklist) != "[]" || string(fields.Handoffs) != "[]" {
			t.Fatalf("defaults for %s = %+v", id, fields)
		}
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM todos WHERE id = ANY($1)`, ids); err != nil {
		t.Fatal(err)
	}
	if details, err := d.PersonalTodoDetails(ctx, ids); err != nil || len(details) != 0 {
		t.Fatalf("details after deletion = %v, err = %v", details, err)
	}
}
