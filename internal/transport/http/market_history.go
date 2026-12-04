package http

// Historical candle endpoint. Candles come from durable storage (ClickHouse) by
// default; an explicit opt-in (market.allow_memory_history) swaps in the bounded
// in-memory snapshot for local demos, and /api/v1/meta reports which source is
// active so the UI can label it. Without either, the endpoint answers 503 so a
// short live buffer is never mistaken for complete history.

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"trading-system/internal/hft/domain"
)

// historyKlineInterval is the default interval.
const historyKlineInterval = "1m"

// supportedHistoryIntervals lists the intervals the durable views can answer.
var supportedHistoryIntervals = map[string]bool{
	"1s": true, "1m": true, "5m": true, "1h": true,
}

// KlineHistoryReader is the read port for stored candles. Times are unix
// milliseconds and a non-positive bound means "unbounded".
type KlineHistoryReader interface {
	QueryKlines(ctx context.Context, symbol string, fromMillis, toMillis int64, limit int) ([]domain.Kline, error)
}

// KlineHistoryIntervalReader is the optional extension that answers non-default
// intervals. Readers that do not implement it can only serve 1m.
type KlineHistoryIntervalReader interface {
	QueryKlinesInterval(ctx context.Context, symbol, interval string, fromMillis, toMillis int64, limit int) ([]domain.Kline, error)
}

// MakeKlineHistoryEndpoint serves
// GET /api/v1/market/kline/history?symbol=&from=&to=&limit=.
//
// from/to are inclusive unix milliseconds; omitting either leaves that side of
// the range open. The response has the same shape as /api/v1/market/kline.
// A nil reader (ClickHouse disabled) or a failing query returns 503 so the
// caller cannot mistake a short in-memory buffer for history.
func MakeKlineHistoryEndpoint(reader KlineHistoryReader, defaultSymbol string, pricePrecision, qtyPrecision int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if reader == nil {
			writeError(w, http.StatusServiceUnavailable, "kline history unavailable: clickhouse is not enabled")
			return
		}

		interval := strings.TrimSpace(r.URL.Query().Get("interval"))
		if interval == "" {
			interval = historyKlineInterval
		}
		if !supportedHistoryIntervals[interval] {
			writeError(w, http.StatusBadRequest, "kline history supports interval=1s|1m|5m|1h")
			return
		}

		symbol := querySymbol(r, defaultSymbol)

		from, err := queryMillis(r, "from")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		to, err := queryMillis(r, "to")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if from > 0 && to > 0 && from > to {
			writeError(w, http.StatusBadRequest, "invalid time range: from is after to")
			return
		}

		limit := queryLimit(r, defaultKlineLimit, maxKlineLimit)

		klines, err := queryHistoryKlines(r.Context(), reader, symbol, interval, from, to, limit)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "kline history query failed: "+err.Error())
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"symbol":   symbol,
			"interval": interval,
			"klines":   klineResponses(klines, symbol, pricePrecision, qtyPrecision),
		})
	})
}

// queryHistoryKlines dispatches to the interval-aware reader when the caller
// asked for a non-default interval.
func queryHistoryKlines(ctx context.Context, reader KlineHistoryReader, symbol, interval string, from, to int64, limit int) ([]domain.Kline, error) {
	if interval == historyKlineInterval {
		return reader.QueryKlines(ctx, symbol, from, to, limit)
	}
	ext, ok := reader.(KlineHistoryIntervalReader)
	if !ok {
		return nil, fmt.Errorf("interval %s is not supported by this reader", interval)
	}
	return ext.QueryKlinesInterval(ctx, symbol, interval, from, to, limit)
}

// queryMillis parses an optional unix-millisecond query parameter. An empty
// value means the bound is open and returns zero.
func queryMillis(r *http.Request, name string) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("invalid %s: want unix milliseconds", name)
	}
	return v, nil
}
