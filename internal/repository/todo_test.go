package repository_test

import (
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
