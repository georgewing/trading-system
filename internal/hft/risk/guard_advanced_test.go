package risk

import (
	"context"
	"testing"

	"trading-system/internal/hft/engine"
)

// baseRequest() from guard_test.go builds a limit buy of 10 @ 10000, so the
// notional after the order is 100000.

func TestGuardMaxLeverage(t *testing.T) {
	g := NewGuard(Config{MaxLeverageBps: 10_000}) // 1x

	cases := []struct {
		name     string
		position int64
		equity   int64
		wantOK   bool
	}{
		{"exactly at the limit", 0, 100_000, true},
		{"above the limit", 0, 50_000, false},
		{"existing position pushes over", 90, 100_000, false},
		{"negative equity is rejected", 0, -1, false},
		{"zero equity disables the check", 0, 0, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := baseRequest()
			req.CurrentPosition = tc.position
			req.Equity = tc.equity

			d := g.Check(context.Background(), req)
			if d.Approved != tc.wantOK {
				t.Fatalf("approved = %v (%s), want %v", d.Approved, d.Code, tc.wantOK)
			}
			if !tc.wantOK && d.Code != CodeMaxLeverage {
				t.Fatalf("code = %q, want %q", d.Code, CodeMaxLeverage)
			}
		})
	}
}

func TestGuardMarketImpact(t *testing.T) {
	g := NewGuard(Config{MaxImpactBps: 2_500}) // 25% of opposing depth

	cases := []struct {
		name   string
		depth  int64
		wantOK bool
	}{
		{"exactly at the limit", 40, true},
		{"above the limit", 20, false},
		{"unknown depth disables the check", 0, true},
		{"deep book allows the order", 400, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := baseRequest()
			req.OpposingDepth = tc.depth

			d := g.Check(context.Background(), req)
			if d.Approved != tc.wantOK {
				t.Fatalf("approved = %v (%s), want %v", d.Approved, d.Code, tc.wantOK)
			}
			if !tc.wantOK && d.Code != CodeMarketImpact {
				t.Fatalf("code = %q, want %q", d.Code, CodeMarketImpact)
			}
		})
	}
}

func TestGuardLeverageHandlesHugeExposure(t *testing.T) {
	g := NewGuard(Config{MaxLeverageBps: 100_000}) // 10x

	// exposure = 1e8 lots * 6.3e12 ticks ≈ 6.3e20, well beyond int64.
	req := baseRequest()
	req.Qty = 100_000_000
	req.Price = 6_297_548_000_000
	req.Equity = 9_000_000_000_000_000_000

	d := g.Check(context.Background(), req)
	if d.Approved || d.Code != CodeMaxLeverage {
		t.Fatalf("approved = %v (%s), want %s", d.Approved, d.Code, CodeMaxLeverage)
	}
}

func TestGuardLeverageUsesSellSidePosition(t *testing.T) {
	g := NewGuard(Config{MaxLeverageBps: 15_000}) // 1.5x

	req := baseRequest()
	req.Side = engine.SideSell
	req.CurrentPosition = 100 // after = 90 → exposure 900000 vs equity 1_000_000
	req.Equity = 1_000_000

	if d := g.Check(context.Background(), req); !d.Approved {
		t.Fatalf("sell reducing exposure rejected: %s", d.Code)
	}
}
