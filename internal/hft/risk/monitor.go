package risk

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// Action is the risk supervisor's response to a strategy.
type Action string

const (
	ActionAllow      Action = "ALLOW"
	ActionReject     Action = "REJECT"
	ActionCancelOnly Action = "CANCEL_ONLY"
	ActionPause      Action = "PAUSE"
	ActionHalt       Action = "HALT"
	// ActionThrottle slows a strategy down for a short window and then clears
	// itself, unlike Pause (cooldown-dependent) and Halt (manual reset).
	ActionThrottle Action = "THROTTLE"
)

// Decision codes produced by the intraday monitor. They share the Code space
// with the pre-trade guard so clients can match on one field.
const (
	CodeMaxOpenOrders  = "MAX_OPEN_ORDERS"
	CodeCancelRatio    = "CANCEL_RATIO"
	CodeDailyLoss      = "DAILY_LOSS"
	CodeDrawdown       = "DRAWDOWN"
	CodeStrategyPaused = "STRATEGY_PAUSED"
	CodeStrategyHalted = "STRATEGY_HALTED"
	CodeCancelOnly     = "CANCEL_ONLY"
	CodeResumed        = "RESUMED"
	CodeAbnormalFill   = "ABNORMAL_FILL"
	CodeThrottled      = "RATE_THROTTLED"
)

// IntradayConfig controls post-trade monitoring. Zero values disable the
// corresponding check.
type IntradayConfig struct {
	// MaxCancelRatioBps pauses a strategy when cancels/orders in the window
	// exceeds this ratio. For example 8000 means 80%.
	MaxCancelRatioBps int64
	// CancelWindow is the sliding window for the cancel ratio.
	CancelWindow time.Duration
	// MinCancelSamples is the number of orders plus cancels required before the
	// ratio is evaluated, so the first cancel cannot trip the breaker.
	MinCancelSamples int
	// MaxOpenOrders rejects new orders after this many resting orders.
	MaxOpenOrders int
	// MaxDailyLoss halts trading once realized plus unrealized PnL reaches
	// -MaxDailyLoss (notional units).
	MaxDailyLoss int64
	// MaxDrawdownBps halts or pauses once equity drops this far from its peak.
	MaxDrawdownBps int64
	// Cooldown is how long a pause lasts before auto-resume.
	Cooldown time.Duration
	// ResumeAuto re-enables a paused strategy after Cooldown. When false a
	// breach escalates to HALT and needs a manual Reset.
	ResumeAuto bool
	// MaxFillDeviationBps trips a breaker when a fill price deviates from the
	// reference mid by more than this. Zero disables it.
	MaxFillDeviationBps int64
	// ThrottleOrdersPerWindow and ThrottleWindow implement 徐频: once the window
	// holds more than this many orders and cancels, new orders are rejected with
	// RATE_THROTTLED for ThrottleWindow instead of pausing the strategy.
	ThrottleOrdersPerWindow int
	ThrottleWindow          time.Duration
}

// Enabled reports whether any intraday check is configured.
func (c IntradayConfig) Enabled() bool {
	return c.MaxCancelRatioBps > 0 ||
		c.MaxOpenOrders > 0 ||
		c.MaxDailyLoss > 0 ||
		c.MaxDrawdownBps > 0 ||
		c.MaxFillDeviationBps > 0 ||
		c.ThrottleOrdersPerWindow > 0
}

// Trigger describes a state change caused by a breach. Callers persist and
// publish it.
type Trigger struct {
	Code    string
	Action  Action
	Message string
}

type monitorState struct {
	windowStart time.Time
	orders      int
	cancels     int
	fills       int
	open        int
	peakEquity  int64

	action  Action
	reason  string
	message string
	until   time.Time
}

// Subject identifies the party a breaker state belongs to. Strategy is
// normalized with NormalizeStrategy, so untagged orders share DefaultStrategy.
type Subject struct {
	AccountID uint64
	Strategy  string
}

func (s Subject) normalized() Subject {
	s.Strategy = NormalizeStrategy(s.Strategy)
	return s
}

// Monitor is the stateful intraday risk supervisor. One state exists per
// (account, strategy) pair, so a breach pauses only the strategy responsible
// for it rather than every strategy on the account.
type Monitor struct {
	cfg IntradayConfig
	pos *Positions
	now func() time.Time

	mu     sync.Mutex
	states map[Subject]*monitorState
}

// NewMonitor builds a monitor. positions may be nil, which disables the PnL
// checks.
func NewMonitor(cfg IntradayConfig, positions *Positions) *Monitor {
	return &Monitor{
		cfg:    cfg,
		pos:    positions,
		now:    time.Now,
		states: make(map[Subject]*monitorState),
	}
}

// SetClock overrides the wall clock; tests and replay use this.
func (m *Monitor) SetClock(now func() time.Time) {
	if now != nil {
		m.now = now
	}
}

// Check evaluates the supervisor state before an order is accepted. It returns
// the decision plus any state transitions the caller must publish.
func (m *Monitor) Check(sub Subject, now time.Time) (Decision, []Trigger) {
	if !m.cfg.Enabled() {
		return Decision{Approved: true, Code: CodeOK}, nil
	}
	if now.IsZero() {
		now = m.now()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), now)
	var triggers []Trigger

	switch st.action {
	case ActionHalt:
		return reject(CodeStrategyHalted, st.message), nil

	case ActionPause:
		if m.cfg.ResumeAuto && !now.Before(st.until) {
			st.action = ActionAllow
			st.reason = ""
			st.message = ""
			st.until = time.Time{}
			triggers = append(triggers, Trigger{
				Code:    CodeResumed,
				Action:  ActionAllow,
				Message: "strategy resumed after cooldown",
			})
		} else {
			return reject(CodeStrategyPaused, st.message), nil
		}

	case ActionCancelOnly:
		return reject(CodeCancelOnly, st.message), nil

	case ActionThrottle:
		if now.Before(st.until) {
			return reject(CodeThrottled, st.message), nil
		}
		st.action = ActionAllow
		st.reason = ""
		st.message = ""
		st.until = time.Time{}
		triggers = append(triggers, Trigger{
			Code:    CodeResumed,
			Action:  ActionAllow,
			Message: "throttle lifted",
		})
	}

	if m.cfg.MaxOpenOrders > 0 && st.open >= m.cfg.MaxOpenOrders {
		return reject(CodeMaxOpenOrders, fmt.Sprintf(
			"open orders %d reached max %d", st.open, m.cfg.MaxOpenOrders,
		)), triggers
	}

	if m.cancelRatioBreachedLocked(st) {
		action := m.breachAction()
		msg := fmt.Sprintf("cancel ratio %d bps exceeded %d bps over %s",
			m.cancelRatioBpsLocked(st), m.cfg.MaxCancelRatioBps, m.cfg.CancelWindow)
		triggers = append(triggers, m.tripLocked(st, CodeCancelRatio, action, msg, now))
		return reject(actionCode(action), msg), triggers
	}

	if m.cfg.ThrottleOrdersPerWindow > 0 && m.cfg.ThrottleWindow > 0 &&
		st.orders+st.cancels > m.cfg.ThrottleOrdersPerWindow {
		msg := fmt.Sprintf("order rate %d over %s exceeds throttle %d",
			st.orders+st.cancels, m.cfg.ThrottleWindow, m.cfg.ThrottleOrdersPerWindow)
		triggers = append(triggers, m.tripThrottleLocked(st, msg, now))
		return reject(CodeThrottled, msg), triggers
	}

	return Decision{Approved: true, Code: CodeOK}, triggers
}

// Evaluate checks PnL-based limits. Call it after fills are applied.
func (m *Monitor) Evaluate(sub Subject, now time.Time) []Trigger {
	if !m.cfg.Enabled() || m.pos == nil {
		return nil
	}
	if m.cfg.MaxDailyLoss <= 0 && m.cfg.MaxDrawdownBps <= 0 {
		return nil
	}
	if now.IsZero() {
		now = m.now()
	}

	sub = sub.normalized()

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub, now)
	if st.action == ActionHalt {
		return nil
	}

	equity := m.pos.StrategyEquity(sub.AccountID, sub.Strategy)
	if equity > st.peakEquity {
		st.peakEquity = equity
	}

	if m.cfg.MaxDailyLoss > 0 && equity <= -m.cfg.MaxDailyLoss {
		msg := fmt.Sprintf("equity %d reached daily loss limit -%d", equity, m.cfg.MaxDailyLoss)
		return []Trigger{m.tripLocked(st, CodeDailyLoss, ActionHalt, msg, now)}
	}

	if m.cfg.MaxDrawdownBps > 0 && st.peakEquity > 0 {
		dd := (st.peakEquity - equity) * 10000 / st.peakEquity
		if dd > m.cfg.MaxDrawdownBps {
			action := m.breachAction()
			msg := fmt.Sprintf("drawdown %d bps exceeded %d bps", dd, m.cfg.MaxDrawdownBps)
			return []Trigger{m.tripLocked(st, CodeDrawdown, action, msg, now)}
		}
	}

	return nil
}

// OnOrderAccepted records one accepted order for open-order and cancel-ratio
// accounting.
func (m *Monitor) OnOrderAccepted(sub Subject, now time.Time) {
	if !m.cfg.Enabled() {
		return
	}
	if now.IsZero() {
		now = m.now()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), now)
	st.open++
	st.orders++
}

// OnOrderClosed releases one open order. It is idempotent with respect to
// underflow.
func (m *Monitor) OnOrderClosed(sub Subject) {
	if !m.cfg.Enabled() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), m.now())
	if st.open > 0 {
		st.open--
	}
}

// StrategySnapshot is a read-only view of one strategy's intraday state. It
// backs the strategy monitor panel and never mutates the monitor.
type StrategySnapshot struct {
	AccountID      uint64
	Strategy       string
	Action         Action
	Message        string
	Orders         int
	Fills          int
	Cancels        int
	OpenOrders     int
	PeakEquity     int64
	CancelRatioBps int64
}

// OnOrderFilled records a fully filled order for the fill-rate metric. Partial
// fills are not counted; the order counts once when it reaches FILLED.
func (m *Monitor) OnOrderFilled(sub Subject) {
	if !m.cfg.Enabled() {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), m.now())
	st.fills++
}

// Snapshot returns one strategy's state. The second return is false when the
// strategy has no recorded activity.
func (m *Monitor) Snapshot(sub Subject) (StrategySnapshot, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.states[sub.normalized()]
	if st == nil {
		return StrategySnapshot{}, false
	}
	return m.snapshotLocked(sub.normalized(), st), true
}

// Snapshots returns one entry per tracked (account, strategy), sorted by
// account then strategy.
func (m *Monitor) Snapshots() []StrategySnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]StrategySnapshot, 0, len(m.states))
	for sub, st := range m.states {
		out = append(out, m.snapshotLocked(sub, st))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AccountID != out[j].AccountID {
			return out[i].AccountID < out[j].AccountID
		}
		return out[i].Strategy < out[j].Strategy
	})
	return out
}

func (m *Monitor) snapshotLocked(sub Subject, st *monitorState) StrategySnapshot {
	action := st.action
	if action == "" {
		action = ActionAllow
	}
	return StrategySnapshot{
		AccountID:      sub.AccountID,
		Strategy:       sub.Strategy,
		Action:         action,
		Message:        st.message,
		Orders:         st.orders,
		Fills:          st.fills,
		Cancels:        st.cancels,
		OpenOrders:     st.open,
		PeakEquity:     st.peakEquity,
		CancelRatioBps: m.cancelRatioBpsLocked(st),
	}
}

// OnCancel records one cancellation so the cancel ratio sees it. The gateway
// cancel path calls it through risk.Engine.OnCancel.
func (m *Monitor) OnCancel(sub Subject, now time.Time) {
	if !m.cfg.Enabled() {
		return
	}
	if now.IsZero() {
		now = m.now()
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), now)
	st.cancels++
	if st.open > 0 {
		st.open--
	}
}

// OnFill checks one fill against the reference mid and trips a breaker when the
// deviation is too large. It is the 成交异常 check: a fill far from the book
// suggests a bad price, a stale reference or a broken venue.
func (m *Monitor) OnFill(sub Subject, fillPrice, referencePrice int64, now time.Time) []Trigger {
	if !m.cfg.Enabled() || m.cfg.MaxFillDeviationBps <= 0 {
		return nil
	}
	if fillPrice <= 0 || referencePrice <= 0 {
		return nil
	}
	if now.IsZero() {
		now = m.now()
	}

	diff := fillPrice - referencePrice
	if diff < 0 {
		diff = -diff
	}
	if !mulGt(uint64(diff), 10_000, uint64(referencePrice), uint64(m.cfg.MaxFillDeviationBps)) {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), now)
	if st.action == ActionHalt {
		return nil
	}

	action := m.breachAction()
	msg := fmt.Sprintf("fill %d deviates from reference %d by more than %d bps",
		fillPrice, referencePrice, m.cfg.MaxFillDeviationBps)
	return []Trigger{m.tripLocked(st, CodeAbnormalFill, action, msg, now)}
}

// SetCancelOnly puts a strategy into 只撤不下 mode: new orders are rejected but
// cancels still work.
func (m *Monitor) SetCancelOnly(sub Subject, message string) {
	if message == "" {
		message = "cancel-only mode set by operator"
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.stateLocked(sub.normalized(), m.now())
	st.action = ActionCancelOnly
	st.reason = CodeCancelOnly
	st.message = message
	st.until = time.Time{}
}

func (m *Monitor) tripThrottleLocked(st *monitorState, msg string, now time.Time) Trigger {
	st.action = ActionThrottle
	st.reason = CodeThrottled
	st.message = msg
	st.until = now.Add(m.cfg.ThrottleWindow)
	st.orders = 0
	st.cancels = 0
	st.windowStart = now

	return Trigger{Code: CodeThrottled, Action: ActionThrottle, Message: msg}
}

// State returns the current action and its message.
func (m *Monitor) State(sub Subject) (Action, string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st := m.states[sub.normalized()]
	if st == nil || st.action == "" {
		return ActionAllow, ""
	}
	return st.action, st.message
}

// Reset clears a halt or pause. It is the manual override for operators.
func (m *Monitor) Reset(sub Subject) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.states, sub.normalized())
}

func (m *Monitor) stateLocked(sub Subject, now time.Time) *monitorState {
	st := m.states[sub]
	if st == nil {
		st = &monitorState{windowStart: now, action: ActionAllow}
		m.states[sub] = st
	}
	if m.cfg.CancelWindow > 0 && !st.windowStart.IsZero() && now.Sub(st.windowStart) >= m.cfg.CancelWindow {
		st.windowStart = now
		st.orders = 0
		st.cancels = 0
	}
	return st
}

func (m *Monitor) cancelRatioBreachedLocked(st *monitorState) bool {
	if m.cfg.MaxCancelRatioBps <= 0 || m.cfg.CancelWindow <= 0 {
		return false
	}
	minSamples := m.cfg.MinCancelSamples
	if minSamples <= 0 {
		minSamples = 5
	}
	total := st.orders + st.cancels
	if total < minSamples || total == 0 {
		return false
	}
	return int64(st.cancels)*10000/int64(total) > m.cfg.MaxCancelRatioBps
}

func (m *Monitor) cancelRatioBpsLocked(st *monitorState) int64 {
	total := st.orders + st.cancels
	if total == 0 {
		return 0
	}
	return int64(st.cancels) * 10000 / int64(total)
}

func (m *Monitor) breachAction() Action {
	if m.cfg.ResumeAuto && m.cfg.Cooldown > 0 {
		return ActionPause
	}
	return ActionHalt
}

func (m *Monitor) tripLocked(st *monitorState, code string, action Action, msg string, now time.Time) Trigger {
	st.action = action
	st.reason = code
	st.message = msg
	st.until = time.Time{}
	if action == ActionPause {
		st.until = now.Add(m.cfg.Cooldown)
	}
	st.orders = 0
	st.cancels = 0
	st.windowStart = now

	return Trigger{Code: code, Action: action, Message: msg}
}

func actionCode(action Action) string {
	switch action {
	case ActionHalt:
		return CodeStrategyHalted
	case ActionCancelOnly:
		return CodeCancelOnly
	default:
		return CodeStrategyPaused
	}
}
