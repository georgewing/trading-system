package app

// Market-data persistence: batches exchange trades and depth snapshots from the
// live fan-out into ClickHouse.
//
// The sink must never block the feed. It reads the fan-out channel and writes
// in batches; when ClickHouse is slow the fan-out's bounded channel drops
// events for this subscriber, which the fan-out already counts. Insert failures
// are counted as sink failures and logged, and the batch is discarded rather
// than retried, so one unhealthy batch cannot stall the stream.

import (
	"context"
	"log"
	"time"

	"trading-system/internal/hft/domain"
	"trading-system/internal/observability"
	"trading-system/internal/storage/clickhouse"
)

const (
	marketSinkBatch     = 256
	marketSinkFlushTick = 200 * time.Millisecond
	marketSinkTopics    = "market-store"
)

// startMarketSink subscribes to trade and depth topics and returns once the
// writer goroutine is running. The returned stop function unsubscribes; the
// goroutine also exits when ctx is done, after flushing what it buffered.
func startMarketSink(
	ctx context.Context,
	fanout domain.Fanout,
	writer *clickhouse.Writer,
	met observability.Recorder,
) (func(), error) {
	ch, stop, err := fanout.Subscribe([]string{"trade:*", "depth:*"})
	if err != nil {
		return nil, err
	}

	go func() {
		defer stop()

		trades := make([]clickhouse.MarketTrade, 0, marketSinkBatch)
		depths := make([]clickhouse.DepthSnapshot, 0, marketSinkBatch/8)

		flush := func() {
			if len(trades) > 0 {
				if err := writer.InsertMarketTrades(ctx, trades); err != nil {
					met.IncSinkFailure(marketSinkTopics)
					log.Printf("market store: trades flush failed: %v", err)
				}
				trades = trades[:0]
			}
			if len(depths) > 0 {
				if err := writer.InsertDepths(ctx, depths); err != nil {
					met.IncSinkFailure(marketSinkTopics)
					log.Printf("market store: depth flush failed: %v", err)
				}
				depths = depths[:0]
			}
		}

		ticker := time.NewTicker(marketSinkFlushTick)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				flush()
				return

			case ev, ok := <-ch:
				if !ok {
					flush()
					return
				}
				switch ev.Kind {
				case domain.KindTrade:
					if rec, ok := marketTradeFromEvent(ev); ok {
						trades = append(trades, rec)
					}
				case domain.KindDepth:
					if rec, ok := depthFromEvent(ev); ok {
						depths = append(depths, rec)
					}
				}
				if len(trades) >= marketSinkBatch || len(depths) >= marketSinkBatch/8 {
					flush()
				}

			case <-ticker.C:
				flush()
			}
		}
	}()

	return stop, nil
}

// eventMillis picks the best available timestamp for a market event.
func eventMillis(ev domain.Event, preferred int64) int64 {
	for _, ts := range []int64{preferred, ev.TS, ev.RecvTS} {
		if ts > 0 {
			return ts
		}
	}
	return time.Now().UnixMilli()
}

func marketTradeFromEvent(ev domain.Event) (clickhouse.MarketTrade, bool) {
	if ev.Trade == nil {
		return clickhouse.MarketTrade{}, false
	}
	return clickhouse.MarketTrade{
		TS:           time.UnixMilli(eventMillis(ev, ev.Trade.TS)).UTC(),
		Symbol:       ev.Symbol,
		TradeID:      ev.Trade.ID,
		Price:        ev.Trade.Price,
		Quantity:     ev.Trade.Qty,
		BuyerIsMaker: ev.Trade.BuyerIsMaker,
	}, true
}

func depthFromEvent(ev domain.Event) (clickhouse.DepthSnapshot, bool) {
	if ev.Depth == nil {
		return clickhouse.DepthSnapshot{}, false
	}
	snap := clickhouse.DepthSnapshot{
		TS:           time.UnixMilli(eventMillis(ev, 0)).UTC(),
		Symbol:       ev.Symbol,
		LastUpdateID: ev.Depth.UpdateID,
		BidPrice:     make([]int64, 0, len(ev.Depth.Bids)),
		BidQty:       make([]int64, 0, len(ev.Depth.Bids)),
		AskPrice:     make([]int64, 0, len(ev.Depth.Asks)),
		AskQty:       make([]int64, 0, len(ev.Depth.Asks)),
	}
	for _, lv := range ev.Depth.Bids {
		snap.BidPrice = append(snap.BidPrice, lv.Price)
		snap.BidQty = append(snap.BidQty, lv.Qty)
	}
	for _, lv := range ev.Depth.Asks {
		snap.AskPrice = append(snap.AskPrice, lv.Price)
		snap.AskQty = append(snap.AskQty, lv.Qty)
	}
	return snap, true
}
