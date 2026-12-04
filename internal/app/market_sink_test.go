package app

import (
	"testing"
	"time"

	"trading-system/internal/hft/domain"
)

func TestMarketTradeFromEvent(t *testing.T) {
	ev := domain.Event{
		Kind:   domain.KindTrade,
		Symbol: "BTCUSDT",
		Trade: &domain.Trade{
			ID: 7, Price: 6297548, Qty: 1000, BuyerIsMaker: true, TS: 1733300000000,
		},
	}

	rec, ok := marketTradeFromEvent(ev)
	if !ok {
		t.Fatal("marketTradeFromEvent() ok = false")
	}
	if rec.Symbol != "BTCUSDT" || rec.TradeID != 7 || !rec.BuyerIsMaker {
		t.Fatalf("record = %+v", rec)
	}
	if got := rec.TS.UnixMilli(); got != 1733300000000 {
		t.Fatalf("ts = %d, want 1733300000000", got)
	}
	if rec.TS.Location() != time.UTC {
		t.Fatalf("location = %v, want UTC", rec.TS.Location())
	}
}

func TestMarketTradeFromEventRejectsNonTrade(t *testing.T) {
	if _, ok := marketTradeFromEvent(domain.Event{Kind: domain.KindDepth}); ok {
		t.Fatal("expected false when Trade is nil")
	}
}

func TestDepthFromEvent(t *testing.T) {
	ev := domain.Event{
		Kind:   domain.KindDepth,
		Symbol: "BTCUSDT",
		TS:     1733300000000,
		Depth: &domain.Depth{
			UpdateID: 42,
			Bids:     []domain.Level{{Price: 100, Qty: 2}, {Price: 99, Qty: 3}},
			Asks:     []domain.Level{{Price: 101, Qty: 4}},
		},
	}

	rec, ok := depthFromEvent(ev)
	if !ok {
		t.Fatal("depthFromEvent() ok = false")
	}
	if rec.LastUpdateID != 42 || rec.Symbol != "BTCUSDT" {
		t.Fatalf("record = %+v", rec)
	}
	if len(rec.BidPrice) != 2 || rec.BidPrice[0] != 100 || rec.BidQty[1] != 3 {
		t.Fatalf("bids = %+v / %+v", rec.BidPrice, rec.BidQty)
	}
	if len(rec.AskPrice) != 1 || rec.AskPrice[0] != 101 {
		t.Fatalf("asks = %+v", rec.AskPrice)
	}
}

func TestEventMillisFallsBack(t *testing.T) {
	ev := domain.Event{TS: 0, RecvTS: 5}
	if got := eventMillis(ev, 0); got != 5 {
		t.Fatalf("eventMillis() = %d, want RecvTS 5", got)
	}
	if got := eventMillis(ev, 9); got != 9 {
		t.Fatalf("eventMillis() = %d, want preferred 9", got)
	}
}
