package clickhouse

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func okServer(t *testing.T) (*requestLog, *httptest.Server) {
	t.Helper()
	log := newRequestLog()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !log.handle(rw, r) {
			return
		}
		_, _ = io.WriteString(rw, "Ok.\n")
	}))
	return log, srv
}

func TestInsertMarketTradesTargetsMarketTable(t *testing.T) {
	log, srv := okServer(t)
	defer srv.Close()

	w, err := NewWriter(Config{URL: srv.URL})
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}

	ts := time.Date(2026, 12, 4, 9, 20, 24, 0, time.UTC)
	err = w.InsertMarketTrades(context.Background(), []MarketTrade{{
		TS: ts, Symbol: "BTCUSDT", TradeID: 7,
		Price: 6297548, Quantity: 1000, BuyerIsMaker: true,
	}})
	if err != nil {
		t.Fatalf("InsertMarketTrades() error = %v", err)
	}

	got := log.wait(t, 1)[0]
	if want := "INSERT INTO market.market_trades FORMAT JSONEachRow"; got.query != want {
		t.Fatalf("query = %q, want %q", got.query, want)
	}

	var row struct {
		TS           string `json:"ts"`
		Symbol       string `json:"symbol"`
		TradeID      uint64 `json:"trade_id"`
		BuyerIsMaker uint8  `json:"buyer_is_maker"`
	}
	if err := json.Unmarshal(got.body, &row); err != nil {
		t.Fatalf("decode body %q: %v", got.body, err)
	}
	if row.Symbol != "BTCUSDT" || row.TradeID != 7 || row.BuyerIsMaker != 1 {
		t.Fatalf("row = %+v", row)
	}
}

func TestInsertDepthsTargetsTableAndNormalizesNil(t *testing.T) {
	log, srv := okServer(t)
	defer srv.Close()

	w, err := NewWriter(Config{URL: srv.URL})
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}

	err = w.InsertDepths(context.Background(), []DepthSnapshot{{
		TS:           time.UnixMilli(1733300000000).UTC(),
		Symbol:       "BTCUSDT",
		LastUpdateID: 11,
	}})
	if err != nil {
		t.Fatalf("InsertDepths() error = %v", err)
	}

	got := log.wait(t, 1)[0]
	if want := "INSERT INTO market.depth_snapshots FORMAT JSONEachRow"; got.query != want {
		t.Fatalf("query = %q, want %q", got.query, want)
	}

	// nil level slices must serialize as [] rather than null.
	if strings.Contains(string(got.body), "null") {
		t.Fatalf("body = %s, want empty arrays not null", got.body)
	}
	var row struct {
		BidPrice []int64 `json:"bid_price"`
		AskQty   []int64 `json:"ask_qty"`
	}
	if err := json.Unmarshal(got.body, &row); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if row.BidPrice == nil || row.AskQty == nil {
		t.Fatalf("row = %+v, want non-nil arrays", row)
	}
}

func TestInsertEmptyBatchesAreNoOps(t *testing.T) {
	w, err := NewWriter(Config{URL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("NewWriter() error = %v", err)
	}

	if err := w.InsertMarketTrades(context.Background(), nil); err != nil {
		t.Fatalf("InsertMarketTrades(nil) error = %v", err)
	}
	if err := w.InsertDepths(context.Background(), nil); err != nil {
		t.Fatalf("InsertDepths(nil) error = %v", err)
	}
}
