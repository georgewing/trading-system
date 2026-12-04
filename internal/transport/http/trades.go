package http

// Execution trade endpoint: exposes the persisted fills produced by the
// matching pipeline, newest first.
//
// This is server-side execution history, not the public market tape served by
// GET /api/v1/market/trades. It is only populated when Postgres persistence is
// enabled; a nil lister returns an empty page so the terminal degrades cleanly.

import (
	"context"
	"net/http"
	"strings"
)

const (
	defaultTradeListLimit = 100
	maxTradeListLimit     = 500
)

// TradeRecord is the wire form of one execution trade. IDs are strings because
// 64-bit snowflake ids do not survive a round-trip through a JS number. Price and
// quantity are decimal strings in the instrument's units.
type TradeRecord struct {
	ID           string `json:"id"`
	Symbol       string `json:"symbol"`
	Price        string `json:"price"`
	Quantity     string `json:"quantity"`
	BuyOrderID   string `json:"buy_order_id"`
	SellOrderID  string `json:"sell_order_id"`
	MakerOrderID string `json:"maker_order_id,omitempty"`
	Ts           int64  `json:"ts"`
}

// TradeListQuery is the parsed query. Zero values mean "no filter": an empty
// Symbol matches every row.
type TradeListQuery struct {
	Limit  int
	Symbol string
}

// TradeLister reads one page of execution trades, newest first. A nil lister
// returns an empty page instead of an error.
type TradeLister func(ctx context.Context, q TradeListQuery) ([]TradeRecord, error)

// MakeTradeListEndpoint serves GET /api/v1/trades.
//
// Query parameters: limit (default 100, max 500) and symbol.
func MakeTradeListEndpoint(list TradeLister) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		query := TradeListQuery{
			Limit:  queryLimit(r, defaultTradeListLimit, maxTradeListLimit),
			Symbol: strings.TrimSpace(r.URL.Query().Get("symbol")),
		}

		trades := []TradeRecord{}
		if list != nil {
			page, err := list(r.Context(), query)
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, "trades query failed: "+err.Error())
				return
			}
			trades = append(trades, page...)
		}

		writeJSON(w, http.StatusOK, map[string]any{"trades": trades})
	})
}
