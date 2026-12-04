package clickhouse

// Market-data inserts: exchange trades and depth snapshots. These rows are
// distinct from trade_ticks, which records the matching engine's own fills.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	marketTradesTable   = "market_trades"
	depthSnapshotsTable = "depth_snapshots"
)

// MarketTrade is one exchange print to persist.
type MarketTrade struct {
	TS           time.Time
	Symbol       string
	TradeID      uint64
	Price        int64
	Quantity     int64
	BuyerIsMaker bool
}

// DepthSnapshot is one top-N book snapshot to persist. Levels are ordered
// best-first, matching the gateway's depth payload.
type DepthSnapshot struct {
	TS           time.Time
	Symbol       string
	LastUpdateID uint64
	BidPrice     []int64
	BidQty       []int64
	AskPrice     []int64
	AskQty       []int64
}

// InsertMarketTrades posts exchange trades as newline-delimited JSON. An empty
// slice is a no-op. It never retries; the caller owns batching and retry.
func (w *Writer) InsertMarketTrades(ctx context.Context, trades []MarketTrade) error {
	if len(trades) == 0 {
		return nil
	}

	body, err := encodeRows(trades, func(enc *json.Encoder, t MarketTrade) error {
		return enc.Encode(marketTradeJSON{
			TS:           formatTimestamp(t.TS),
			Symbol:       t.Symbol,
			TradeID:      t.TradeID,
			Price:        t.Price,
			Quantity:     t.Quantity,
			BuyerIsMaker: boolUint8(t.BuyerIsMaker),
		})
	})
	if err != nil {
		return err
	}
	return w.postInsert(ctx, marketTradesTable, len(trades), body)
}

// InsertDepths posts depth snapshots as newline-delimited JSON.
func (w *Writer) InsertDepths(ctx context.Context, snaps []DepthSnapshot) error {
	if len(snaps) == 0 {
		return nil
	}

	body, err := encodeRows(snaps, func(enc *json.Encoder, s DepthSnapshot) error {
		return enc.Encode(depthJSON{
			TS:           formatTimestamp(s.TS),
			Symbol:       s.Symbol,
			LastUpdateID: s.LastUpdateID,
			BidPrice:     int64Slice(s.BidPrice),
			BidQty:       int64Slice(s.BidQty),
			AskPrice:     int64Slice(s.AskPrice),
			AskQty:       int64Slice(s.AskQty),
		})
	})
	if err != nil {
		return err
	}
	return w.postInsert(ctx, depthSnapshotsTable, len(snaps), body)
}

type marketTradeJSON struct {
	TS           string `json:"ts"`
	Symbol       string `json:"symbol"`
	TradeID      uint64 `json:"trade_id"`
	Price        int64  `json:"price"`
	Quantity     int64  `json:"quantity"`
	BuyerIsMaker uint8  `json:"buyer_is_maker"`
}

type depthJSON struct {
	TS           string  `json:"ts"`
	Symbol       string  `json:"symbol"`
	LastUpdateID uint64  `json:"last_update_id"`
	BidPrice     []int64 `json:"bid_price"`
	BidQty       []int64 `json:"bid_qty"`
	AskPrice     []int64 `json:"ask_price"`
	AskQty       []int64 `json:"ask_qty"`
}

// int64Slice normalizes nil to an empty array so ClickHouse receives [] rather
// than JSON null.
func int64Slice(in []int64) []int64 {
	if in == nil {
		return []int64{}
	}
	return in
}

// boolUint8 renders a boolean as the UInt8 ClickHouse expects.
func boolUint8(v bool) uint8 {
	if v {
		return 1
	}
	return 0
}

// encodeRows renders one JSON object per line using encode.
func encodeRows[T any](rows []T, encode func(*json.Encoder, T) error) ([]byte, error) {
	buf := bytes.NewBuffer(make([]byte, 0, len(rows)*160))
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)

	for i := range rows {
		if err := encode(enc, rows[i]); err != nil {
			return nil, fmt.Errorf("clickhouse: encode row %d: %w", i, err)
		}
	}
	return buf.Bytes(), nil
}

// postInsert sends one JSONEachRow batch to the named table.
func (w *Writer) postInsert(ctx context.Context, table string, n int, body []byte) error {
	req, cancel, err := w.newRequest(ctx, http.MethodPost, w.insertURLFor(table), bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer cancel()
	req.Header.Set("Content-Type", "application/x-ndjson")

	resp, err := w.client.Do(req)
	if err != nil {
		return fmt.Errorf("clickhouse: insert %d rows into %s: %w", n, table, err)
	}
	defer closeBody(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("clickhouse: insert %d rows into %s failed: %w", n, table, statusError(resp))
	}
	return nil
}
