package ws

import (
	"testing"

	"trading-system/internal/hft/domain"
	"trading-system/internal/hft/engine"
	"trading-system/internal/hft/risk"
)

func TestOrderStatusType(t *testing.T) {
	cases := []struct {
		status engine.OrderStatus
		want   string
	}{
		{engine.OrderStatusNew, TypeOrderAccepted},
		{engine.OrderStatusPartiallyFilled, TypeOrderAccepted},
		{engine.OrderStatusFilled, TypeOrderFilled},
		{engine.OrderStatusCanceled, TypeOrderCancelled},
		{engine.OrderStatusRejected, TypeOrderRejected},
		{engine.OrderStatus(0), ""},
	}
	for _, tc := range cases {
		if got := orderStatusType(tc.status); got != tc.want {
			t.Errorf("orderStatusType(%d) = %q, want %q", tc.status, got, tc.want)
		}
	}
}

func TestStrategyState(t *testing.T) {
	cases := []struct {
		name   string
		ev     risk.Event
		want   string
		wantOK bool
	}{
		{"pause", risk.Event{Action: risk.ActionPause}, statePaused, true},
		{"halt", risk.Event{Action: risk.ActionHalt}, stateHalted, true},
		{"cancel only", risk.Event{Action: risk.ActionCancelOnly}, stateCancelOnly, true},
		{"resumed", risk.Event{Action: risk.ActionAllow, Code: risk.CodeResumed}, stateRunning, true},
		{"plain reject is not a state change", risk.Event{Action: risk.ActionReject, Code: "PRICE_BAND"}, "", false},
		{"allow without resume", risk.Event{Action: risk.ActionAllow, Code: "OK"}, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := strategyState(tc.ev)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("strategyState() = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestLatestStrategyStatuses(t *testing.T) {
	// Oldest first, matching RiskFeed.Recent.
	events := []risk.Event{
		{TS: 1, AccountID: 9, Strategy: "market_maker", Action: risk.ActionPause, Code: "MAX_OPEN_ORDERS"},
		{TS: 2, AccountID: 1, Strategy: "", Action: risk.ActionReject, Code: "PRICE_BAND"}, // ignored
		{TS: 3, AccountID: 9, Strategy: "market_maker", Action: risk.ActionHalt, Code: "DAILY_LOSS"},
		{TS: 4, AccountID: 1, Strategy: "manual", Action: risk.ActionCancelOnly},
	}

	got := latestStrategyStatuses(events)
	if len(got) != 2 {
		t.Fatalf("statuses = %d, want 2", len(got))
	}

	byStrategy := map[string]strategyStatusDTO{}
	for _, status := range got {
		byStrategy[status.Strategy] = status
	}

	mm, ok := byStrategy["market_maker"]
	if !ok {
		t.Fatalf("missing market_maker: %+v", got)
	}
	if mm.State != stateHalted || mm.Ts != 3 {
		t.Fatalf("market_maker = %+v, want latest HALTED at ts 3", mm)
	}

	manual, ok := byStrategy["manual"]
	if !ok {
		t.Fatalf("missing manual: %+v", got)
	}
	if manual.State != stateCancelOnly {
		t.Fatalf("manual = %+v, want CANCEL_ONLY", manual)
	}
}

func TestLatestStrategyStatusesEmptyNameDefaults(t *testing.T) {
	got := latestStrategyStatuses([]risk.Event{
		{TS: 1, AccountID: 2, Strategy: "  ", Action: risk.ActionPause},
	})
	if len(got) != 1 || got[0].Strategy != "default" {
		t.Fatalf("statuses = %+v, want a single default strategy", got)
	}
}

func TestTickDTOFromDepth(t *testing.T) {
	c := &client{cfg: ServerConfig{PricePrecision: 2, QuantityPrecision: 3}}
	d := domain.Depth{
		UpdateID: 42,
		Bids:     []domain.Level{{Price: 6297548, Qty: 1000}},
		Asks:     []domain.Level{{Price: 6297600, Qty: 2500}},
	}

	dto := c.tickDTOFromDepth(d, "BTCUSDT")

	if dto.Symbol != "BTCUSDT" || dto.UpdateID != 42 {
		t.Fatalf("dto = %+v", dto)
	}
	if dto.Bid != "62975.48" || dto.BidQty != "1.000" {
		t.Fatalf("bid = %q/%q, want 62975.48/1.000", dto.Bid, dto.BidQty)
	}
	if dto.Ask != "62976.00" || dto.AskQty != "2.500" {
		t.Fatalf("ask = %q/%q, want 62976.00/2.500", dto.Ask, dto.AskQty)
	}
}

func TestTickDTOFromEmptyDepth(t *testing.T) {
	c := &client{cfg: ServerConfig{PricePrecision: 2, QuantityPrecision: 3}}

	dto := c.tickDTOFromDepth(domain.Depth{UpdateID: 7}, "BTCUSDT")

	if dto.Bid != "" || dto.Ask != "" {
		t.Fatalf("dto = %+v, want empty bid/ask", dto)
	}
}
