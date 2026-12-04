package orders

import (
	"testing"

	"trading-system/internal/hft/engine"
)

func TestBookAddAndApply(t *testing.T) {
	b := NewBook(10)
	b.AddOrder(engine.Order{
		ID: 1, ClientOrderID: "c1", Symbol: "BTCUSDT",
		Side: engine.SideBuy, Type: engine.OrderTypeLimit, TIF: engine.TimeInForceGTC,
		Price: 100, Quantity: "1",
	})

	b.Apply(engine.ExecReport{OrderID: 1, Status: engine.OrderStatusFilled, Filled: 1}, 200)

	rec, ok := b.Get(1)
	if !ok {
		t.Fatal("order missing")
	}
	if rec.Status != engine.OrderStatusFilled || rec.Filled != 1 {
		t.Fatalf("record = %+v, want filled", rec)
	}
	if rec.ClientOrderID != "c1" || rec.Price != 100 {
		t.Fatalf("submission fields lost: %+v", rec)
	}
}

func TestBookAppliesReportForUnknownOrder(t *testing.T) {
	b := NewBook(10)
	b.Apply(engine.ExecReport{OrderID: 7, Status: engine.OrderStatusRejected, Reason: "MAX_QTY"}, 100)

	rec, ok := b.Get(7)
	if !ok {
		t.Fatal("placeholder record missing")
	}
	if rec.Status != engine.OrderStatusRejected || rec.Reason != "MAX_QTY" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestBookIgnoresDuplicateAdd(t *testing.T) {
	b := NewBook(10)
	b.AddOrder(engine.Order{ID: 1, ClientOrderID: "first"})
	b.AddOrder(engine.Order{ID: 1, ClientOrderID: "second"})

	rec, _ := b.Get(1)
	if rec.ClientOrderID != "first" || b.Len() != 1 {
		t.Fatalf("duplicate add must be ignored, got %+v len=%d", rec, b.Len())
	}
}

func TestBookRecentIsNewestFirstAndBounded(t *testing.T) {
	b := NewBook(2)
	for i := uint64(1); i <= 3; i++ {
		b.AddOrder(engine.Order{ID: i})
	}

	got := b.Recent(10)
	if len(got) != 2 {
		t.Fatalf("records = %d, want capacity 2", len(got))
	}
	if got[0].OrderID != 3 {
		t.Fatalf("newest first expected, got %+v", got)
	}
}

func TestBookRecordsStrategy(t *testing.T) {
	b := NewBook(10)
	b.AddOrder(engine.Order{ID: 1, Strategy: "market_maker"})

	rec, ok := b.Get(1)
	if !ok {
		t.Fatal("order missing")
	}
	if rec.Strategy != "market_maker" {
		t.Fatalf("strategy = %q, want market_maker", rec.Strategy)
	}
}

func TestBookQueryFilters(t *testing.T) {
	b := NewBook(100)
	b.Add(engine.Order{
		ID: 1, AccountID: 1, Symbol: "BTCUSDT", Strategy: "manual",
		Side: engine.SideBuy,
	}, 1000)
	b.Add(engine.Order{
		ID: 2, AccountID: 9, Symbol: "BTCUSDT", Strategy: "market_maker",
		Side: engine.SideSell,
	}, 2000)
	b.Add(engine.Order{
		ID: 3, AccountID: 9, Symbol: "ETHUSDT", Strategy: "market_maker",
		Side: engine.SideBuy,
	}, 3000)
	b.Apply(engine.ExecReport{OrderID: 1, Status: engine.OrderStatusFilled, Filled: 1}, 4000)

	cases := []struct {
		name string
		f    Filter
		want []uint64
	}{
		{"no filter newest first", Filter{}, []uint64{3, 2, 1}},
		{"limit", Filter{Limit: 2}, []uint64{3, 2}},
		{"by account", Filter{AccountID: 9}, []uint64{3, 2}},
		{"by symbol", Filter{Symbol: "BTCUSDT"}, []uint64{2, 1}},
		{"by status", Filter{Status: "filled"}, []uint64{1}},
		{"by status none", Filter{Status: "REJECTED"}, nil},
		{"time lower bound", Filter{From: 2000}, []uint64{3, 2}},
		{"time upper bound", Filter{To: 2000}, []uint64{2, 1}},
		{"combined", Filter{AccountID: 9, Symbol: "ETHUSDT"}, []uint64{3}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := b.Query(tc.f)
			if len(got) != len(tc.want) {
				t.Fatalf("ids = %v, want %v", ids(got), tc.want)
			}
			for i, want := range tc.want {
				if got[i].OrderID != want {
					t.Fatalf("ids = %v, want %v", ids(got), tc.want)
				}
			}
		})
	}
}

func ids(records []Record) []uint64 {
	out := make([]uint64, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.OrderID)
	}
	return out
}

func TestStatusName(t *testing.T) {
	cases := map[engine.OrderStatus]string{
		engine.OrderStatusNew:             "NEW",
		engine.OrderStatusPartiallyFilled: "PARTIALLY_FILLED",
		engine.OrderStatusFilled:          "FILLED",
		engine.OrderStatusCanceled:        "CANCELED",
		engine.OrderStatusRejected:        "REJECTED",
		engine.OrderStatus(0):             "UNKNOWN",
	}
	for status, want := range cases {
		if got := StatusName(status); got != want {
			t.Errorf("StatusName(%d) = %q, want %q", status, got, want)
		}
	}
}
