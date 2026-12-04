package app

// In-memory kline history: an opt-in fallback for local demos when no durable
// store is configured.
//
// The snapshot buffer is bounded (store_kline_cap) and vanishes on restart, so
// this is not durable history. It exists only so the terminal's range controls
// work on a laptop without ClickHouse; the API reports history_source=memory
// so the UI can label it.

import (
	"context"

	"trading-system/internal/hft/domain"
)

// memKlineHistory serves stored-range queries from the in-memory snapshotter.
type memKlineHistory struct {
	snap domain.Snapshotter
}

func (h memKlineHistory) QueryKlines(_ context.Context, symbol string, from, to int64, limit int) ([]domain.Kline, error) {
	return filterKlines(h.snap.Klines(symbol, "1m", limit), from, to, limit), nil
}

func (h memKlineHistory) QueryKlinesInterval(_ context.Context, symbol, interval string, from, to int64, limit int) ([]domain.Kline, error) {
	return filterKlines(h.snap.Klines(symbol, interval, limit), from, to, limit), nil
}

// filterKlines keeps candles whose open_time lies in [from, to] and trims the
// result to the newest limit rows. Non-positive bounds are open-ended.
func filterKlines(rows []domain.Kline, from, to int64, limit int) []domain.Kline {
	out := make([]domain.Kline, 0, len(rows))
	for _, k := range rows {
		if from > 0 && k.OpenTime < from {
			continue
		}
		if to > 0 && k.OpenTime > to {
			continue
		}
		out = append(out, k)
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
