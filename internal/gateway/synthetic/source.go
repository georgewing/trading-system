// Package synthetic provides a local market-data source for offline demos.
//
// It is not a simulator of any venue: it emits a random-walk best bid/offer, a
// matching book, periodic prints and rolling candles so the terminal, the paper
// venue and the risk reference price all have data when no exchange is
// reachable. It must never be the default provider.
package synthetic

import (
	"context"
	"fmt"
	"math/rand"
	"time"

	"trading-system/internal/hft/domain"
)

const (
	defaultStartPrice  = 62_975_480_000_000 // 62975.48 at price precision 8
	defaultTickMillis  = 200
	defaultDepthLevels = 20
	quantityLot        = 100_000 // 0.001 at quantity precision 8
)

// Config configures the demo feed. Zero values fall back to defaults.
type Config struct {
	Symbol       string
	Interval     string // candle interval, default "1m"
	StartPrice   int64  // ticks
	TickMillis   int
	DepthLevels  int
	Seed         int64
	QuantityUnit int64 // quantity step in lots, default 100000
}

// Source emits synthetic market data until ctx is cancelled.
type Source struct {
	cfg Config
}

// New validates cfg and returns a Source.
func New(cfg Config) (*Source, error) {
	if cfg.Symbol == "" {
		return nil, fmt.Errorf("synthetic: symbol is required")
	}
	if cfg.Interval == "" {
		cfg.Interval = "1m"
	}
	if cfg.StartPrice <= 0 {
		cfg.StartPrice = defaultStartPrice
	}
	if cfg.TickMillis <= 0 {
		cfg.TickMillis = defaultTickMillis
	}
	if cfg.DepthLevels <= 0 {
		cfg.DepthLevels = defaultDepthLevels
	}
	if cfg.QuantityUnit <= 0 {
		cfg.QuantityUnit = quantityLot
	}
	return &Source{cfg: cfg}, nil
}

// Reconnects always reports 0: the source never disconnects.
func (s *Source) Reconnects() uint64 { return 0 }

// Run emits ticks, trades, depth and candles on a fixed cadence until ctx ends.
func (s *Source) Run(ctx context.Context, symbols []string, emit domain.Emitter) error {
	if emit == nil {
		return fmt.Errorf("synthetic: nil emitter")
	}

	rng := rand.New(rand.NewSource(s.cfg.Seed))
	symbol := s.cfg.Symbol
	if len(symbols) > 0 && symbols[0] != "" {
		symbol = symbols[0]
	}

	step := s.cfg.StartPrice / 10_000 // about one basis point
	if step <= 0 {
		step = 1
	}

	mid := s.cfg.StartPrice
	var updateID, tradeID uint64

	type candle struct {
		open, high, low, close, volume int64
		bucket                         int64
		started                        bool
	}
	var c candle

	ticker := time.NewTicker(time.Duration(s.cfg.TickMillis) * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}

		now := time.Now().UnixMilli()

		// Random walk of at most one basis point per tick.
		mid += int64(rng.Intn(int(2*step)+1)) - step
		if mid <= step {
			mid = s.cfg.StartPrice
		}

		updateID++
		half := step / 2
		if half < 1 {
			half = 1
		}

		emit(domain.Event{
			Kind:   domain.KindTick,
			Symbol: symbol,
			TS:     now,
			RecvTS: now,
			Tick: &domain.Tick{
				UpdateID: updateID,
				BidPrice: mid - half,
				BidQty:   s.qty(rng),
				AskPrice: mid + half,
				AskQty:   s.qty(rng),
			},
		})

		bids := make([]domain.Level, 0, s.cfg.DepthLevels)
		asks := make([]domain.Level, 0, s.cfg.DepthLevels)
		for i := 0; i < s.cfg.DepthLevels; i++ {
			offset := int64(i) * step
			bids = append(bids, domain.Level{Price: mid - half - offset, Qty: s.qty(rng)})
			asks = append(asks, domain.Level{Price: mid + half + offset, Qty: s.qty(rng)})
		}
		emit(domain.Event{
			Kind:   domain.KindDepth,
			Symbol: symbol,
			TS:     now,
			RecvTS: now,
			Depth:  &domain.Depth{UpdateID: updateID, Bids: bids, Asks: asks},
		})

		// Print on every other tick so the tape moves at half the depth rate.
		if updateID%2 == 0 {
			tradeID++
			price := mid - half
			if rng.Intn(2) == 1 {
				price = mid + half
			}
			qty := s.qty(rng)
			emit(domain.Event{
				Kind:   domain.KindTrade,
				Symbol: symbol,
				TS:     now,
				RecvTS: now,
				Trade: &domain.Trade{
					ID:           tradeID,
					Price:        price,
					Qty:          qty,
					BuyerIsMaker: rng.Intn(2) == 0,
					TS:           now,
				},
			})

			bucket := now - now%60_000
			if !c.started || bucket != c.bucket {
				c = candle{open: price, high: price, low: price, close: price, bucket: bucket, started: true}
			}
			if price > c.high {
				c.high = price
			}
			if price < c.low {
				c.low = price
			}
			c.close = price
			c.volume += qty

			emit(domain.Event{
				Kind:   domain.KindKline,
				Symbol: symbol,
				TS:     now,
				RecvTS: now,
				Kline: &domain.Kline{
					Interval: s.cfg.Interval,
					OpenTime: c.bucket,
					Open:     c.open,
					High:     c.high,
					Low:      c.low,
					Close:    c.close,
					Volume:   c.volume,
					Closed:   false,
				},
			})
		}
	}
}

// qty returns a random size in lots.
func (s *Source) qty(rng *rand.Rand) int64 {
	return int64(1+rng.Intn(10)) * s.cfg.QuantityUnit
}
