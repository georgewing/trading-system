package synthetic

import (
	"context"
	"testing"
	"time"

	"trading-system/internal/hft/domain"
)

func TestNewRequiresSymbol(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("New(Config{}) error = nil, want symbol error")
	}
}

func TestNewDefaults(t *testing.T) {
	src, err := New(Config{Symbol: "BTCUSDT"})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if src.cfg.Interval != "1m" || src.cfg.StartPrice <= 0 ||
		src.cfg.TickMillis <= 0 || src.cfg.DepthLevels <= 0 || src.cfg.QuantityUnit <= 0 {
		t.Fatalf("defaults not applied: %+v", src.cfg)
	}
}

func TestRunEmitsEveryKind(t *testing.T) {
	src, err := New(Config{
		Symbol:      "BTCUSDT",
		StartPrice:  100_000_000,
		TickMillis:  1,
		DepthLevels: 3,
		Seed:        1,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	counts := map[domain.Kind]int{}
	var badBook bool

	if err := src.Run(ctx, []string{"BTCUSDT"}, func(ev domain.Event) {
		counts[ev.Kind]++
		if ev.Kind == domain.KindDepth {
			d := ev.Depth
			if d == nil || len(d.Bids) != 3 || len(d.Asks) != 3 {
				badBook = true
				return
			}
			if d.Bids[0].Price >= d.Asks[0].Price {
				badBook = true
			}
		}
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	for _, kind := range []domain.Kind{domain.KindTick, domain.KindDepth, domain.KindTrade, domain.KindKline} {
		if counts[kind] == 0 {
			t.Fatalf("kind %s not emitted: %v", kind, counts)
		}
	}
	if badBook {
		t.Fatal("depth snapshot is malformed")
	}
}

func TestRunHonorsCancel(t *testing.T) {
	src, err := New(Config{Symbol: "BTCUSDT", TickMillis: 5})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan error, 1)
	go func() {
		done <- src.Run(ctx, nil, func(domain.Event) {})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return after cancel")
	}
}
