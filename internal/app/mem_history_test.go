package app

import (
	"context"
	"testing"

	"trading-system/internal/hft/domain"
)

type stubSnap struct {
	klines []domain.Kline
}

func (s stubSnap) Depth(string) (domain.Depth, bool)         { return domain.Depth{}, false }
func (s stubSnap) Trades(string, int) []domain.Trade         { return nil }
func (s stubSnap) Klines(string, string, int) []domain.Kline { return s.klines }

func TestFilterKlines(t *testing.T) {
	rows := []domain.Kline{
		{OpenTime: 100},
		{OpenTime: 200},
		{OpenTime: 300},
	}

	cases := []struct {
		name       string
		from, to   int64
		limit      int
		wantStarts []int64
	}{
		{"no bounds", 0, 0, 0, []int64{100, 200, 300}},
		{"from bound", 150, 0, 0, []int64{200, 300}},
		{"to bound", 0, 200, 0, []int64{100, 200}},
		{"both bounds", 100, 200, 0, []int64{100, 200}},
		{"limit keeps newest", 0, 0, 2, []int64{200, 300}},
		{"empty window", 400, 0, 0, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := filterKlines(rows, tc.from, tc.to, tc.limit)
			if len(got) != len(tc.wantStarts) {
				t.Fatalf("got %d rows, want %d", len(got), len(tc.wantStarts))
			}
			for i, want := range tc.wantStarts {
				if got[i].OpenTime != want {
					t.Fatalf("row %d open_time = %d, want %d", i, got[i].OpenTime, want)
				}
			}
		})
	}
}

func TestMemKlineHistoryQueriesSnapshot(t *testing.T) {
	h := memKlineHistory{snap: stubSnap{klines: []domain.Kline{
		{OpenTime: 100, Close: 10},
		{OpenTime: 200, Close: 20},
	}}}

	got, err := h.QueryKlines(context.Background(), "BTCUSDT", 200, 0, 0)
	if err != nil {
		t.Fatalf("QueryKlines() error = %v", err)
	}
	if len(got) != 1 || got[0].Close != 20 {
		t.Fatalf("rows = %+v, want only the 200 candle", got)
	}

	got, err = h.QueryKlinesInterval(context.Background(), "BTCUSDT", "5m", 0, 0, 10)
	if err != nil {
		t.Fatalf("QueryKlinesInterval() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("rows = %d, want 2", len(got))
	}
}
