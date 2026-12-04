package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var _ DB = (*tradeDB)(nil)

// tradeDB reuses fakeDB's exec recording and static result-set driver, but
// serves the eight-column trade result set instead of the position columns.
type tradeDB struct {
	*fakeDB
	rows [][]driver.Value
}

func newTradeDB(rows [][]driver.Value) *tradeDB {
	return &tradeDB{fakeDB: &fakeDB{}, rows: rows}
}

func (f *tradeDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	f.queryCalls = append(f.queryCalls, execCall{
		query: query,
		args:  append([]any(nil), args...),
	})
	queryErr := f.queryErr
	if f.queryDB == nil {
		f.queryDB = sql.OpenDB(staticConnector{driver: &staticDriver{
			columns: tradeColumns,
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

var tradeColumns = []string{
	"id", "symbol", "price", "quantity", "buy_order_id", "sell_order_id", "maker_order_id", "traded_at",
}

func tradeFixture() (Trade, Trade) {
	first := Trade{
		ID:           10,
		Symbol:       "BTCUSDT",
		Price:        6297548,
		Quantity:     1000,
		BuyOrderID:   9001,
		SellOrderID:  9002,
		MakerOrderID: 9001,
		TradedAt:     time.Date(2026, 12, 4, 9, 20, 24, 0, time.UTC),
	}
	second := Trade{
		ID:          11,
		Symbol:      "BTCUSDT",
		Price:       6297490,
		Quantity:    4200,
		BuyOrderID:  9003,
		SellOrderID: 9004,
		TradedAt:    time.Date(2026, 12, 4, 9, 20, 23, 0, time.UTC),
	}
	return first, second
}

func TestListTrades(t *testing.T) {
	first, second := tradeFixture()
	db := newTradeDB([][]driver.Value{
		{int64(first.ID), first.Symbol, first.Price, first.Quantity, int64(first.BuyOrderID), int64(first.SellOrderID), int64(first.MakerOrderID), first.TradedAt},
		{int64(second.ID), second.Symbol, second.Price, second.Quantity, int64(second.BuyOrderID), int64(second.SellOrderID), int64(0), second.TradedAt},
	})
	w := NewWriter(db)

	got, err := w.ListTrades(context.Background(), TradeQuery{})
	if err != nil {
		t.Fatalf("ListTrades() error = %v", err)
	}

	// The query coalesces a NULL maker id to 0, so the scan expects a number
	// rather than NULL. The second fixture has no maker, matching that row.
	want := []Trade{first, second}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListTrades() = %+v, want %+v", got, want)
	}

	queries := db.queries()
	if len(queries) != 1 {
		t.Fatalf("query calls = %d, want 1", len(queries))
	}
	requireContains(t, queries[0].query,
		"FROM trades",
		"($1 = '' OR symbol = $1)",
		"ORDER BY traded_at DESC, id DESC",
		"LIMIT $2",
	)
	assertArgs(t, queries[0].args, []any{"", defaultTradeLimit})
}

func TestListTradesFilters(t *testing.T) {
	db := newTradeDB(nil)
	w := NewWriter(db)

	if _, err := w.ListTrades(context.Background(), TradeQuery{Limit: 7, Symbol: "BTCUSDT"}); err != nil {
		t.Fatalf("ListTrades() error = %v", err)
	}

	queries := db.queries()
	if len(queries) != 1 {
		t.Fatalf("query calls = %d, want 1", len(queries))
	}
	assertArgs(t, queries[0].args, []any{"BTCUSDT", 7})
}

func TestListTradesClampsLimit(t *testing.T) {
	cases := []struct {
		name  string
		limit int
		want  int
	}{
		{"zero falls back to default", 0, defaultTradeLimit},
		{"negative falls back to default", -3, defaultTradeLimit},
		{"in range is preserved", 25, 25},
		{"at maximum is preserved", maxTradeLimit, maxTradeLimit},
		{"above maximum is clamped", maxTradeLimit + 1, maxTradeLimit},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTradeDB(nil)
			w := NewWriter(db)

			if _, err := w.ListTrades(context.Background(), TradeQuery{Limit: tc.limit}); err != nil {
				t.Fatalf("ListTrades() error = %v", err)
			}

			queries := db.queries()
			if got, ok := queries[0].args[1].(int); !ok || got != tc.want {
				t.Fatalf("limit arg = %#v, want %d", queries[0].args[1], tc.want)
			}
		})
	}
}

func TestListTradesEmpty(t *testing.T) {
	w := NewWriter(newTradeDB(nil))

	got, err := w.ListTrades(context.Background(), TradeQuery{})
	if err != nil {
		t.Fatalf("ListTrades() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ListTrades() = %+v, want empty", got)
	}
}

func TestListTradesQueryError(t *testing.T) {
	sentinel := errors.New("query failed")
	db := newTradeDB(nil)
	db.queryErr = sentinel
	w := NewWriter(db)

	_, err := w.ListTrades(context.Background(), TradeQuery{})
	if !errors.Is(err, sentinel) {
		t.Fatalf("ListTrades() error = %v, want wrapped %v", err, sentinel)
	}
	if !strings.Contains(err.Error(), "list trades") {
		t.Fatalf("ListTrades() error = %q, want list context", err)
	}
}

func TestListTradesNilWriter(t *testing.T) {
	var w *Writer

	if _, err := w.ListTrades(context.Background(), TradeQuery{}); !errors.Is(err, ErrNilWriter) {
		t.Fatalf("ListTrades() error = %v, want ErrNilWriter", err)
	}
}

func TestListTradesClosedWriter(t *testing.T) {
	w := NewWriter(&fakeDB{})
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if _, err := w.ListTrades(context.Background(), TradeQuery{}); !errors.Is(err, ErrWriterClosed) {
		t.Fatalf("ListTrades() error = %v, want ErrWriterClosed", err)
	}
}

func TestScanTradesErrors(t *testing.T) {
	scanErr := errors.New("scan failed")
	if _, err := scanTrades(&fakeRows{remaining: 1, scanErr: scanErr}); !errors.Is(err, scanErr) {
		t.Fatalf("scanTrades() scan error = %v, want wrapped %v", err, scanErr)
	}

	iterErr := errors.New("iteration failed")
	if _, err := scanTrades(&fakeRows{remaining: 1, iterErr: iterErr}); !errors.Is(err, iterErr) {
		t.Fatalf("scanTrades() iteration error = %v, want wrapped %v", err, iterErr)
	}
}
