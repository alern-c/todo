package repository

import (
	"context"

	"github.com/uptrace/bun"

	"todo/internal/model"
)

func CreateTodo(ctx context.Context, db bun.IDB, todo *model.Todo) error {
	_, err := db.NewInsert().Model(todo).Returning("*").Exec(ctx)
	return err
}

func ListTodos(ctx context.Context, db bun.IDB, cursor int64, limit int) ([]model.Todo, *int64, error) {
	todos := make([]model.Todo, 0, limit+1)
	q := db.NewSelect().Model(&todos).OrderExpr("id DESC").Limit(int64(limit) + 1)
	if cursor > 0 {
		q = q.Where("id < ?", cursor)
	}
	if err := q.Scan(ctx); err != nil {
		return nil, nil, err
	}

	if len(todos) <= limit {
		return todos, nil, nil
	}

	todos = todos[:limit]
	next := todos[limit-1].ID
	return todos, &next, nil
}
