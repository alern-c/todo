package repository_test

import (
	"cmp"
	"context"
	"net"
	"os"
	"testing"
	"time"

	"todo/internal/repository"
)

func testDSN() string {
	return cmp.Or(os.Getenv("DATABASE_URL"), "postgres://todo:todo@localhost:55432/todo?sslmode=disable")
}

func TestOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	db, err := repository.Open(ctx, testDSN())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("PingContext() error = %v", err)
	}

	var got int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&got); err != nil {
		t.Fatalf("SELECT 1 error = %v", err)
	}
	if got != 1 {
		t.Fatalf("SELECT 1 = %d, want 1", got)
	}
}

func TestOpenStopsWhenServerNeverReplies(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer ln.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	db, err := repository.Open(ctx, "postgres://todo:todo@"+ln.Addr().String()+"/todo?sslmode=disable")
	elapsed := time.Since(start)

	if db != nil {
		db.Close()
		t.Fatal("Open() returned a db on error")
	}
	if err == nil {
		t.Fatal("Open() error = nil, want error")
	}
	t.Logf("elapsed=%s error=%v", elapsed, err)

	if elapsed > 5*time.Second {
		t.Fatalf("Open() took %s, want bounded by the 300ms context", elapsed)
	}
}

func TestOpenBoundsStatementDuration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	db, err := repository.Open(ctx, testDSN())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	var got string
	if err := db.QueryRowContext(ctx, "SHOW statement_timeout").Scan(&got); err != nil {
		t.Fatalf("SHOW statement_timeout error = %v", err)
	}

	if got != "5s" {
		t.Errorf("statement_timeout = %q, want %q", got, "5s")
	}
}

func TestOpenFailsWhenServerIsUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	db, err := repository.Open(ctx, "postgres://todo:todo@127.0.0.1:1/todo?sslmode=disable")
	if db != nil {
		db.Close()
		t.Fatal("Open() returned a db on error")
	}
	if err == nil {
		t.Fatal("Open() error = nil, want error")
	}
	t.Logf("error=%v", err)
}
