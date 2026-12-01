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
