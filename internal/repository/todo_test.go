package repository_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"todo/internal/model"
	"todo/internal/repository"
)

func openTestDB(t *testing.T) *bun.DB {
	t.Helper()

	db, err := repository.Open(t.Context(), testDSN())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { db.Close() })

	return db
}

func openTestTx(t *testing.T, db *bun.DB) bun.Tx {
	t.Helper()

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("BeginTx() error = %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })

	return tx
}

func TestCreateTodoFillsDBGeneratedColumns(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))
	ctx := t.Context()

	before := time.Now()
	todo := &model.Todo{Title: "buy milk"}

	if err := repository.CreateTodo(ctx, tx, todo); err != nil {
		t.Fatalf("CreateTodo() error = %v", err)
	}

	if todo.ID <= 0 {
		t.Errorf("ID = %d, want > 0", todo.ID)
	}
	if got := todo.Title; got != "buy milk" {
		t.Errorf("Title = %q, want %q", got, "buy milk")
	}
	if todo.Completed {
		t.Error("Completed = true, want false")
	}
	if todo.CreatedAt.IsZero() {
		t.Error("CreatedAt is zero, want the database default")
	}
	if todo.CreatedAt.Before(before.Add(-time.Minute)) {
		t.Errorf("CreatedAt = %s, want the database default rather than a zero value", todo.CreatedAt)
	}
	if !todo.UpdatedAt.Equal(todo.CreatedAt) {
		t.Errorf("UpdatedAt = %s, want %s", todo.UpdatedAt, todo.CreatedAt)
	}

	var stored model.Todo
	if err := tx.NewSelect().Model(&stored).Where("id = ?", todo.ID).Scan(ctx); err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	if stored != *todo {
		t.Errorf("stored = %+v, want %+v", stored, *todo)
	}
}

func TestCreateTodoAssignsADistinctIDPerRow(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))
	ctx := t.Context()

	first := &model.Todo{Title: "first"}
	second := &model.Todo{Title: "second"}
	for _, todo := range []*model.Todo{first, second} {
		if err := repository.CreateTodo(ctx, tx, todo); err != nil {
			t.Fatalf("CreateTodo(%q) error = %v", todo.Title, err)
		}
	}

	if first.ID == second.ID {
		t.Fatalf("both rows got ID = %d, want distinct identity values", first.ID)
	}
}

func TestCreateTodoAcceptsTheTitleBoundaries(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))

	for _, tc := range []struct {
		name  string
		title string
	}{
		{name: "1 rune", title: "a"},
		{name: "255 runes", title: strings.Repeat("a", 255)},
		{name: "255 multibyte runes", title: strings.Repeat("あ", 255)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			todo := &model.Todo{Title: tc.title}
			if err := repository.CreateTodo(t.Context(), tx, todo); err != nil {
				t.Fatalf("CreateTodo() error = %v", err)
			}
			if todo.ID <= 0 {
				t.Errorf("ID = %d, want > 0", todo.ID)
			}
		})
	}
}

func TestCreateTodoRejectsTitlesTheConstraintForbids(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))

	for _, tc := range []struct {
		name  string
		title string
	}{
		{name: "empty", title: ""},
		{name: "blank", title: "   "},
		{name: "256 runes", title: strings.Repeat("a", 256)},
		{name: "256 multibyte runes", title: strings.Repeat("あ", 256)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			todo := &model.Todo{Title: tc.title}
			if err := repository.CreateTodo(t.Context(), tx, todo); err == nil {
				t.Fatalf("CreateTodo() error = nil, want a constraint violation")
			}
		})
	}
}

func TestCreateTodoCompletedMatchesTheColumnDefault(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))
	ctx := t.Context()

	todo := &model.Todo{Title: "from bun"}
	if err := repository.CreateTodo(ctx, tx, todo); err != nil {
		t.Fatalf("CreateTodo() error = %v", err)
	}

	if _, err := tx.NewRaw("INSERT INTO todos (title) VALUES (?)", "from sql default").Exec(ctx); err != nil {
		t.Fatalf("insert with the column default error = %v", err)
	}
	if _, err := tx.NewRaw("INSERT INTO todos (title, completed) VALUES (?, false)", "from sql explicit false").Exec(ctx); err != nil {
		t.Fatalf("insert with an explicit false error = %v", err)
	}

	completedOf := func(title string) bool {
		t.Helper()

		var got []bool
		if err := tx.NewSelect().
			Table("todos").
			Column("completed").
			Where("title = ?", title).
			Scan(ctx, &got); err != nil {
			t.Fatalf("select completed of %q error = %v", title, err)
		}
		if len(got) != 1 {
			t.Fatalf("rows for %q = %d, want 1", title, len(got))
		}

		return got[0]
	}

	for _, title := range []string{"from bun", "from sql default", "from sql explicit false"} {
		if got := completedOf(title); got {
			t.Errorf("completed of %q = true, want false", title)
		}
	}
}

func seedTodos(t *testing.T, db bun.IDB, titles ...string) []model.Todo {
	t.Helper()

	todos := make([]model.Todo, 0, len(titles))
	for _, title := range titles {
		todo := model.Todo{Title: title}
		if err := repository.CreateTodo(t.Context(), db, &todo); err != nil {
			t.Fatalf("CreateTodo(%q) error = %v", title, err)
		}
		todos = append(todos, todo)
	}

	return todos
}

func idsOf(todos []model.Todo) []int64 {
	ids := make([]int64, 0, len(todos))
	for _, todo := range todos {
		ids = append(ids, todo.ID)
	}

	return ids
}

func countBelow(t *testing.T, db bun.IDB, id int64) int {
	t.Helper()

	var got int
	if err := db.NewRaw("SELECT count(*) FROM todos WHERE id < ?", id).Scan(t.Context(), &got); err != nil {
		t.Fatalf("count below %d error = %v", id, err)
	}

	return got
}

func TestListTodosPagesByIDDescending(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))
	ctx := t.Context()
	seeded := seedTodos(t, tx, "a", "b", "c", "d", "e")

	first, next, err := repository.ListTodos(ctx, tx, seeded[4].ID+1, 2)
	if err != nil {
		t.Fatalf("ListTodos() error = %v", err)
	}
	if got, want := idsOf(first), []int64{seeded[4].ID, seeded[3].ID}; !slices.Equal(got, want) {
		t.Fatalf("first page ids = %v, want %v", got, want)
	}
	if first[0] != seeded[4] {
		t.Errorf("first row = %+v, want %+v", first[0], seeded[4])
	}
	if next == nil || *next != seeded[3].ID {
		t.Fatalf("next cursor = %v, want %d", next, seeded[3].ID)
	}

	second, next, err := repository.ListTodos(ctx, tx, *next, 2)
	if err != nil {
		t.Fatalf("ListTodos() error = %v", err)
	}
	if got, want := idsOf(second), []int64{seeded[2].ID, seeded[1].ID}; !slices.Equal(got, want) {
		t.Fatalf("second page ids = %v, want %v", got, want)
	}
	if next == nil || *next != seeded[1].ID {
		t.Fatalf("next cursor = %v, want %d", next, seeded[1].ID)
	}
}

func TestListTodosWithoutCursorStartsFromTheNewest(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))
	seeded := seedTodos(t, tx, "old", "new")

	got, _, err := repository.ListTodos(t.Context(), tx, 0, 2)
	if err != nil {
		t.Fatalf("ListTodos() error = %v", err)
	}
	if ids, want := idsOf(got), []int64{seeded[1].ID, seeded[0].ID}; !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
}

func TestListTodosReportsNoNextPageWhenTheRestFitsTheLimit(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))
	ctx := t.Context()
	seeded := seedTodos(t, tx, "a", "b", "c")
	cursor := seeded[2].ID
	rest := countBelow(t, tx, cursor)

	exact, next, err := repository.ListTodos(ctx, tx, cursor, rest)
	if err != nil {
		t.Fatalf("ListTodos() error = %v", err)
	}
	if len(exact) != rest {
		t.Errorf("rows = %d, want %d", len(exact), rest)
	}
	if next != nil {
		t.Errorf("next cursor = %d, want nil when exactly the limit remains", *next)
	}

	short, next, err := repository.ListTodos(ctx, tx, cursor, rest-1)
	if err != nil {
		t.Fatalf("ListTodos() error = %v", err)
	}
	if len(short) != rest-1 {
		t.Errorf("rows = %d, want %d", len(short), rest-1)
	}
	if next == nil || *next != short[len(short)-1].ID {
		t.Errorf("next cursor = %v, want the last returned id %d", next, short[len(short)-1].ID)
	}
}

func TestListTodosReturnsAnEmptyNonNilSliceBeforeTheFirstRow(t *testing.T) {
	tx := openTestTx(t, openTestDB(t))

	got, next, err := repository.ListTodos(t.Context(), tx, 1, 20)
	if err != nil {
		t.Fatalf("ListTodos() error = %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("todos = %#v, want an empty non-nil slice", got)
	}
	if next != nil {
		t.Errorf("next cursor = %d, want nil", *next)
	}
}
