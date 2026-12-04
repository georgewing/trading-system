package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"
)

var _ DB = (*backtestDB)(nil)

// backtestDB serves the twelve-column backtest result set.
type backtestDB struct {
	*fakeDB
	rows [][]driver.Value
}

func newBacktestDB(rows [][]driver.Value) *backtestDB {
	return &backtestDB{fakeDB: &fakeDB{}, rows: rows}
}

func (f *backtestDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	f.mu.Lock()
	f.queryCalls = append(f.queryCalls, execCall{query: query, args: append([]any(nil), args...)})
	queryErr := f.queryErr
	if f.queryDB == nil {
		f.queryDB = sql.OpenDB(staticConnector{driver: &staticDriver{
			columns: backtestColumns,
			rows:    f.rows,
		}})
	}
	db := f.queryDB
	f.mu.Unlock()

	if queryErr != nil {
		return nil, queryErr
	}
	return db.QueryContext(ctx, query, args...)
}

var backtestColumns = []string{
	"id", "status", "strategy", "params", "data_path", "symbols", "events",
	"report", "error", "created_at", "started_at", "finished_at",
}

func TestCreateBacktestReturnsID(t *testing.T) {
	db := &fakeDB{rowColumns: []string{"id"}, rowValues: [][]driver.Value{{int64(42)}}}
	w := NewWriter(db)

	id, err := w.CreateBacktest(context.Background(), "market_maker", []byte(`{"k":"v"}`), "/data/x.jsonl")
	if err != nil {
		t.Fatalf("CreateBacktest() error = %v", err)
	}
	if id != 42 {
		t.Fatalf("id = %d, want 42", id)
	}

	queries := db.queries()
	if len(queries) != 1 {
		t.Fatalf("query calls = %d, want 1", len(queries))
	}
	requireContains(t, queries[0].query, "INSERT INTO backtests", "RETURNING id")
	assertArgs(t, queries[0].args, []any{"market_maker", []byte(`{"k":"v"}`), "/data/x.jsonl"})
}

func TestFinishBacktestMarksStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		errMsg string
		want   string
	}{
		{"success", "", BacktestDone},
		{"failure", "boom", BacktestFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &fakeDB{}
			w := NewWriter(db)

			err := w.FinishBacktest(context.Background(), 7, []byte(`{"events":3}`), []byte(`["BTCUSDT"]`), 3, tc.errMsg)
			if err != nil {
				t.Fatalf("FinishBacktest() error = %v", err)
			}

			call := singleCall(t, db)
			requireContains(t, call.query, "UPDATE backtests", "finished_at = NOW()")
			if got := call.args[1]; got != tc.want {
				t.Fatalf("status arg = %v, want %q", got, tc.want)
			}
		})
	}
}

func TestListBacktestsScans(t *testing.T) {
	created := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	db := newBacktestDB([][]driver.Value{{
		int64(9), BacktestDone, "market_maker", []byte(`{}`), "/data/x.jsonl",
		[]byte(`["BTCUSDT"]`), int64(5), nil, "",
		created, created, created,
	}})
	w := NewWriter(db)

	jobs, err := w.ListBacktests(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListBacktests() error = %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d, want 1", len(jobs))
	}

	job := jobs[0]
	if job.ID != 9 || job.Status != BacktestDone || job.Strategy != "market_maker" || job.Events != 5 {
		t.Fatalf("job = %+v", job)
	}
	if len(job.Report) != 0 {
		t.Fatalf("list should not return a report, got %q", job.Report)
	}

	queries := db.queries()
	requireContains(t, queries[0].query, "ORDER BY id DESC", "LIMIT $1")
	assertArgs(t, queries[0].args, []any{10})
}
