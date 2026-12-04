package postgres

// Trade persistence reads: the execution trades written by the outbound
// pipeline. Rows are paged newest first so the terminal can show recent fills
// without scanning the whole table.

import (
	"context"
	"fmt"
)

const (
	defaultTradeLimit = 100
	maxTradeLimit     = 500
)

// TradeQuery selects a page of trades. Zero values mean "no filter": an empty
// Symbol matches every row. Limit is clamped to [1, maxTradeLimit] with 0
// falling back to defaultTradeLimit.
type TradeQuery struct {
	Limit  int
	Symbol string
}

// ListTrades reads one page of trades ordered by descending trade time, then
// descending id to break ties. It returns a nil slice when no row matches.
func (w *Writer) ListTrades(ctx context.Context, q TradeQuery) ([]Trade, error) {
	if err := w.ready(); err != nil {
		return nil, err
	}

	rows, err := w.db.QueryContext(ctx, listTradesSQL, q.Symbol, clampTradeLimit(q.Limit))
	if err != nil {
		return nil, fmt.Errorf("postgres: list trades: %w", err)
	}
	defer func() { _ = rows.Close() }()

	return scanTrades(rows)
}

// clampTradeLimit keeps the page size within the supported range.
func clampTradeLimit(limit int) int {
	if limit <= 0 {
		return defaultTradeLimit
	}
	if limit > maxTradeLimit {
		return maxTradeLimit
	}
	return limit
}

// scanTrades drains rows using the column order of listTradesSQL. maker_order_id
// is nullable in storage, so the query coalesces it to 0.
func scanTrades(rows Rows) ([]Trade, error) {
	var out []Trade
	for rows.Next() {
		var t Trade
		if err := rows.Scan(
			&t.ID,
			&t.Symbol,
			&t.Price,
			&t.Quantity,
			&t.BuyOrderID,
			&t.SellOrderID,
			&t.MakerOrderID,
			&t.TradedAt,
		); err != nil {
			return nil, fmt.Errorf("postgres: list trades: scan: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list trades: %w", err)
	}
	return out, nil
}

const listTradesSQL = `SELECT
	id,
	symbol,
	price,
	quantity,
	buy_order_id,
	sell_order_id,
	COALESCE(maker_order_id, 0),
	traded_at
FROM trades
WHERE ($1 = '' OR symbol = $1)
ORDER BY traded_at DESC, id DESC
LIMIT $2`
