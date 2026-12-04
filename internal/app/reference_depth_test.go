package app

import (
	"testing"

	"trading-system/internal/hft/domain"
)

type depthSnap struct {
	depth domain.Depth
	ok    bool
}

func (s depthSnap) Depth(string) (domain.Depth, bool)         { return s.depth, s.ok }
func (s depthSnap) Trades(string, int) []domain.Trade         { return nil }
func (s depthSnap) Klines(string, string, int) []domain.Kline { return nil }

func TestSumLevels(t *testing.T) {
	levels := []domain.Level{{Qty: 5}, {Qty: 7}, {Qty: 9}}

	if got := sumLevels(levels, 2); got != 12 {
		t.Fatalf("sumLevels(levels, 2) = %d, want 12", got)
	}
	if got := sumLevels(levels, 10); got != 21 {
		t.Fatalf("sumLevels(levels, 10) = %d, want 21", got)
	}
	if got := sumLevels(nil, 3); got != 0 {
		t.Fatalf("sumLevels(nil, 3) = %d, want 0", got)
	}
}

func TestReferenceDepth(t *testing.T) {
	snap := depthSnap{
		ok: true,
		depth: domain.Depth{
			Bids: []domain.Level{{Price: 99, Qty: 5}, {Price: 98, Qty: 6}},
			Asks: []domain.Level{{Price: 101, Qty: 7}, {Price: 102, Qty: 8}},
		},
	}

	bid, ask, ok := referenceDepth(snap, 1)("BTCUSDT")
	if !ok || bid != 5 || ask != 7 {
		t.Fatalf("top level = (%d, %d, %v), want (5, 7, true)", bid, ask, ok)
	}

	bid, ask, ok = referenceDepth(snap, 2)("BTCUSDT")
	if !ok || bid != 11 || ask != 15 {
		t.Fatalf("two levels = (%d, %d, %v), want (11, 15, true)", bid, ask, ok)
	}

	if _, _, ok := referenceDepth(depthSnap{}, 1)("BTCUSDT"); ok {
		t.Fatal("missing depth reported ok = true")
	}
	if referenceDepth(nil, 5) != nil {
		t.Fatal("nil snapshotter should yield a nil provider")
	}
}
