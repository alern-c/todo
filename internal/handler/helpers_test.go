package handler_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"todo/internal/handler"
	"todo/internal/repository"
)

const (
	evidenceTitlePrefix = "evidence-"
	testSchema          = "handler_test"
	testDSN             = "postgres://todo:todo@localhost:55432/todo?sslmode=disable"
)

type fixture struct {
	mux  http.Handler
	db   *bun.DB
	tx   bun.Tx
	hook *recordingHook
}

func TestMain(m *testing.M) {
	os.Exit(runWithTestSchema(m))
}

func runWithTestSchema(m *testing.M) int {
	ctx := context.Background()

	setup, err := repository.Open(ctx, baseDSN())
	if err != nil {
		fmt.Fprintf(os.Stderr, "open database: %v\n", err)
		return 1
	}
	defer setup.Close()

	ddl, err := os.ReadFile(filepath.Join("..", "..", "migrations", "001_create_todos.sql"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "read migration: %v\n", err)
		return 1
	}

	if _, err := setup.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+testSchema+" CASCADE"); err != nil {
		fmt.Fprintf(os.Stderr, "drop schema: %v\n", err)
		return 1
	}
	if _, err := setup.ExecContext(ctx, "CREATE SCHEMA "+testSchema); err != nil {
		fmt.Fprintf(os.Stderr, "create schema: %v\n", err)
		return 1
	}

	conn, err := setup.Conn(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "take connection: %v\n", err)
		return 1
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "SET search_path TO "+testSchema); err != nil {
		fmt.Fprintf(os.Stderr, "set search_path: %v\n", err)
		return 1
	}
	if _, err := conn.ExecContext(ctx, string(ddl)); err != nil {
		fmt.Fprintf(os.Stderr, "run migration: %v\n", err)
		return 1
	}

	return m.Run()
}

func baseDSN() string {
	return cmp.Or(os.Getenv("DATABASE_URL"), testDSN)
}

func testSchemaDSN() string {
	separator := "?"
	if strings.Contains(baseDSN(), "?") {
		separator = "&"
	}

	return baseDSN() + separator + "search_path=" + testSchema
}

func openTestDB(t *testing.T) *bun.DB {
	t.Helper()

	db, err := repository.Open(t.Context(), testSchemaDSN())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { db.Close() })

	return db
}

func newMux(db bun.IDB) http.Handler {
	mux := http.NewServeMux()
	todos := handler.New(db)
	mux.HandleFunc("POST /todos", todos.Create)
	mux.HandleFunc("GET /todos", todos.List)

	return mux
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	db := openTestDB(t)
	hook := &recordingHook{}
	db.AddQueryHook(hook)

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("BeginTx() error = %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })

	return fixture{mux: newMux(tx), db: db, tx: tx, hook: hook}
}

func newCommittedFixture(t *testing.T) fixture {
	t.Helper()

	db := openTestDB(t)
	hook := &recordingHook{}
	db.AddQueryHook(hook)

	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), "DELETE FROM todos WHERE title LIKE ?", evidenceTitlePrefix+"%"); err != nil {
			t.Logf("cleanup of %s* rows error = %v", evidenceTitlePrefix, err)
		}
	})

	return fixture{mux: newMux(db), db: db, hook: hook}
}

func newTestServer(t *testing.T) http.Handler {
	t.Helper()

	return newFixture(t).mux
}

func do(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

type todoResponse struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Completed *bool     `json:"completed"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func decodeTodo(t *testing.T, rec *httptest.ResponseRecorder) todoResponse {
	t.Helper()

	var got todoResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("Unmarshal(%q) error = %v", rec.Body.String(), err)
	}
	if got.Completed == nil {
		t.Fatalf("body = %q, want a \"completed\" field", rec.Body.String())
	}

	return got
}

type listResponse struct {
	Todos      []todoResponse `json:"todos"`
	NextCursor *int64         `json:"next_cursor"`
}

func decodeList(t *testing.T, rec *httptest.ResponseRecorder) listResponse {
	t.Helper()

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("Unmarshal(%q) error = %v", rec.Body.String(), err)
	}
	for _, key := range []string{"todos", "next_cursor"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("body = %q, want a %q field", rec.Body.String(), key)
		}
	}
	if string(raw["todos"]) == "null" {
		t.Fatalf("body = %q, want \"todos\" to be an array, not null", rec.Body.String())
	}

	var got listResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("Unmarshal(%q) error = %v", rec.Body.String(), err)
	}

	return got
}

func listIDs(list listResponse) []int64 {
	ids := make([]int64, 0, len(list.Todos))
	for _, todo := range list.Todos {
		ids = append(ids, todo.ID)
	}

	return ids
}

func clearTodos(t *testing.T, db bun.IDB) {
	t.Helper()

	if _, err := db.NewRaw("DELETE FROM todos").Exec(t.Context()); err != nil {
		t.Fatalf("clearing todos error = %v", err)
	}
}

func seedTodos(t *testing.T, db bun.IDB, n int) []int64 {
	t.Helper()

	var ids []int64
	if err := db.NewRaw(
		"INSERT INTO todos (title) SELECT ? || g FROM generate_series(1, ?) AS g RETURNING id", evidenceTitlePrefix+"seed-", n,
	).Scan(t.Context(), &ids); err != nil {
		t.Fatalf("seeding %d rows error = %v", n, err)
	}
	slices.Sort(ids)
	slices.Reverse(ids)

	return ids
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()

	var got struct {
		Error *string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("Unmarshal(%q) error = %v", rec.Body.String(), err)
	}
	if got.Error == nil || *got.Error == "" {
		t.Fatalf("body = %q, want a non-empty \"error\" field", rec.Body.String())
	}

	return *got.Error
}

func mustJSON(t *testing.T, body any) string {
	t.Helper()

	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	return string(encoded)
}

func countTodos(t *testing.T, db bun.IDB) int {
	t.Helper()

	var got int
	if err := db.NewRaw("SELECT count(*) FROM todos").Scan(t.Context(), &got); err != nil {
		t.Fatalf("count of todos error = %v", err)
	}

	return got
}

func waitForNoInsertOnTodos(t *testing.T, db *bun.DB) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var running int
		if err := db.NewRaw(`
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND state = 'active' AND query LIKE 'INSERT INTO "todos"%'
		`).Scan(t.Context(), &running); err != nil {
			t.Fatalf("count of in-flight inserts error = %v", err)
		}
		if running == 0 {
			return
		}

		time.Sleep(50 * time.Millisecond)
	}

	t.Fatal("an INSERT into todos was still running, want it to have finished or been cancelled")
}

func todoTitles(t *testing.T, db bun.IDB) []string {
	t.Helper()

	var got []string
	if err := db.NewRaw("SELECT title FROM todos ORDER BY id").Scan(t.Context(), &got); err != nil {
		t.Fatalf("titles of todos error = %v", err)
	}

	return got
}

type queryRecord struct {
	template string
	query    string
	args     []any
}

type recordingHook struct {
	mu    sync.Mutex
	items []queryRecord
}

func (h *recordingHook) BeforeQuery(ctx context.Context, ev *bun.QueryEvent) context.Context {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.items = append(h.items, queryRecord{template: ev.QueryTemplate, query: ev.Query, args: ev.QueryArgs})

	return ctx
}

func (h *recordingHook) AfterQuery(context.Context, *bun.QueryEvent) {}

func (h *recordingHook) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.items = nil
}

func (h *recordingHook) queries() []queryRecord {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]queryRecord(nil), h.items...)
}

func lockTodos(t *testing.T, db *bun.DB) (release func()) {
	t.Helper()

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("BeginTx() for the lock error = %v", err)
	}
	if _, err := tx.ExecContext(t.Context(), "LOCK TABLE todos IN ACCESS EXCLUSIVE MODE"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("LOCK TABLE error = %v", err)
	}

	var once sync.Once
	release = func() { once.Do(func() { _ = tx.Rollback() }) }
	t.Cleanup(release)

	return release
}

func hideTodos(t *testing.T, db *bun.DB) (restore func()) {
	t.Helper()

	rename := func(from, to string) error {
		_, err := db.ExecContext(context.Background(), "ALTER TABLE IF EXISTS "+from+" RENAME TO "+to)
		return err
	}
	if err := rename("todos", "todos_hidden"); err != nil {
		t.Fatalf("rename todos error = %v", err)
	}

	restore = func() {
		if err := rename("todos_hidden", "todos"); err != nil {
			t.Logf("restore of the todos table error = %v", err)
		}
	}
	t.Cleanup(restore)

	return restore
}
