package strategy

import "fmt"

// NewByName builds a strategy from its configured name. It is the single place
// that maps a name string to a constructor, shared by the backtest CLI and the
// server-side backtest jobs.
func NewByName(name string) (Strategy, error) {
	switch name {
	case "", "noop":
		return NewNoop(), nil
	case "market_maker":
		return NewMarketMaker(), nil
	case "stat_arb":
		return NewStatArb(), nil
	default:
		return nil, fmt.Errorf("unknown strategy %q (want noop, market_maker or stat_arb)", name)
	}
}
