import { useEffect, useState } from 'react'
import {
  controlStrategy,
  fetchRiskEvents,
  fetchStrategyMetrics,
  type StrategyMetric,
} from '../api/http'
import { formatClock } from '../lib/format'
import { riskActionClass, riskEventKey } from '../lib/risk'
import { useStore } from '../store/createStore'
import {
  appendRiskEvents,
  execTickStore,
  riskEventStore,
  strategyStore,
} from '../store/terminal'

const SEED_LIMIT = 50

function pct(bps: number): string {
  return `${(bps / 100).toFixed(1)}%`
}

function num(value: string, digits: number): string {
  const n = Number(value)
  return Number.isFinite(n) ? n.toFixed(digits) : value
}

function stateClass(state: string): string {
  if (state === 'RUNNING') return 'running'
  if (state === 'PAUSED') return 'paused'
  return 'halted'
}

export function RiskPanel() {
  const { events } = useStore(riskEventStore)
  const live = useStore(strategyStore)
  const tick = useStore(execTickStore)
  const [rows, setRows] = useState<StrategyMetric[]>([])
  const [busy, setBusy] = useState<string | null>(null)

  // Seed with recent history once. The endpoint may still be under
  // construction, so a failure just leaves the empty state in place.
  useEffect(() => {
    let cancelled = false

    fetchRiskEvents(SEED_LIMIT)
      .then((seed) => {
        if (!cancelled) appendRiskEvents(seed)
      })
      .catch(() => {
        // No risk feed yet: the panel stays empty instead of surfacing noise.
      })

    return () => {
      cancelled = true
    }
  }, [])

  // Strategy metrics move on fills and cancels (execTick), and breaker state
  // changes arrive as risk events, so refetch on both.
  useEffect(() => {
    let cancelled = false

    fetchStrategyMetrics()
      .then((list) => {
        if (!cancelled) setRows(list)
      })
      .catch(() => {
        // Keep the last rows; the panel is informational.
      })

    return () => {
      cancelled = true
    }
  }, [tick, events.length])

  const liveState = new Map(
    live.map((item) => [`${item.account_id}:${item.strategy}`, item.state]),
  )

  async function reset(row: StrategyMetric): Promise<void> {
    const key = `${row.account_id}:${row.strategy}`
    setBusy(key)
    try {
      await controlStrategy({
        accountId: row.account_id,
        strategy: row.strategy,
        action: 'reset',
      })
      setRows(await fetchStrategyMetrics())
    } catch {
      // The next poll retries; leave the state as-is.
    } finally {
      setBusy(null)
    }
  }

  return (
    <section className="panel panel-risk">
      <div className="panel-head">
        <h2>Risk</h2>
        <span className="muted">{events.length}</span>
      </div>

      <div className="risk">
        {rows.length > 0 && (
          <div className="strategy-list">
            {rows.map((row) => {
              const key = `${row.account_id}:${row.strategy}`
              const state = liveState.get(key) ?? row.state
              const fillRate =
                row.orders > 0
                  ? `${Math.round((row.fills / row.orders) * 100)}%`
                  : '—'
              const pnl = Number(row.equity)

              return (
                <div className="strategy-row" key={key}>
                  <div className="strategy-row-head">
                    <span className="strategy-name">{row.strategy}</span>
                    <span className="muted">#{row.account_id}</span>
                    <span className={`state ${stateClass(state)}`}>{state}</span>
                    {state !== 'RUNNING' && (
                      <button
                        type="button"
                        className="strategy-reset"
                        onClick={() => void reset(row)}
                        disabled={busy === key}
                        title="人工确认：清除暂停/熔断状态"
                      >
                        {busy === key ? '…' : 'Reset'}
                      </button>
                    )}
                  </div>
                  <div className="strategy-metrics">
                    <span>
                      PnL
                      <b className={pnl >= 0 ? 'pnl-up' : 'pnl-down'}>
                        {num(row.equity, 2)}
                      </b>
                    </span>
                    <span>
                      DD<b>{pct(row.drawdown_bps)}</b>
                    </span>
                    <span>
                      Fill<b>{fillRate}</b>
                    </span>
                    <span>
                      Cancel<b>{pct(row.cancel_ratio_bps)}</b>
                    </span>
                    <span>
                      Pos<b>{num(row.position, 5)}</b>
                    </span>
                    <span>
                      Exp<b>{num(row.exposure, 2)}</b>
                    </span>
                  </div>
                </div>
              )
            })}
          </div>
        )}

        {events.length === 0 && <div className="empty">no risk events</div>}

        {events.length > 0 && (
          <div className="risk-body">
            {events.map((event, index) => (
              <div className="risk-row" key={`${riskEventKey(event)}#${index}`}>
                <span className="risk-time">{formatClock(event.ts)}</span>
                <div className="risk-main">
                  <div className="risk-line">
                    <span className="risk-symbol">{event.symbol || '—'}</span>
                    <span className="risk-strategy muted">
                      {event.strategy || 'default'}
                    </span>
                    <span className="risk-code">{event.code}</span>
                    <span className={`risk-badge ${riskActionClass(event.action)}`}>
                      {event.action}
                    </span>
                  </div>
                  {event.message && (
                    <p className="risk-message">{event.message}</p>
                  )}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </section>
  )
}
