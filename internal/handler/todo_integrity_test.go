package handler_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestCreateTodoLeavesNoRowWhenTheWriteFails(t *testing.T) {
	f := newCommittedFixture(t)

	before := countTodos(t, f.db)
	release := lockTodos(t, f.db)

	rec := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": evidenceTitlePrefix + "transaction"}))

	release()
	waitForNoInsertOnTodos(t, f.db)
	after := countTodos(t, f.db)

	t.Logf("status=%d body=%q rows_before=%d rows_after_release=%d rows=%v", rec.Code, rec.Body.String(), before, after, todoTitles(t, f.db))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	if after != before {
		t.Errorf("rows after the failed write = %d, want %d: the client saw a failure but the write committed", after, before)
	}
}

func TestCreateTodoUnderConcurrency(t *testing.T) {
	f := newCommittedFixture(t)

	const writers = 3
	bodies := make([]string, writers)
	for i := range bodies {
		bodies[i] = mustJSON(t, map[string]string{"title": fmt.Sprintf("%sconcurrency-%d", evidenceTitlePrefix, i)})
	}

	results := make(chan *httptest.ResponseRecorder, writers)
	var wg sync.WaitGroup
	for _, body := range bodies {
		wg.Add(1)
		go func(body string) {
			defer wg.Done()

			results <- do(t, f.mux, http.MethodPost, "/todos", body)
		}(body)
	}
	wg.Wait()
	close(results)

	ids := make(map[int64]bool, writers)
	for rec := range results {
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusCreated, rec.Body.String())
		}

		id := decodeTodo(t, rec).ID
		if ids[id] {
			t.Errorf("id = %d came back twice, want a distinct identity value per writer", id)
		}
		ids[id] = true
	}

	t.Logf("writers=%d distinct_ids=%d", writers, len(ids))

	if len(ids) != writers {
		t.Errorf("distinct ids = %d, want %d", len(ids), writers)
	}
}
