# Trading System

低延迟交易系统骨架：Go 后端负责订单接入、风控、路由、Paper/交易所执行、执行回报、持久化与指标；React + TypeScript 前端提供交易终端。

当前主链路：

```text
HTTP / WS
  -> EventBus
  -> risk
  -> routing
  -> paper venue / Binance venue
  -> ExecReport
  -> WS / Postgres / ClickHouse
```

## 目录结构

```text
trading-system/
├── cmd/
│   ├── hft-server/              # 单体入口：HTTP/WS、pipeline、risk、app 组装
│   └── backtest/                # 回测 CLI
│
├── configs/
│   ├── config.example.yaml      # 服务主配置
│   ├── config.demo.yaml         # 演示配置
│   ├── config.risk-e2e.yaml     # 风控端到端配置
│   └── backtest.example.yaml    # 回测配置
│
├── deployments/
│   ├── docker-compose.yml       # Postgres / ClickHouse / Redis + migrate
│   ├── init/clickhouse/         # ClickHouse 初始化 DDL
│   └── k3s/                     # K3s 部署草案（单副本 order-service）
│
├── docs/
│   ├── architecture.md          # 分层与依赖规则（权威）
│   ├── phase3-terminal.md       # 交易终端阶段说明
│   ├── phase4-backtest-and-risk.md
│   ├── project-plan.md
│   └── prototype/
│
├── frontend/                    # React + TypeScript + Vite 交易终端
│   ├── src/
│   ├── index.html
│   └── package.json
│
├── internal/
│   ├── app/                     # composition root：配置、依赖组装、生命周期
│   │
│   ├── hft/                     # 交易核心域（只放核心，不放外部适配器）
│   │   ├── domain/              # 行情/订单领域模型与端口
│   │   ├── engine/              # 订单簿、撮合、数量解析、成交模型
│   │   ├── risk/                # 事前/事中风控、持仓账本、风控事件
│   │   └── infra/
│   │       ├── memstore/        # 行情快照读模型
│   │       └── orders/          # 订单读模型
│   │
│   ├── execution/               # Venue 抽象 + PaperVenue
│   ├── routing/                 # symbol -> venue 路由
│   ├── pipeline/                # EventBus、OutboundWorker、执行回报分发
│   │
│   ├── strategy/                # 策略接口、runner、示例策略
│   ├── backtest/                # 回放、模拟撮合、绩效分析
│   ├── live/                    # 实盘策略运行编排
│   │
│   ├── gateway/
│   │   └── binance/
│   │       ├── market/          # 行情 WS、解码、重连
│   │       └── execution/       # 交易 REST、签名、user data stream
│   │
│   ├── transport/
│   │   ├── http/                # 下单/撤单/查询/行情 REST API
│   │   ├── ws/                  # /ws 实时行情与执行回报推送
│   │   └── wire/                # int64 最小单位 -> 十进制 wire 编码
│   │
│   ├── storage/
│   │   ├── postgres/            # orders/trades/exec_events/positions/risk_events
│   │   └── clickhouse/          # trade ticks writer/reader
│   │
│   ├── observability/           # Prometheus metrics 与采集接口
│   └── infrastructure/
│       └── datastructures/      # skiplist 等通用数据结构
│
├── migrations/
│   └── postgres/                # 000001 / 000003 / 000004 / 000005
│
├── pkg/
│   ├── idgen/                   # Snowflake ID
│   └── ringbuffer/              # SPSC ringbuffer
│
├── scripts/
│   └── dev/                     # e2e、WS probe、feedcheck
│
├── go.mod
├── go.sum
└── README.md
```

## 分层规则

- `internal/hft` 是**交易核心域**：引擎、风控、订单读模型、行情领域模型。
- `internal/execution`、`internal/routing`、`internal/pipeline` 是核心链路的应用/端口层。
- `internal/gateway` 是交易所适配器；`internal/storage` 是持久化适配器；`internal/transport` 是协议适配器。
- `internal/app` 是唯一 composition root，负责配置、依赖注入和生命周期。
- 依赖只能从外向内：适配器可以依赖核心域，核心域不得依赖 `app`、`transport`、`storage`、`gateway`。

更完整的依赖规则见 [`docs/architecture.md`](docs/architecture.md)。

## 运行入口

| 入口 | 说明 |
|---|---|
| `cmd/hft-server` | 主服务：HTTP/WS、撮合、风控、行情、执行网关、持久化 |
| `cmd/backtest` | 回测命令行 |
| `frontend/` | Web 交易终端 |
| `scripts/dev/` | 本地 e2e、WS、行情连通性验证脚本 |

## 基础验证

```bash
GOCACHE=/tmp/go-build go test ./...
GOCACHE=/tmp/go-build go test -race ./...
GOCACHE=/tmp/go-build go vet ./...
GOCACHE=/tmp/go-build go build ./...
```
