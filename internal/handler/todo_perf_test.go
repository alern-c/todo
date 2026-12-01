package handler_test

import (
	"net/http"
	"net/http/httptest"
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
