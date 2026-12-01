package handler_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestCreateTodoStoresUntrustedTitlesLiterally(t *testing.T) {
	f := newFixture(t)

	titles := []string{
		`'; DROP TABLE todos; --`,
		`a' OR '1'='1`,
		`" OR 1=1 --`,
	}
	before := countTodos(t, f.tx)

	f.hook.reset()
	for _, title := range titles {
		rec := do(t, f.mux, http.MethodPost, "/todos", mustJSON(t, map[string]string{"title": title}))

		if rec.Code != http.StatusCreated {
			t.Fatalf("status for %q = %d, want %d (body %q)", title, rec.Code, http.StatusCreated, rec.Body.String())
		}
		if got := decodeTodo(t, rec); got.Title != title {
			t.Errorf("stored title = %q, want %q", got.Title, title)
		}
	}
	queries := f.hook.queries()

	for _, q := range queries {
		if !strings.HasPrefix(q.template, `INSERT INTO "todos"`) {
			t.Errorf("statement = %q, want a single INSERT into todos", q.template)
		}
		if strings.Contains(q.template, "standard_conforming_strings") || strings.Contains(q.template, "SET ") {
			t.Errorf("statement = %q, want no session or statement manipulation", q.template)
		}
	}
	after := countTodos(t, f.tx)

	t.Logf("titles=%d statements=%d rows_before=%d rows_after=%d", len(titles), len(queries), before, after)
	for _, q := range queries {
		t.Logf("template=%q", q.template)
	}

	if len(queries) != len(titles) {
		t.Errorf("statements = %d, want %d (one INSERT per title)", len(queries), len(titles))
	}
	if after-before != len(titles) {
		t.Errorf("rows added = %d, want %d", after-before, len(titles))
	}
}

func TestCreateTodoRejectsInvalidInputBeforeItReachesTheDatabase(t *testing.T) {
	f := newFixture(t)

	bodies := []string{
		`{"title":""}`,
		`{"title":"   "}`,
		`{"title":"` + strings.Repeat("a", 256) + `"}`,
		`{"title":"` + strings.Repeat("あ", 256) + `"}`,
		`{"title":null}`,
		`{"title":42}`,
		`{"title":"a","completed":true}`,
		`{"title":"a","id":99}`,
		`{"title":"abc\u0000"}`,
		`{"title":"\u0000"}`,
		`not json`,
	}
	before := countTodos(t, f.tx)

	f.hook.reset()
	for _, body := range bodies {
		if rec := do(t, f.mux, http.MethodPost, "/todos", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("status for %q = %d, want %d", body, rec.Code, http.StatusBadRequest)
		}
	}
	queries := f.hook.queries()
	after := countTodos(t, f.tx)

	t.Logf("rejected_bodies=%d statements=%d rows_before=%d rows_after=%d", len(bodies), len(queries), before, after)

	if len(queries) != 0 {
		t.Errorf("statements = %d, want 0 so that rejected input never reaches the database", len(queries))
	}
	if after != before {
		t.Errorf("rows after rejected input = %d, want %d", after, before)
	}
}
