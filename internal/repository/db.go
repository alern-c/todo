package repository

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"
)

const statementTimeout = 5 * time.Second

func Open(ctx context.Context, dsn string) (*bun.DB, error) {
	db := bun.NewDB(sql.OpenDB(newConnector(dsn)), pgdialect.New())
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func newConnector(dsn string) *pgdriver.Connector {
	conf := pgdriver.NewConnector(pgdriver.WithDSN(dsn)).Config()
	if conf.ConnParams == nil {
		conf.ConnParams = make(map[string]any, 1)
	}
	conf.ConnParams["statement_timeout"] = strconv.FormatInt(statementTimeout.Milliseconds(), 10)

	return pgdriver.NewConnector(pgdriver.WithConfig(conf))
}
