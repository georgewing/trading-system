package http

// Strategy monitor endpoint: per (account, strategy) PnL, drawdown, position,
// exposure and rate metrics for the terminal's strategy panel.
//
// Read-only. The risk engine owns the state; this endpoint only renders it.

import (
	"context"
	"net/http"
)

// StrategyMetric is the wire form of one strategy's monitor row. Decimal fields
// are strings in the instrument's units; rates are basis points.
type StrategyMetric struct {
	AccountID      uint64 `json:"account_id"`
	Strategy       string `json:"strategy"`
	State          string `json:"state"`
	Message        string `json:"message,omitempty"`
	Equity         string `json:"equity"`
	PeakEquity     string `json:"peak_equity"`
	DrawdownBps    int64  `json:"drawdown_bps"`
	Realized       string `json:"realized"`
	Unrealized     string `json:"unrealized"`
	Position       string `json:"position"`
	Exposure       string `json:"exposure"`
	Orders         int    `json:"orders"`
	Fills          int    `json:"fills"`
	Cancels        int    `json:"cancels"`
	OpenOrders     int    `json:"open_orders"`
	CancelRatioBps int64  `json:"cancel_ratio_bps"`
}

// StrategyMetricsReader returns the current monitor rows. A nil reader yields an
// empty list so the terminal degrades cleanly when risk is disabled.
type StrategyMetricsReader func(ctx context.Context) []StrategyMetric

// MakeStrategyMetricsEndpoint serves GET /api/v1/strategies.
func MakeStrategyMetricsEndpoint(read StrategyMetricsReader) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		rows := []StrategyMetric{}
		if read != nil {
			rows = append(rows, read(r.Context())...)
		}

		writeJSON(w, http.StatusOK, map[string]any{"strategies": rows})
	})
}
