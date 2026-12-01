package handler_test

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCreateTodoUsesOneStatementWhateverTheRowCount(t *testing.T) {
	f := newFixture(t)

	f.hook.reset()
	emptyRec := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": evidenceTitlePrefix + "empty-table"}))
	emptyQueries := f.hook.queries()

	if emptyRec.Code != http.StatusCreated {
		t.Fatalf("status on an empty table = %d, want %d (body %q)", emptyRec.Code, http.StatusCreated, emptyRec.Body.String())
	}

	if _, err := f.tx.ExecContext(t.Context(),
		"INSERT INTO todos (title) SELECT ? || g FROM generate_series(1, 1000) AS g", evidenceTitlePrefix+"seed-"); err != nil {
		t.Fatalf("seeding 1000 rows error = %v", err)
	}
	rows := countTodos(t, f.tx)

	f.hook.reset()
	fullRec := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": evidenceTitlePrefix + "full-table"}))
	fullQueries := f.hook.queries()

	if fullRec.Code != http.StatusCreated {
		t.Fatalf("status with %d rows = %d, want %d (body %q)", rows, fullRec.Code, http.StatusCreated, fullRec.Body.String())
	}

	t.Logf("rows=%d statements_per_request: empty_table=%d existing_rows_%d=%d", rows, len(emptyQueries), rows, len(fullQueries))

	if len(emptyQueries) != 1 {
		t.Errorf("statements on an empty table = %d, want 1", len(emptyQueries))
	}
	if len(fullQueries) != len(emptyQueries) {
		t.Errorf("statements with %d rows = %d, want %d", rows, len(fullQueries), len(emptyQueries))
	}
}

func TestCreateTodoGivesUpWhenTheDatabaseDoesNotAnswer(t *testing.T) {
	f := newFixture(t)
	lockTodos(t, f.db)

	done := make(chan *httptest.ResponseRecorder, 1)
	start := time.Now()
	go func() {
		done <- do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": evidenceTitlePrefix + "slow-peer"}))
	}()

	select {
	case rec := <-done:
		elapsed := time.Since(start)
		t.Logf("elapsed=%s status=%d body=%q", elapsed, rec.Code, strings.TrimSpace(rec.Body.String()))

		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
		if elapsed > 8*time.Second {
			t.Errorf("elapsed = %s, want the database call to give up before the 10s server write timeout", elapsed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the handler did not return within 10s, want the database call bounded by a timeout")
	}
}

func TestCreateTodoKeepsServingAfterAFailure(t *testing.T) {
	f := newCommittedFixture(t)
	release := lockTodos(t, f.db)

	failed := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": evidenceTitlePrefix + "failure"}))
	t.Logf("failed status=%d body=%q", failed.Code, strings.TrimSpace(failed.Body.String()))

	if failed.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", failed.Code, http.StatusInternalServerError)
	}
	if body := failed.Body.String(); strings.Contains(body, "todos") || strings.Contains(body, "SQL") {
		t.Errorf("body = %q, want no database detail in the response", body)
	}

	release()

	rec := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": evidenceTitlePrefix + "after-failure"}))
	t.Logf("status after the failure=%d body=%q", rec.Code, strings.TrimSpace(rec.Body.String()))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status after the failure = %d, want %d (body %q)", rec.Code, http.StatusCreated, rec.Body.String())
	}
}

func TestListTodosUsesOneCappedStatementWhateverTheRowCount(t *testing.T) {
	f := newFixture(t)
	clearTodos(t, f.tx)

	f.hook.reset()
	emptyRec := do(t, f.mux, http.MethodGet, "/todos?limit=100", "")
	emptyQueries := f.hook.queries()

	if emptyRec.Code != http.StatusOK {
		t.Fatalf("status on an empty table = %d, want %d (body %q)", emptyRec.Code, http.StatusOK, emptyRec.Body.String())
	}

	seedTodos(t, f.tx, 10000)
	rows := countTodos(t, f.tx)

	f.hook.reset()
	fullRec := do(t, f.mux, http.MethodGet, "/todos?limit=100", "")
	fullQueries := f.hook.queries()

	if fullRec.Code != http.StatusOK {
		t.Fatalf("status with %d rows = %d, want %d (body %q)", rows, fullRec.Code, http.StatusOK, fullRec.Body.String())
	}
	returned := len(decodeList(t, fullRec).Todos)

	t.Logf("rows=%d returned=%d statements_per_request: empty_table=%d existing_rows_%d=%d", rows, returned, len(emptyQueries), rows, len(fullQueries))
	for _, q := range fullQueries {
		t.Logf("query=%s", q.query)
	}

	if len(emptyQueries) != 1 {
		t.Errorf("statements on an empty table = %d, want 1", len(emptyQueries))
	}
	if len(fullQueries) != len(emptyQueries) {
		t.Errorf("statements with %d rows = %d, want %d", rows, len(fullQueries), len(emptyQueries))
	}
	if returned != 100 {
		t.Errorf("returned = %d, want the 100 row cap", returned)
	}
	if len(fullQueries) == 1 && !strings.Contains(fullQueries[0].query, "LIMIT 101") {
		t.Errorf("query = %s, want LIMIT 101 so that the database reads at most one row past the page", fullQueries[0].query)
	}
}

func TestListTodosScansThePrimaryKeyIndex(t *testing.T) {
	f := newFixture(t)
	ids := seedTodos(t, f.tx, 10000)
	if _, err := f.tx.ExecContext(t.Context(), "ANALYZE todos"); err != nil {
		t.Fatalf("ANALYZE error = %v", err)
	}

	for _, target := range []string{"/todos", fmt.Sprintf("/todos?cursor=%d&limit=100", ids[len(ids)/2])} {
		t.Run(target, func(t *testing.T) {
			f.hook.reset()
			rec := do(t, f.mux, http.MethodGet, target, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
			}
			queries := f.hook.queries()
			if len(queries) != 1 {
				t.Fatalf("statements = %d, want 1", len(queries))
			}

			var plan []string
			if err := f.tx.NewRaw("EXPLAIN "+queries[0].query).Scan(t.Context(), &plan); err != nil {
				t.Fatalf("EXPLAIN error = %v", err)
			}
			text := strings.Join(plan, "\n")
			t.Logf("query=%s\nplan:\n%s", queries[0].query, text)

			if !strings.Contains(text, "Index Scan") || !strings.Contains(text, "todos_pkey") {
				t.Errorf("plan does not use todos_pkey, want an Index Scan")
			}
			if strings.Contains(text, "Seq Scan") || strings.Contains(text, "Sort") {
				t.Errorf("plan has a Seq Scan or Sort, want the index to provide the order")
			}
		})
	}
}

func TestListTodosGivesUpWhenTheDatabaseDoesNotAnswer(t *testing.T) {
	f := newFixture(t)
	lockTodos(t, f.db)

	done := make(chan *httptest.ResponseRecorder, 1)
	start := time.Now()
	go func() {
		done <- do(t, f.mux, http.MethodGet, "/todos", "")
	}()

	select {
	case rec := <-done:
		elapsed := time.Since(start)
		t.Logf("elapsed=%s status=%d body=%q", elapsed, rec.Code, strings.TrimSpace(rec.Body.String()))

		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
		}
		if elapsed > 8*time.Second {
			t.Errorf("elapsed = %s, want the database call to give up before the 10s server write timeout", elapsed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the handler did not return within 10s, want the database call bounded by a timeout")
	}
}

func TestListTodosLogsTheDatabaseErrorButHidesItFromTheResponse(t *testing.T) {
	f := newCommittedFixture(t)

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	restore := hideTodos(t, f.db)
	failed := do(t, f.mux, http.MethodGet, "/todos", "")
	restore()

	t.Logf("status=%d body=%q log=%q", failed.Code, strings.TrimSpace(failed.Body.String()), logs.String())

	if failed.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", failed.Code, http.StatusInternalServerError)
	}
	if got, want := decodeError(t, failed), "failed to list todos"; got != want {
		t.Errorf("error = %q, want the fixed message %q", got, want)
	}
	if body := failed.Body.String(); strings.Contains(body, "relation") || strings.Contains(body, "SQLSTATE") || strings.Contains(body, "does not exist") {
		t.Errorf("body = %q, want no database detail in the response", body)
	}
	if !strings.Contains(logs.String(), "does not exist") {
		t.Errorf("log = %q, want the database error recorded for the operator", logs.String())
	}

	rec := do(t, f.mux, http.MethodGet, "/todos", "")
	t.Logf("status after the failure=%d", rec.Code)

	if rec.Code != http.StatusOK {
		t.Fatalf("status after the failure = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
	}
}
