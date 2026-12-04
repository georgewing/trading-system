package memstore

import (
	"testing"
	"time"

	"trading-system/internal/hft/domain"
)

func TestKlinesAggregates5mFrom1m(t *testing.T) {
	m := New(Config{})

	base := time.Now().UnixMilli()
	base -= base % 300_000 // align to a 5m bucket

	for i := 0; i < 5; i++ {
		open := base + int64(i)*60_000
		m.Apply(domain.Event{
			Kind:   domain.KindKline,
			Symbol: "BTCUSDT",
			Kline: &domain.Kline{
				Interval: "1m",
				OpenTime: open,
				Open:     10 + int64(i),
				High:     20 + int64(i),
				Low:      1 + int64(i),
				Close:    15 + int64(i),
				Volume:   100,
			},
		})
	}

	got := m.Klines("BTCUSDT", "5m", 10)
	if len(got) != 1 {
		t.Fatalf("candles = %d, want 1", len(got))
	}

	k := got[0]
	if k.Interval != "5m" {
		t.Fatalf("interval = %q, want 5m", k.Interval)
	}
	if k.OpenTime != base {
		t.Fatalf("open_time = %d, want %d", k.OpenTime, base)
	}
	if k.Open != 10 || k.Close != 19 {
		t.Fatalf("open/close = %d/%d, want 10/19", k.Open, k.Close)
	}
	if k.High != 24 || k.Low != 1 {
		t.Fatalf("high/low = %d/%d, want 24/1", k.High, k.Low)
	}
	if k.Volume != 500 {
		t.Fatalf("volume = %d, want 500", k.Volume)
	}
}

func TestKlinesUnsupportedIntervalIsEmpty(t *testing.T) {
	m := New(Config{})
	m.Apply(domain.Event{
		Kind:   domain.KindKline,
		Symbol: "BTCUSDT",
		Kline: &domain.Kline{
			Interval: "1m", OpenTime: 1_700_000_000_000,
			Open: 1, High: 2, Low: 1, Close: 2, Volume: 5,
		},
	})

	if got := m.Klines("BTCUSDT", "7m", 10); len(got) != 0 {
		t.Fatalf("candles = %+v, want empty for an unsupported interval", got)
	}
}

func TestKlinesPrefersStoredInterval(t *testing.T) {
	m := New(Config{})
	m.Apply(domain.Event{
		Kind:   domain.KindKline,
		Symbol: "BTCUSDT",
		Kline: &domain.Kline{
			Interval: "5m", OpenTime: 1_700_000_000_000,
			Open: 7, High: 9, Low: 6, Close: 8, Volume: 42,
		},
	})

	got := m.Klines("BTCUSDT", "5m", 10)
	if len(got) != 1 || got[0].Open != 7 || got[0].Volume != 42 {
		t.Fatalf("candles = %+v, want the stored 5m candle", got)
	}
}
