package app

// Strategy monitor adapter: merges position attribution (PnL, position,
// exposure) from the ledger with intraday breaker state and rate counters from
// the monitor, then renders decimal strings for the wire.

import (
	"context"
	"math"

	"trading-system/internal/hft/risk"
	tradinghttp "trading-system/internal/transport/http"
	"trading-system/internal/transport/wire"
)

type strategyRow struct {
	realized   int64
	unrealized int64
	position   int64
	exposure   int64
}

// strategyMetricsReader adapts the risk engine to the monitor endpoint. A nil
// engine yields a nil reader, which renders as an empty list.
func strategyMetricsReader(
	engine *risk.Engine,
	pricePrecision, qtyPrecision int,
) tradinghttp.StrategyMetricsReader {
	if engine == nil {
		return nil
	}
	notionalPrecision := pricePrecision + qtyPrecision

	return func(_ context.Context) []tradinghttp.StrategyMetric {
		rows := make(map[risk.StrategyKey]*strategyRow, 4)
		order := make([]risk.StrategyKey, 0, 4)

		for _, p := range engine.Positions().ListStrategies(0) {
			key := risk.StrategyKey{AccountID: p.AccountID, Strategy: p.Strategy}
			row := rows[key]
			if row == nil {
				row = &strategyRow{}
				rows[key] = row
				order = append(order, key)
			}
			row.realized = addSaturating(row.realized, p.Realized)
			row.unrealized = addSaturating(row.unrealized, p.Unrealized)
			row.position = addSaturating(row.position, p.Qty)
			row.exposure = addSaturating(row.exposure, mulSaturating(abs64(p.Qty), p.Mark))
		}

		snapshots := make(map[risk.StrategyKey]risk.StrategySnapshot, len(order))
		for _, snap := range engine.Monitor().Snapshots() {
			key := risk.StrategyKey{AccountID: snap.AccountID, Strategy: snap.Strategy}
			snapshots[key] = snap
			if _, ok := rows[key]; !ok {
				rows[key] = &strategyRow{}
				order = append(order, key)
			}
		}

		out := make([]tradinghttp.StrategyMetric, 0, len(order))
		for _, key := range order {
			row := rows[key]
			snap := snapshots[key]
			state := stateName(snap.Action)
			equity := addSaturating(row.realized, row.unrealized)
			out = append(out, tradinghttp.StrategyMetric{
				AccountID:      key.AccountID,
				Strategy:       key.Strategy,
				State:          state,
				Message:        snap.Message,
				Equity:         wire.Decimal(equity, notionalPrecision),
				PeakEquity:     wire.Decimal(snap.PeakEquity, notionalPrecision),
				DrawdownBps:    drawdownBps(snap.PeakEquity, equity),
				Realized:       wire.Decimal(row.realized, notionalPrecision),
				Unrealized:     wire.Decimal(row.unrealized, notionalPrecision),
				Position:       wire.Decimal(row.position, qtyPrecision),
				Exposure:       wire.Decimal(row.exposure, notionalPrecision),
				Orders:         snap.Orders,
				Fills:          snap.Fills,
				Cancels:        snap.Cancels,
				OpenOrders:     snap.OpenOrders,
				CancelRatioBps: snap.CancelRatioBps,
			})
		}
		return out
	}
}

// drawdownBps is how far equity sits below its peak, in basis points. It uses
// float64 because (peak-equity)*10000 can overflow int64; this is a display
// metric, not an accounting value.
func drawdownBps(peak, equity int64) int64 {
	if peak <= 0 || equity >= peak {
		return 0
	}
	return int64(float64(peak-equity) / float64(peak) * 10_000)
}

// stateName maps a breaker action to the same vocabulary the strategy.status
// WebSocket message uses, so the terminal renders one set of labels.
func stateName(action risk.Action) string {
	switch action {
	case risk.ActionPause:
		return "PAUSED"
	case risk.ActionHalt:
		return "HALTED"
	case risk.ActionCancelOnly:
		return "CANCEL_ONLY"
	default:
		return "RUNNING"
	}
}

func addSaturating(a, b int64) int64 {
	sum := a + b
	if b > 0 && sum < a {
		return math.MaxInt64
	}
	if b < 0 && sum > a {
		return math.MinInt64
	}
	return sum
}

func mulSaturating(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	product := a * b
	if product/b != a {
		if (a > 0) == (b > 0) {
			return math.MaxInt64
		}
		return math.MinInt64
	}
	return product
}

func abs64(v int64) int64 {
	if v == math.MinInt64 {
		return math.MaxInt64
	}
	if v < 0 {
		return -v
	}
	return v
}
