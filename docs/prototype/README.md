# 产品原型（低保真）

打开：

```sh
open docs/prototype/index.html
```

这是一个单文件、可点击的原型，用来对齐用户流程，不连接真实后端。页面里的价格、订单号和指标都是示意值。

> 完整对照见原型第 6 个页签「计划书对齐」，以 `docs/project-plan.md` 为准。

## 本地运行真实系统

两个终端：

```sh
# 终端 A：后端（实时行情 + 风控 + 做市策略）
SNOWFLAKE_WORKER_ID=1 go run ./cmd/hft-server -config ./configs/config.demo.yaml

# 终端 B：前端
cd frontend && npm run dev
```

打开 `http://localhost:5173`。

- API：`http://localhost:8090`
- 指标：`http://localhost:9090/metrics`
- 行情：Binance 公共流，无需 API key
- 撮合：内部 paper venue

### 离线演示（无外网 / 交易所不可达）

行情源可切换为本地合成行情（随机游走），用于沙箱、CI 或交易所被地区限制时验证终端：

```sh
SNOWFLAKE_WORKER_ID=1 go run ./cmd/hft-server -config ./configs/config.offline.yaml
```

合成源只产生 K 线 / 盘口 / 逐笔 / BBO，不模拟真实成交对手盘；**不要**用于除本地 UI 验证以外的场景。

该配置同时设置了 `market.allow_memory_history: true`：没有 ClickHouse 时，K 线历史区间的数据从内存缓冲区读取（受 `store_kline_cap` 限制、重启即失），`GET /api/v1/meta` 会返回 `history_source: "memory"`，终端会标注 `history: memory`。

演示账号约定（见 `configs/config.demo.yaml`）：

| 账户 | 用途 |
| --- | --- |
| 1 | Web 下单面板的手工单 |
| 9 | `market_maker` 策略 |

分开账户后，持仓面板能同时看到“手工多头 + 策略空头”。

## 演示路径

### 交易员

1. 打开终端，确认右上角 WS 已连接，盘口与逐笔在刷新。
2. 下单面板填 Account `1`、Strategy `manual`、方向、价格、数量。
3. 价格偏离中间价超过 500 bps 会被拒绝，风控面板出现 `PRICE_BAND`。
4. 正常价格成交后，订单列表变为 `FILLED`，持仓/账户随之更新。
5. 对挂单点“撤单”；撤单会释放挂单占用并进入撤单率统计。
6. 观察风控面板与「风控中心」的事件。

### 研究员

1. 准备历史数据：JSONL（含 `kind: "book"`）或 ClickHouse `market.trade_ticks`。
2. 选择策略与参数（做市：`half_spread_bps`、`order_qty`、`inventory_limit`）。
3. 运行：

   ```sh
   GOCACHE=/tmp/go-build go run ./cmd/backtest -config ./configs/backtest.example.yaml
   ```

4. 查看 `out/backtest-report.json` / `.md`：净值、回撤、Sharpe、成交率、胜率、换手、敞口。
5. 调整参数与 `seed` 后重跑对比。

### 风控 / 运维

1. 打开 `/metrics`，关注 `order_arrival_total`、`match_latency_seconds`、`queue_backlog`。
2. 关注 `risk_decision_total`、`risk_events_total`、`strategy_state`。
3. 熔断触发后策略进入 `PAUSE`/`HALT`；当前人工复位需要后端接口（原型标注为待补）。
4. 历史事件：`GET /api/v1/risk/events?limit=50`（需要启用 Postgres 才会持久化）。

## 原型与真实接口对照

| 原型区块 | 真实实现 |
| --- | --- |
| 行情 / K 线 / 盘口 / 逐笔 | `GET /api/v1/market/{depth,trades,kline}`；WS `depth` / `trade` / `kline` |
| 下单 | `POST /api/v1/order`（`account_id`、`strategy`） |
| 订单 / 撤单 | `GET /api/v1/orders`；`POST /api/v1/order/cancel`、`/cancel/batch` |
| 持仓 / 账户 | `GET /api/v1/positions`、`GET /api/v1/account` |
| 风控面板 | WS `risk` 主题；`GET /api/v1/risk/events` |
| 策略状态 | `strategy.status` 主题；`GET /api/v1/strategies` |
| 回测 | `cmd/backtest` + `configs/backtest.example.yaml` |
| 系统健康 | `GET /metrics` |
| 成交记录 | `GET /api/v1/trades`（需启用 Postgres 才有数据） |
| WS 消息契约 | `/ws`：depth / trade / kline / order / risk（对照计划书四，部分待补） |
| 计划书全量对照 | 原型「计划书对齐」页签 |

## 原型暴露的缺口

1. 登录、权限与账户切换。
2. 策略实例管理（启动/停止、参数编辑、版本）。
3. 风控处置：已补齐（`POST /api/v1/risk/strategy`，reset / cancel_only）。
4. 回测产品化：`POST/GET /api/v1/backtests` 已落库并异步执行（需 Postgres）；Web UI 浏览与参数对比待补。
5. 多标的切换；`stat_arb` 目前只能回测。
6. 历史盘口数据；ClickHouse 回放目前只有逐笔。
7. 成交记录查询 API（`GET /api/v1/trades`）—— 已补齐，需启用 Postgres。
8. 订单列表过滤（账户 / 品种 / 状态 / 时间）—— 已补齐。
9. WS 契约已全部补齐：`market.tick`、`market.depth.delta`、`order.*`、`strategy.status`、`system.metric`。
10. 数据中台：行情逐笔 / 深度快照 / 多周期 K 线（1s/1m/5m/1h）已落库；剩回测任务落库与增量盘口。
11. 实时策略监控：已补齐（`GET /api/v1/strategies` 返回收益 / 回撤 / 成交率 / 撤单率 / 持仓 / 敞口）。
12. 策略沙盒隔离。
13. 部署与验收：灰度发布、审计、压测基线、故障演练。

## 停止本地进程

```sh
pkill -f 'cmd/hft-server'
pkill -f vite
```
