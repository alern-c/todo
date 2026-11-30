package handler_test

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"todo/internal/handler"
	"todo/internal/repository"
)

const evidenceTitlePrefix = "evidence-"

type fixture struct {
	mux  http.Handler
	db   *bun.DB
	tx   bun.Tx
	hook *recordingHook
}

func openTestDB(t *testing.T) *bun.DB {
	t.Helper()

	dsn := cmp.Or(os.Getenv("DATABASE_URL"), "postgres://todo:todo@localhost:55432/todo?sslmode=disable")
	db, err := repository.Open(t.Context(), dsn)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { db.Close() })

	return db
}

func newMux(db bun.IDB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /todos", handler.New(db).Create)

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

type queryRecord struct {
	template string
	args     []any
}

type recordingHook struct {
	mu    sync.Mutex
	items []queryRecord
}

func (h *recordingHook) BeforeQuery(ctx context.Context, ev *bun.QueryEvent) context.Context {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.items = append(h.items, queryRecord{template: ev.QueryTemplate, args: ev.QueryArgs})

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
