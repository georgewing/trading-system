package backtest

// Reusable backtest execution. The CLI and the HTTP job runner both call Run so
// they cannot drift apart.

import (
	"context"
	"fmt"
	"log"
	"sort"

	"trading-system/internal/strategy"
)

// JobConfig is everything a run needs beyond the data source and strategy.
type JobConfig struct {
	Sim         Config
	Runner      strategy.RunnerConfig
	Params      map[string]string
	TimerMillis int64
	BarMillis   int64
}

// Run replays src through strat and returns the performance report.
func Run(ctx context.Context, src Source, strat strategy.Strategy, cfg JobConfig) (Report, error) {
	sim := NewSimulator(cfg.Sim)

	runner := strategy.NewRunner(strat, sim, cfg.Runner)
	if err := runner.Init(cfg.Params); err != nil {
		return Report{}, fmt.Errorf("init strategy %s: %w", strat.Name(), err)
	}
	defer func() {
		if err := runner.Stop(); err != nil {
			log.Printf("strategy stop: %v", err)
		}
	}()

	events, symbols, err := replay(ctx, src, sim, runner, cfg.TimerMillis)
	if err != nil {
		return Report{}, err
	}

	return BuildReport(ReportInput{
		Strategy:  strat.Name(),
		Symbols:   symbols,
		Events:    events,
		BarMillis: cfg.BarMillis,
		Portfolio: sim.Portfolio(),
		Stats:     sim.Stats(),
		Equity:    sim.Equity(),
	}), nil
}

// replay drives the simulator and the strategy from one monotonic event stream.
// Market state is applied before the strategy callback so a strategy always
// observes the consequence of the event it is reacting to.
func replay(ctx context.Context, src Source, sim *Simulator, runner *strategy.Runner, timerMillis int64) (int, []string, error) {
	if timerMillis <= 0 {
		timerMillis = 60_000
	}

	symbols := make(map[string]struct{})
	var events int
	var lastTimer int64

	var ev Event
	for {
		ok, err := src.Next(ctx, &ev)
		if err != nil {
			return events, sortedSymbols(symbols), err
		}
		if !ok {
			break
		}
		events++
		symbols[ev.Symbol] = struct{}{}

		switch ev.Kind {
		case KindBook:
			if ev.Book == nil {
				continue
			}
			sim.ApplyBook(ev.Symbol, ev.Book.Bids, ev.Book.Asks, ev.TS)
			if view, ok := sim.Book(ev.Symbol); ok {
				if err := runner.OnBook(view); err != nil {
					log.Printf("strategy on_book: %v", err)
				}
			}

		case KindTrade:
			if ev.Trade == nil {
				continue
			}
			view := strategy.TradeView{
				Symbol: ev.Symbol,
				Price:  ev.Trade.Price,
				Qty:    ev.Trade.Qty,
				TS:     ev.TS,
			}
			sim.ApplyTrade(view)
			if err := runner.OnTrade(view); err != nil {
				log.Printf("strategy on_trade: %v", err)
			}
		}

		if ev.TS-lastTimer >= timerMillis {
			lastTimer = ev.TS
			if err := runner.OnTimer(ev.TS); err != nil {
				log.Printf("strategy on_timer: %v", err)
			}
		}
	}

	if err := runner.OnTimer(sim.Now()); err != nil {
		log.Printf("strategy final timer: %v", err)
	}
	return events, sortedSymbols(symbols), nil
}

func sortedSymbols(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
