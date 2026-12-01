package handler_test

import (
	"fmt"
	"net/http"
	"slices"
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

	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			rec := do(t, mux, method, "/todos", `{"title":"a"}`)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
			}
			if got, want := rec.Header().Get("Allow"), "GET, HEAD, POST"; got != want {
				t.Errorf("Allow = %q, want %q", got, want)
			}
		})
	}
}

func TestListTodosPagesThroughEveryRowNewestFirst(t *testing.T) {
	f := newFixture(t)
	clearTodos(t, f.tx)
	want := seedTodos(t, f.tx, 5)

	var got []int64
	target := "/todos?limit=2"
	for page := 1; ; page++ {
		rec := do(t, f.mux, http.MethodGet, target, "")
		t.Logf("GET %s -> status=%d body=%s", target, rec.Code, strings.TrimSpace(rec.Body.String()))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type = %q, want application/json", ct)
		}

		list := decodeList(t, rec)
		for _, todo := range list.Todos {
			if todo.Completed == nil || todo.Title == "" || todo.CreatedAt.IsZero() || todo.UpdatedAt.IsZero() {
				t.Errorf("todo = %+v, want every field filled", todo)
			}
		}
		got = append(got, listIDs(list)...)

		if list.NextCursor == nil {
			if page != 3 {
				t.Errorf("pages = %d, want 3 for 5 rows at limit 2", page)
			}
			break
		}
		if ids := listIDs(list); *list.NextCursor != ids[len(ids)-1] {
			t.Errorf("next_cursor = %d, want the last id on the page %d", *list.NextCursor, ids[len(ids)-1])
		}
		if page > 5 {
			t.Fatal("paging did not end, want next_cursor to become null")
		}
		target = fmt.Sprintf("/todos?limit=2&cursor=%d", *list.NextCursor)
	}

	if !slices.Equal(got, want) {
		t.Errorf("ids = %v, want %v", got, want)
	}
}

func TestListTodosReturnsAnEmptyArrayAndNullCursorWithoutRows(t *testing.T) {
	f := newFixture(t)
	clearTodos(t, f.tx)

	rec := do(t, f.mux, http.MethodGet, "/todos", "")
	t.Logf("status=%d body=%s", rec.Code, strings.TrimSpace(rec.Body.String()))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got, want := strings.TrimSpace(rec.Body.String()), `{"todos":[],"next_cursor":null}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestListTodosReturnsNullCursorWhenTheLastPageIsExactlyFull(t *testing.T) {
	f := newFixture(t)
	clearTodos(t, f.tx)
	want := seedTodos(t, f.tx, 3)

	rec := do(t, f.mux, http.MethodGet, "/todos?limit=3", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	list := decodeList(t, rec)
	if !slices.Equal(listIDs(list), want) {
		t.Errorf("ids = %v, want %v", listIDs(list), want)
	}
	if list.NextCursor != nil {
		t.Errorf("next_cursor = %d, want null", *list.NextCursor)
	}
}

func TestListTodosAppliesTheLimit(t *testing.T) {
	f := newFixture(t)
	clearTodos(t, f.tx)
	ids := seedTodos(t, f.tx, 150)

	for _, tc := range []struct {
		target string
		want   int
	}{
		{target: "/todos", want: 20},
		{target: "/todos?limit=1", want: 1},
		{target: "/todos?limit=100", want: 100},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := do(t, f.mux, http.MethodGet, tc.target, "")

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
			}
			list := decodeList(t, rec)
			t.Logf("rows=%d returned=%d", len(ids), len(list.Todos))

			if !slices.Equal(listIDs(list), ids[:tc.want]) {
				t.Errorf("ids = %v, want the newest %d", listIDs(list), tc.want)
			}
			if list.NextCursor == nil || *list.NextCursor != ids[tc.want-1] {
				t.Errorf("next_cursor = %v, want %d", list.NextCursor, ids[tc.want-1])
			}
		})
	}
}

func TestListTodosRejectsBadQueries(t *testing.T) {
	mux := newTestServer(t)

	for _, query := range []string{
		"limit=abc",
		"limit=",
		"limit=0",
		"limit=-1",
		"limit=101",
		"limit=1.5",
		"limit=99999999999999999999",
		"cursor=abc",
		"cursor=",
		"cursor=0",
		"cursor=-5",
		"cursor=1.5",
		"cursor=99999999999999999999",
	} {
		t.Run(query, func(t *testing.T) {
			rec := do(t, mux, http.MethodGet, "/todos?"+query, "")
			t.Logf("GET /todos?%s -> status=%d body=%s", query, rec.Code, strings.TrimSpace(rec.Body.String()))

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
