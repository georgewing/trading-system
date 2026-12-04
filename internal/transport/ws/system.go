package ws

// Additional market/system topics added to align the WebSocket contract with
// the project plan: market.tick (BBO), strategy.status and system.metric.
//
// The payload builders are pure so they can be tested without a connection.

import (
	"strings"

	"trading-system/internal/hft/risk"
)

// SystemMetric is a point-in-time view of pipeline health pushed on the
// "system" topic. Backlogs are current queue depths; drops are cumulative
// since process start.
type SystemMetric struct {
	TS              int64  `json:"ts"`
	InboundBacklog  uint64 `json:"inbound_backlog"`
	OutboundBacklog uint64 `json:"outbound_backlog"`
	DroppedInbound  uint64 `json:"dropped_inbound"`
	DroppedOutbound uint64 `json:"dropped_outbound"`
	Clients         int64  `json:"clients"`
}

// SystemFeed supplies pipeline health to the WS server. A nil feed means the
// "system" topic produces no data.
type SystemFeed interface {
	Snapshot() SystemMetric
}

// tickDTO is the best-bid-offer wire form. Prices and quantities are decimal
// strings in the instrument's units.
type tickDTO struct {
	Symbol   string `json:"symbol"`
	UpdateID uint64 `json:"update_id"`
	Bid      string `json:"bid"`
	BidQty   string `json:"bid_qty"`
	Ask      string `json:"ask"`
	AskQty   string `json:"ask_qty"`
	Ts       int64  `json:"ts"`
}

// strategyStatusDTO reports one strategy's breaker state. The state is derived
// from risk events, which are the only strategy-state source of truth today.
type strategyStatusDTO struct {
	Symbol    string `json:"symbol,omitempty"`
	AccountID uint64 `json:"account_id"`
	Strategy  string `json:"strategy"`
	State     string `json:"state"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	Ts        int64  `json:"ts"`
}

// strategyStates are the wire state names.
const (
	stateRunning    = "RUNNING"
	statePaused     = "PAUSED"
	stateHalted     = "HALTED"
	stateCancelOnly = "CANCEL_ONLY"
)

// strategyState maps a risk event to a strategy state transition. It returns
// false for events that do not change strategy state.
func strategyState(ev risk.Event) (string, bool) {
	if ev.Code == risk.CodeResumed {
		return stateRunning, true
	}
	switch ev.Action {
	case risk.ActionPause:
		return statePaused, true
	case risk.ActionHalt:
		return stateHalted, true
	case risk.ActionCancelOnly:
		return stateCancelOnly, true
	}
	return "", false
}

func normalizeStrategy(name string) string {
	if s := strings.TrimSpace(name); s != "" {
		return s
	}
	return "default"
}

// strategyStatusFromEvent builds the wire status for one state-changing event.
func strategyStatusFromEvent(ev risk.Event) strategyStatusDTO {
	state, _ := strategyState(ev)
	return strategyStatusDTO{
		Symbol:    ev.Symbol,
		AccountID: ev.AccountID,
		Strategy:  normalizeStrategy(ev.Strategy),
		State:     state,
		Code:      ev.Code,
		Message:   ev.Message,
		Ts:        ev.TS,
	}
}

// latestStrategyStatuses folds a list of events into the latest state per
// (account, strategy). The input is ordered oldest first, matching
// RiskFeed.Recent, so later events overwrite earlier ones.
func latestStrategyStatuses(events []risk.Event) []strategyStatusDTO {
	type key struct {
		account  uint64
		strategy string
	}

	latest := make(map[key]strategyStatusDTO, len(events))
	order := make([]key, 0, len(events))

	for _, ev := range events {
		if _, ok := strategyState(ev); !ok {
			continue
		}
		k := key{account: ev.AccountID, strategy: normalizeStrategy(ev.Strategy)}
		if _, seen := latest[k]; !seen {
			order = append(order, k)
		}
		latest[k] = strategyStatusFromEvent(ev)
	}

	out := make([]strategyStatusDTO, 0, len(order))
	for _, k := range order {
		out = append(out, latest[k])
	}
	return out
}
