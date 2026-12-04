import type {
  ApiError,
  OrderRow,
  OrdersResponse,
  RiskEvent,
  SubmitOrderRequest,
  SubmitOrderResponse,
} from './envelope'

/** Instrument metadata served by GET /api/v1/meta. */
export interface MetaResponse {
  symbol: string
  price_precision: number
  quantity_precision: number
  /** Whether durable kline history (ClickHouse) is queryable. */
  history_enabled: boolean
  /** "clickhouse", "memory" (volatile demo fallback), or absent. */
  history_source?: string
}

export interface PositionRow {
  account_id: number
  symbol: string
  qty: string
  avg_cost: string
  mark: string
  realized: string
  unrealized: string
}

export interface PositionsResponse {
  enabled: boolean
  positions: PositionRow[]
}

export interface AccountSummary {
  account_id: number
  enabled: boolean
  realized: string
  unrealized: string
  equity: string
  open_positions: number
  closed_trades: number
  wins: number
}

/** Recent risk decisions used to seed the risk panel. */
export interface RiskEventsResponse {
  events: RiskEvent[]
}

/** Read instrument metadata before opening the WebSocket. */
export async function fetchMeta(): Promise<MetaResponse> {
  const res = await fetch('/api/v1/meta')
  if (!res.ok) throw new Error(await readError(res))
  return (await res.json()) as MetaResponse
}

export async function fetchPositions(accountId = 0): Promise<PositionsResponse> {
  const res = await fetch(`/api/v1/positions?account_id=${accountId}`)
  if (!res.ok) throw new Error(await readError(res))
  return (await res.json()) as PositionsResponse
}

export async function fetchAccount(accountId = 0): Promise<AccountSummary> {
  const res = await fetch(`/api/v1/account?account_id=${accountId}`)
  if (!res.ok) throw new Error(await readError(res))
  return (await res.json()) as AccountSummary
}

/** One row of GET /api/v1/strategies. Decimal fields are strings; rates are bps. */
export interface StrategyMetric {
  account_id: number
  strategy: string
  state: string
  message?: string
  equity: string
  peak_equity: string
  drawdown_bps: number
  realized: string
  unrealized: string
  position: string
  exposure: string
  orders: number
  fills: number
  cancels: number
  open_orders: number
  cancel_ratio_bps: number
}

interface StrategyMetricsResponse {
  strategies: StrategyMetric[]
}

/** Per-strategy monitor rows: PnL, drawdown, rates, position and exposure. */
export async function fetchStrategyMetrics(): Promise<StrategyMetric[]> {
  const res = await fetch('/api/v1/strategies')
  if (!res.ok) throw new Error(await readError(res))
  const body = (await res.json()) as StrategyMetricsResponse
  return body.strategies ?? []
}

/** Operator override: clear a pause/halt or set cancel-only (人工确认 / 只撤不下). */
export async function controlStrategy(input: {
  accountId: number
  strategy: string
  action: 'reset' | 'cancel_only'
  message?: string
}): Promise<void> {
  const res = await fetch('/api/v1/risk/strategy', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      account_id: input.accountId,
      strategy: input.strategy,
      action: input.action,
      message: input.message ?? '',
    }),
  })
  if (!res.ok) throw new Error(await readError(res))
}

/** Result of one order inside a batch cancel. */
export interface BatchCanceledOrder {
  order_id: string
  filled: number
}

/** Per-order failure; the batch itself still answered 200. */
export interface BatchCancelFailedOrder {
  order_id: string
  error: string
}

export interface BatchCancelResponse {
  canceled: BatchCanceledOrder[]
  failed: BatchCancelFailedOrder[]
}

/** Cancel a resting order. */
export async function cancelOrder(orderId: string, reason = 'user'): Promise<void> {
  const res = await fetch('/api/v1/order/cancel', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ order_id: orderId, reason }),
  })
  if (!res.ok) throw new Error(await readError(res))
}

/**
 * Cancel several orders at once. Partial success is a 200: inspect `failed`
 * rather than assuming every order in the batch was canceled.
 */
export async function cancelOrders(
  orderIds: string[],
  reason = 'batch',
): Promise<BatchCancelResponse> {
  const res = await fetch('/api/v1/order/cancel/batch', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ order_ids: orderIds, reason }),
  })
  if (!res.ok) throw new Error(await readError(res))

  const body = (await res.json()) as Partial<BatchCancelResponse>
  return { canceled: body.canceled ?? [], failed: body.failed ?? [] }
}

/**
 * Read recent risk decisions. The endpoint may not exist while the backend is
 * under construction, so callers must treat failures as "no history yet".
 */
export async function fetchRiskEvents(limit = 50): Promise<RiskEvent[]> {
  const res = await fetch(`/api/v1/risk/events?limit=${limit}`)
  if (!res.ok) throw new Error(await readError(res))

  const body = (await res.json()) as RiskEventsResponse
  return body.events ?? []
}

/** Read the recent order page used to seed the order panel. */
export async function fetchOrders(limit = 100): Promise<OrderRow[]> {
  const res = await fetch(`/api/v1/orders?limit=${limit}`)
  if (!res.ok) throw new Error(await readError(res))

  const body = (await res.json()) as OrdersResponse
  return body.orders ?? []
}

/** Submit an order. Price must already be integer ticks. */
export async function submitOrder(
  req: SubmitOrderRequest,
): Promise<SubmitOrderResponse> {
  const res = await fetch('/api/v1/order', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
  })
  if (!res.ok) throw new Error(await readError(res))

  return (await res.json()) as SubmitOrderResponse
}

async function readError(res: Response): Promise<string> {
  try {
    const body = (await res.json()) as ApiError
    return body.message || `HTTP ${res.status}`
  } catch {
    return `HTTP ${res.status}`
  }
}
