package ws

import (
	"testing"

	"trading-system/internal/hft/domain"
)

func TestDiffSide(t *testing.T) {
	prev := []domain.Level{
		{Price: 100, Qty: 1},
		{Price: 99, Qty: 2},
	}
	next := []domain.Level{
		{Price: 100, Qty: 1}, // unchanged
		{Price: 98, Qty: 3},  // added
	}

	got := diffSide(prev, next)

	byPrice := map[int64]int64{}
	for _, lv := range got {
		byPrice[lv.Price] = lv.Qty
	}

	if _, ok := byPrice[100]; ok {
		t.Fatalf("unchanged level leaked into the delta: %+v", got)
	}
	if q, ok := byPrice[98]; !ok || q != 3 {
		t.Fatalf("added level missing: %+v", got)
	}
	if q, ok := byPrice[99]; !ok || q != 0 {
		t.Fatalf("removed level should appear with qty 0: %+v", got)
	}
}

func TestDiffSideResize(t *testing.T) {
	prev := []domain.Level{{Price: 100, Qty: 1}}
	next := []domain.Level{{Price: 100, Qty: 5}}

	got := diffSide(prev, next)
	if len(got) != 1 || got[0].Price != 100 || got[0].Qty != 5 {
		t.Fatalf("resize delta = %+v, want [{100 5}]", got)
	}
}

func TestDepthDeltaKeepsSidesSeparate(t *testing.T) {
	prev := domain.Depth{
		Bids: []domain.Level{{Price: 99, Qty: 1}},
		Asks: []domain.Level{{Price: 101, Qty: 1}},
	}
	next := domain.Depth{
		Bids: []domain.Level{{Price: 99, Qty: 1}},
		Asks: []domain.Level{{Price: 101, Qty: 9}},
	}

	bids, asks := depthDelta(prev, next)
	if len(bids) != 0 {
		t.Fatalf("bids delta = %+v, want empty", bids)
	}
	if len(asks) != 1 || asks[0].Qty != 9 {
		t.Fatalf("asks delta = %+v, want one resize", asks)
	}
}
