package handler_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCreateTodoReturnsTheTrimmedTodo(t *testing.T) {
	mux := newTestServer(t)
	before := time.Now()

	rec := do(t, mux, http.MethodPost, "/todos", `{"title":"  buy milk  "}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", got)
	}

	got := decodeTodo(t, rec)
	if got.ID <= 0 {
		t.Errorf("id = %d, want > 0", got.ID)
	}
	if got.Title != "buy milk" {
		t.Errorf("title = %q, want %q", got.Title, "buy milk")
	}
	if *got.Completed {
		t.Error("completed = true, want false")
	}
	if got.CreatedAt.Before(before.Add(-time.Minute)) {
		t.Errorf("created_at = %s, want the database default", got.CreatedAt)
	}
	if !got.UpdatedAt.Equal(got.CreatedAt) {
		t.Errorf("updated_at = %s, want %s", got.UpdatedAt, got.CreatedAt)
	}
}

func TestCreateTodoRejectsNulInTitle(t *testing.T) {
	f := newCommittedFixture(t)

	for _, tc := range []struct {
		name  string
		title string
	}{
		{name: "trailing", title: evidenceTitlePrefix + "nul\x00"},
		{name: "leading", title: "\x00" + evidenceTitlePrefix + "nul"},
		{name: "middle", title: evidenceTitlePrefix + "a\x00b"},
		{name: "only", title: "\x00"},
		{name: "surrounded by spaces", title: "  " + evidenceTitlePrefix + "nul\x00  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := countTodos(t, f.db)

			rec := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": tc.title}))

			after := countTodos(t, f.db)
			t.Logf("status=%d body=%q rows_before=%d rows_after=%d", rec.Code, strings.TrimSpace(rec.Body.String()), before, after)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			decodeError(t, rec)
			if after != before {
				t.Errorf("rows after the rejection = %d, want %d", after, before)
			}
		})
	}
}

func TestCreateTodoAcceptsTheTitleBoundaries(t *testing.T) {
	mux := newTestServer(t)

	for _, tc := range []struct {
		name  string
		title string
	}{
		{name: "1 rune", title: "a"},
		{name: "255 runes", title: strings.Repeat("a", 255)},
		{name: "255 multibyte runes", title: strings.Repeat("あ", 255)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": tc.title}))

			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusCreated, rec.Body.String())
			}
			if got := decodeTodo(t, rec); got.Title != tc.title {
				t.Errorf("title = %q, want %q", got.Title, tc.title)
			}
		})
	}
}

func TestCreateTodoRejectsBadRequests(t *testing.T) {
	mux := newTestServer(t)

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "blank title", body: `{"title":"   "}`},
		{name: "empty title", body: `{"title":""}`},
		{name: "256 runes", body: `{"title":"` + strings.Repeat("a", 256) + `"}`},
		{name: "256 multibyte runes", body: `{"title":"` + strings.Repeat("あ", 256) + `"}`},
		{name: "unknown field", body: `{"title":"a","id":99}`},
		{name: "completed is not settable", body: `{"title":"a","completed":true}`},
		{name: "broken json", body: `not json`},
		{name: "empty object", body: `{}`},
		{name: "null title", body: `{"title":null}`},
		{name: "wrong title type", body: `{"title":42}`},
		{name: "array body", body: `[{"title":"a"}]`},
		{name: "empty body", body: ``},
		{name: "oversized body", body: `{"title":"` + strings.Repeat("a", 1<<20) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, mux, http.MethodPost, "/todos", tc.body)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			decodeError(t, rec)
		})
	}
}

func TestCreateTodoRejectsOtherMethods(t *testing.T) {
	mux := newTestServer(t)

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			rec := do(t, mux, method, "/todos", `{"title":"a"}`)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("Allow = %q, want %q", got, http.MethodPost)
			}
		})
	}
}
