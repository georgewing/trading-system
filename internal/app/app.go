package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
	"trading-system/pkg/idgen"

	"trading-system/internal/execution"
	binanceexec "trading-system/internal/gateway/binance/execution"
	binance "trading-system/internal/gateway/binance/market"
	"trading-system/internal/gateway/synthetic"
	"trading-system/internal/hft/domain"
	"trading-system/internal/hft/engine"
	"trading-system/internal/hft/infra/memstore"
	"trading-system/internal/hft/infra/orders"
	"trading-system/internal/hft/risk"
	"trading-system/internal/live"
	"trading-system/internal/observability"
	"trading-system/internal/pipeline"
	"trading-system/internal/routing"
	tradinghttp "trading-system/internal/transport/http"
	"trading-system/internal/transport/ws"
)

func Run(ctx context.Context, cfg *Config) error {
	v := os.Getenv("SNOWFLAKE_WORKER_ID")
	if v == "" {
		return errors.New("SNOWFLAKE_WORKER_ID is required")
	}
	workerID, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return err
	}
	if err := idgen.Init(workerID); err != nil {
		return err
	}

	if cfg.Matcher.Symbol == "" {
		return errors.New("matcher.symbol is required")
	}
	priceScale, err := pow10(cfg.Matcher.PricePrecision)
	if err != nil {
		return err
	}
	quantityScale, err := pow10(cfg.Matcher.QuantityPrecision)
	if err != nil {
		return err
	}

	metrics, err := observability.NewPrometheusMetrics(observability.DefaultPrometheusConfig())
	if err != nil {
		return err
	}

	apiLn, metricsLn, err := listenServers(cfg)
	if err != nil {
		return err
	}

	plane, err := newMarketPlane(cfg, priceScale, quantityScale)
	if err != nil {
		_ = apiLn.Close()
		_ = metricsLn.Close()
		return err
	}

	ob := engine.NewOrderBook(cfg.Matcher.Symbol, priceScale, quantityScale)
	matcher := engine.NewMatcher(ob)

	paper := execution.NewPaperVenue("paper", matcher)
	venues := map[string]execution.Venue{"paper": paper}

	var binanceVenue *binanceexec.Venue
	if cfg.Execution.Binance.Enabled {
		if cfg.Execution.Binance.AccountID == 0 {
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return errors.New("execution.binance.account_id is required when enabled")
		}
		venue, err := binanceexec.New(binanceexec.Config{
			BaseURL:       cfg.Execution.Binance.BaseURL,
			WSURL:         cfg.Execution.Binance.WSURL,
			APIKey:        os.Getenv("BINANCE_API_KEY"),
			APISecret:     os.Getenv("BINANCE_API_SECRET"),
			AccountID:     cfg.Execution.Binance.AccountID,
			RecvWindow:    time.Duration(cfg.Execution.Binance.RecvWindowSeconds) * time.Second,
			PriceScale:    priceScale,
			QuantityScale: quantityScale,
			ReconnectMin:  time.Duration(cfg.Execution.Binance.ReconnectMinSeconds) * time.Second,
			ReconnectMax:  time.Duration(cfg.Execution.Binance.ReconnectMaxSeconds) * time.Second,
			Metrics:       metrics,
		})
		if err != nil {
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("binance execution venue: %w", err)
		}

		syncCtx, syncCancel := context.WithTimeout(ctx, 5*time.Second)
		err = venue.SyncClock(syncCtx)
		syncCancel()
		if err != nil {
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("binance execution clock sync: %w", err)
		}

		binanceVenue = venue
		venues[venue.Name()] = &ackOnlyVenue{Venue: venue, quantityScale: quantityScale}
		log.Printf("binance execution venue enabled: base=%s ws=%s account=%d",
			cfg.Execution.Binance.BaseURL, cfg.Execution.Binance.WSURL, cfg.Execution.Binance.AccountID)
	}

	defaultVenue := cfg.Routing.DefaultVenue
	if defaultVenue == "" {
		defaultVenue = "paper"
	}
	router, err := routing.NewRouter(defaultVenue, venues, cfg.Routing.SymbolVenues)
	if err != nil {
		_ = apiLn.Close()
		_ = metricsLn.Close()
		return err
	}

	persistenceEnabled := cfg.Storage.PostgresEnabled || cfg.Storage.ClickHouseEnabled

	busCfg := pipeline.EventBusConfig{
		InboundCapacity:  cfg.Pipeline.InboundCapacity,
		OutboundCapacity: cfg.Pipeline.OutboundCapacity,
	}
	if persistenceEnabled {
		busCfg.ReportEnqueueTimeout = 50 * time.Millisecond
	}
	bus := pipeline.NewEventBusWithConfig(matcher, busCfg)
	bus.SetMetrics(metrics)
	bus.SetVenueResolver(router)

	extraSinks, pgWriter, chWriter, err := newPersistenceSinks(ctx, cfg)
	if err != nil {
		_ = apiLn.Close()
		_ = metricsLn.Close()
		return err
	}

	// The history route is always registered. Without a durable store it answers
	// 503 unless the in-memory demo fallback is explicitly enabled.
	var klineHistory tradinghttp.KlineHistoryReader
	historySource := ""
	if cfg.Storage.ClickHouseEnabled {
		chReader, err := newCHKlineReader(cfg)
		if err != nil {
			closePGWriter(pgWriter)
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("clickhouse kline reader: %w", err)
		}
		klineHistory = chReader
		historySource = "clickhouse"
	}
	if klineHistory == nil && cfg.Market.AllowMemoryHistory {
		if snap := plane.snapshotter(); snap != nil {
			klineHistory = memKlineHistory{snap: snap}
			historySource = "memory"
			log.Printf("kline history: in-memory fallback enabled (volatile, capped at store_kline_cap)")
		}
	}

	// The position ledger exists even when risk checks are disabled, so the
	// portfolio endpoints always have a consistent (empty) answer instead of
	// disappearing from the API surface.
	positions := risk.NewPositions()
	if cfg.Risk.Enabled && pgWriter != nil {
		loadCtx, loadCancel := context.WithTimeout(ctx, 5*time.Second)
		err := restorePositions(loadCtx, pgWriter, positions)
		loadCancel()
		if err != nil {
			closePGWriter(pgWriter)
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("restore positions: %w", err)
		}
		log.Printf("positions restored from postgres")
	}

	var riskHub *ws.RiskHub
	var riskSink *risk.AsyncSink
	var riskEngine *risk.Engine
	if cfg.Risk.Enabled {
		maxOrderQty, err := scaleBy(cfg.Risk.MaxOrderQty, quantityScale)
		if err != nil {
			closePGWriter(pgWriter)
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("risk.max_order_qty: %w", err)
		}
		maxPosition, err := scaleBy(cfg.Risk.MaxPosition, quantityScale)
		if err != nil {
			closePGWriter(pgWriter)
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("risk.max_position: %w", err)
		}
		maxDailyLoss, err := scaleNotional(cfg.Risk.Intraday.MaxDailyLoss, priceScale, quantityScale)
		if err != nil {
			closePGWriter(pgWriter)
			_ = apiLn.Close()
			_ = metricsLn.Close()
			return fmt.Errorf("risk.intraday.max_daily_loss: %w", err)
		}

		riskHub = ws.NewRiskHub(cfg.WebSocket.BufferSize, 100)
		riskSinks := risk.MultiSink{risk.NewLogSink(), riskHub}
		if pgWriter != nil {
			riskSinks = append(riskSinks, newPGRiskSink(pgWriter))
		}
		riskSink = risk.NewAsyncSink(riskSinks, 1024, metrics)

		intraday := cfg.Risk.Intraday
		riskEngine = risk.NewEngine(risk.EngineConfig{
			PreTrade: risk.Config{
				SymbolWhitelist:    cfg.Risk.SymbolWhitelist,
				MaxOrderQty:        maxOrderQty,
				MaxNotional:        cfg.Risk.MaxNotional,
				PriceBandBps:       cfg.Risk.PriceBandBps,
				MaxOrdersPerWindow: cfg.Risk.MaxOrdersPerWindow,
				Window:             time.Duration(cfg.Risk.WindowSeconds) * time.Second,
				MaxPosition:        maxPosition,
				MaxLeverageBps:     cfg.Risk.MaxLeverageBps,
				MaxImpactBps:       cfg.Risk.MaxImpactBps,
				AllowedAccounts:    cfg.Risk.AllowedAccounts,
			},
			Intraday: risk.IntradayConfig{
				MaxCancelRatioBps:       intraday.MaxCancelRatioBps,
				CancelWindow:            time.Duration(intraday.CancelWindowSeconds) * time.Second,
				MinCancelSamples:        intraday.MinCancelSamples,
				MaxOpenOrders:           intraday.MaxOpenOrders,
				MaxDailyLoss:            maxDailyLoss,
				MaxDrawdownBps:          intraday.MaxDrawdownBps,
				Cooldown:                time.Duration(intraday.CooldownSeconds) * time.Second,
				ResumeAuto:              intraday.ResumeAuto,
				MaxFillDeviationBps:     intraday.MaxFillDeviationBps,
				ThrottleOrdersPerWindow: intraday.ThrottleOrdersPerWindow,
				ThrottleWindow:          time.Duration(intraday.ThrottleWindowSeconds) * time.Second,
			},
		}, positions,
			risk.WithReferencePrice(referencePrice(plane.snapshotter())),
			risk.WithDepth(referenceDepth(plane.snapshotter(), cfg.Market.DepthLevels)),
			risk.WithInitialEquity(cfg.Risk.InitialEquity),
			risk.WithEvents(riskSink),
			risk.WithMetrics(metrics),
		)
		bus.SetRiskGuard(riskEngine, quantityScale)
		bus.SetRiskPriceScale(priceScale)
		bus.SetRiskObserver(riskEngine)
		log.Printf("risk enabled: whitelist=%d max_order_qty_lots=%d max_notional_quote=%d price_band_bps=%d max_orders_per_window=%d window=%ds max_position_lots=%d max_leverage_bps=%d max_impact_bps=%d initial_equity=%d",
			len(cfg.Risk.SymbolWhitelist), maxOrderQty, cfg.Risk.MaxNotional, cfg.Risk.PriceBandBps,
			cfg.Risk.MaxOrdersPerWindow, cfg.Risk.WindowSeconds, maxPosition,
			cfg.Risk.MaxLeverageBps, cfg.Risk.MaxImpactBps, cfg.Risk.InitialEquity)
		log.Printf("intraday risk: cancel_ratio_bps=%d cancel_window=%ds min_samples=%d max_open_orders=%d max_daily_loss=%d max_drawdown_bps=%d cooldown=%ds resume_auto=%v",
			intraday.MaxCancelRatioBps, intraday.CancelWindowSeconds, intraday.MinCancelSamples,
			intraday.MaxOpenOrders, intraday.MaxDailyLoss, intraday.MaxDrawdownBps,
			intraday.CooldownSeconds, intraday.ResumeAuto)
	}

	pipelineCtx, pipelineCancel := context.WithCancel(context.Background())

	if cfg.Risk.Enabled && pgWriter != nil {
		go positionSnapshotLoop(pipelineCtx, pgWriter, positions,
			time.Duration(cfg.Storage.PositionSnapshotSeconds)*time.Second)
	}

	if plane.source != nil {
		if chWriter != nil {
			if stop, err := startMarketSink(pipelineCtx, plane.fanout, chWriter, metrics); err != nil {
				log.Printf("market store disabled: %v", err)
			} else {
				defer stop()
			}
		}

		emit := func(ev domain.Event) {
			plane.cache.Apply(ev)
			plane.fanout.Publish(ev)

			stream := ev.Kind.String()
			metrics.IncFeedMessage(stream)
			if ev.TS > 0 {
				lag := time.Since(time.UnixMilli(ev.TS))
				if lag < 0 {
					lag = 0
				}
				metrics.SetFeedLag(stream, lag)
			}
		}

		go func() {
			if err := plane.source.Run(pipelineCtx, plane.symbols, emit); err != nil && pipelineCtx.Err() == nil {
				log.Printf("market feed stopped: %v", err)
			}
		}()
		go reportFeedCounters(pipelineCtx, plane, metrics)

		log.Printf("market feed started: provider=%s symbols=%v depth=%d@%s kline=%q",
			cfg.Market.Provider, plane.symbols, cfg.Market.DepthLevels, cfg.Market.DepthSpeed, cfg.Market.KlineInterval)
	}

	bus.Start(pipelineCtx)

	book := orders.NewBook(10000)

	liveRunner, err := startLiveStrategy(pipelineCtx, cfg, live.Deps{
		Bus:               bus,
		Matcher:           matcher,
		Positions:         positions,
		Stream:            plane.stream(),
		Snapshot:          plane.snapshotter(),
		Metrics:           metrics,
		QuantityPrecision: cfg.Matcher.QuantityPrecision,
		OnOrder:           book.AddOrder,
	})
	if err != nil {
		pipelineCancel()
		bus.StopAccepting()
		if riskSink != nil {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
			_ = riskSink.Close(closeCtx)
			closeCancel()
		}
		closePGWriter(pgWriter)
		_ = apiLn.Close()
		_ = metricsLn.Close()
		return err
	}

	externalCtx, externalCancel := context.WithCancel(context.Background())

	var externalWG sync.WaitGroup
	if binanceVenue != nil {
		reports := make(chan engine.ExecReport, 1024)
		externalWG.Add(2)
		go func() {
			defer externalWG.Done()
			if err := binanceVenue.RunUserStream(externalCtx, reports); err != nil && externalCtx.Err() == nil {
				log.Printf("binance user stream stopped: %v", err)
			}
		}()
		go func() {
			defer externalWG.Done()
			for {
				select {
				case <-externalCtx.Done():
					return
				case report, ok := <-reports:
					if !ok {
						return
					}
					if rec, ok := book.Get(report.OrderID); ok && rec.ClientOrderID != "" {
						report.ClientOrderID = rec.ClientOrderID
					}
					if err := bus.PublishReport(pipelineCtx, report); err != nil {
						log.Printf("publish external report failed: orderID=%d err=%v", report.OrderID, err)
					}
				}
			}
		}()
	}

	wsHub := ws.NewHub(cfg.WebSocket.BufferSize)
	wsHub.SetMetrics(metrics)

	workerCfg := pipeline.DefaultOutboundWorkerConfig()
	if persistenceEnabled {
		workerCfg.DispatchTimeout = 50 * time.Millisecond
		workerCfg.SinkQueueSize = 16384
	}
	sinks := []pipeline.ExecReportSink{
		pipeline.NewWSSink(wsHub),
		pipeline.NewStorageSink(book),
	}
	sinks = append(sinks, extraSinks...)
	worker := pipeline.NewOutboundWorker(
		bus.Outbound(),
		workerCfg,
		&pipeline.LogDeadLetter{},
		sinks...,
	)
	worker.SetMetrics(metrics)
	worker.Start(pipelineCtx)

	metricsMux := http.NewServeMux()
	metricsMux.Handle("/metrics", metrics.Handler())
	metricsSrv := &http.Server{
		Addr:              cfg.Server.MetricsAddr,
		Handler:           metricsMux,
		ReadHeaderTimeout: 3 * time.Second,
	}

	apiMux := http.NewServeMux()
	apiMux.Handle("/api/v1/order", tradinghttp.MakeMatchEndpoint(
		bus,
		cfg.Matcher.Symbol,
		tradinghttp.WithOrderObserver(book.AddOrder),
	))
	apiMux.Handle("/api/v1/orders", tradinghttp.MakeOrdersEndpoint(book))
	apiMux.Handle("/api/v1/orders/", tradinghttp.MakeOrdersEndpoint(book))
	apiMux.Handle("/api/v1/trades", tradinghttp.MakeTradeListEndpoint(
		tradeLister(pgWriter, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision),
	))
	apiMux.Handle("/api/v1/meta", tradinghttp.MakeMetaEndpoint(
		cfg.Matcher.Symbol, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
		klineHistory != nil, historySource,
	))
	apiMux.Handle("/api/v1/positions", tradinghttp.MakePositionsEndpoint(
		positions, cfg.Risk.Enabled, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
	))
	apiMux.Handle("/api/v1/account", tradinghttp.MakeAccountEndpoint(
		positions, cfg.Risk.Enabled, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
	))
	apiMux.Handle("/api/v1/order/cancel", tradinghttp.MakeCancelEndpoint(bus))
	apiMux.Handle("/api/v1/order/cancel/batch", tradinghttp.MakeBatchCancelEndpoint(bus))
	apiMux.Handle("/api/v1/risk/events", tradinghttp.MakeRiskEventsEndpoint(riskEventLister(pgWriter)))
	apiMux.Handle("/api/v1/strategies", tradinghttp.MakeStrategyMetricsEndpoint(
		strategyMetricsReader(riskEngine, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision),
	))
	var riskController tradinghttp.StrategyController
	if riskEngine != nil {
		riskController = riskEngine
	}
	apiMux.Handle("/api/v1/risk/strategy", tradinghttp.MakeRiskControlEndpoint(riskController))

	var backtestSvc tradinghttp.BacktestService
	if pgWriter != nil {
		backtestSvc = newBacktestJobs(pipelineCtx, pgWriter, cfg.Backtest.DataDir)
	}
	apiMux.Handle("/api/v1/backtests", tradinghttp.MakeBacktestsEndpoint(backtestSvc))
	apiMux.Handle("/api/v1/backtests/", tradinghttp.MakeBacktestsEndpoint(backtestSvc))

	snapshotter := plane.snapshotter()
	apiMux.Handle("/api/v1/market/depth", tradinghttp.MakeDepthEndpoint(
		snapshotter, cfg.Matcher.Symbol, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
	))
	apiMux.Handle("/api/v1/market/trades", tradinghttp.MakeTradesEndpoint(
		snapshotter, cfg.Matcher.Symbol, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
	))
	apiMux.Handle("/api/v1/market/kline", tradinghttp.MakeKlineEndpoint(
		snapshotter, cfg.Matcher.Symbol, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
	))
	apiMux.Handle("/api/v1/market/kline/history", tradinghttp.MakeKlineHistoryEndpoint(
		klineHistory, cfg.Matcher.Symbol, cfg.Matcher.PricePrecision, cfg.Matcher.QuantityPrecision,
	))

	wsServer := ws.NewServer(plane.stream(), snapshotter, wsHub, ws.ServerConfig{
		Symbol:            cfg.Matcher.Symbol,
		PricePrecision:    cfg.Matcher.PricePrecision,
		QuantityPrecision: cfg.Matcher.QuantityPrecision,
	})
	wsServer.SetMetrics(metrics)
	if riskHub != nil {
		wsServer.SetRiskFeed(riskHub)
	}
	wsServer.SetSystemFeed(busSystemFeed{bus: bus})
	apiMux.Handle("/ws", wsServer)

	apiSrv := &http.Server{
		Addr:              cfg.Server.APIAddr,
		Handler:           apiMux,
		ReadHeaderTimeout: 3 * time.Second,
	}

	log.Println("pipeline started: inbound matcher + outbound worker (ws/storage)")

	runErr := serveServers(ctx, apiSrv, metricsSrv, apiLn, metricsLn)

	if liveRunner != nil {
		liveRunner.Stop()
	}

	bus.StopAccepting()

	drainCtx, drainCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := bus.Drain(drainCtx); err != nil {
		log.Printf("eventbus drain failed: %v", err)
	}
	drainCancel()

	externalCancel()
	externalDone := make(chan struct{})
	go func() {
		externalWG.Wait()
		close(externalDone)
	}()
	select {
	case <-externalDone:
	case <-time.After(2 * time.Second):
		log.Printf("external execution stream did not stop before timeout")
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := worker.Stop(stopCtx); err != nil {
		log.Printf("outbound worker drain failed: %v", err)
	}
	stopCancel()

	pipelineCancel()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	if err := worker.Wait(waitCtx); err != nil {
		log.Printf("outbound worker wait failed: %v", err)
	}
	waitCancel()

	if cfg.Risk.Enabled && pgWriter != nil {
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := persistPositions(saveCtx, pgWriter, positions); err != nil {
			log.Printf("persist positions failed: %v", err)
		}
		saveCancel()
	}

	if pgWriter != nil {
		if err := pgWriter.Close(); err != nil {
			log.Printf("postgres writer close failed: %v", err)
		}
	}

	if riskSink != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := riskSink.Close(closeCtx); err != nil {
			log.Printf("risk sink close failed: %v", err)
		}
		closeCancel()
	}

	log.Printf("pipeline stopped: tracked orders=%d", book.Len())
	return runErr
}

// marketPlane groups the market-data adapters. A zero-value plane (market
// disabled) is valid: both accessors return nil and the transports degrade to
// "market data unavailable" instead of failing startup.
type marketPlane struct {
	fanout  *domain.MemFanout
	cache   *memstore.Market
	symbols []string
	source  marketSource
}

// marketSource is the market-data port the plane runs. Both the Binance source
// and the offline synthetic source satisfy it.
type marketSource interface {
	Run(ctx context.Context, symbols []string, emit domain.Emitter) error
	Reconnects() uint64
}

func (p *marketPlane) stream() domain.Fanout {
	if p == nil || p.fanout == nil {
		return nil
	}
	return p.fanout
}

func (p *marketPlane) snapshotter() domain.Snapshotter {
	if p == nil || p.cache == nil {
		return nil
	}
	return p.cache
}

// newMarketPlane wires the market-data ports: a Binance source feeding both the
// snapshot cache and the fan-out.
func newMarketPlane(cfg *Config, priceScale, qtyScale int64) (*marketPlane, error) {
	if !cfg.Market.Enabled {
		return &marketPlane{}, nil
	}

	provider := cfg.Market.Provider
	if provider == "" {
		provider = "binance"
	}

	symbol := cfg.Market.Symbol
	if symbol == "" {
		symbol = cfg.Matcher.Symbol
	}

	source, err := newMarketSource(cfg, provider, symbol, priceScale, qtyScale)
	if err != nil {
		return nil, err
	}

	return &marketPlane{
		fanout: domain.NewMemFanout(cfg.WebSocket.BufferSize),
		cache: memstore.New(memstore.Config{
			TradeCap: cfg.Market.StoreTradeCap,
			KlineCap: cfg.Market.StoreKlineCap,
		}),
		symbols: []string{symbol},
		source:  source,
	}, nil
}

// newMarketSource builds the configured market-data source. "synthetic" is an
// offline demo feed; it is never the default.
func newMarketSource(cfg *Config, provider, symbol string, priceScale, qtyScale int64) (marketSource, error) {
	switch provider {
	case "synthetic":
		return synthetic.New(synthetic.Config{
			Symbol:      symbol,
			Interval:    cfg.Market.KlineInterval,
			StartPrice:  cfg.Market.SyntheticStartPrice,
			TickMillis:  cfg.Market.SyntheticTickMillis,
			DepthLevels: cfg.Market.DepthLevels,
			Seed:        cfg.Market.SyntheticSeed,
		})

	case "binance":
		dialer, err := binance.NewWebsocketDialer(binance.StreamConfig{
			BaseURL:       cfg.Market.WSURL,
			DepthLevels:   cfg.Market.DepthLevels,
			DepthSpeed:    cfg.Market.DepthSpeed,
			KlineInterval: cfg.Market.KlineInterval,
		})
		if err != nil {
			return nil, err
		}

		backoff := binance.Backoff{Base: time.Second, Max: 30 * time.Second}
		if cfg.Market.ReconnectMinSeconds > 0 {
			backoff.Base = time.Duration(cfg.Market.ReconnectMinSeconds) * time.Second
		}
		if cfg.Market.ReconnectMaxSeconds > 0 {
			backoff.Max = time.Duration(cfg.Market.ReconnectMaxSeconds) * time.Second
		}

		return binance.NewSource(binance.SourceConfig{
			Decoder: binance.Decoder{
				PriceScale: priceScale,
				QtyScale:   qtyScale,
				Symbol:     symbol,
			},
			Dial:    dialer,
			Backoff: backoff,
		})

	default:
		return nil, fmt.Errorf("unsupported market provider %q", provider)
	}
}

// reportFeedCounters mirrors the source's internal counters into Prometheus.
// The counters are cumulative, so only the delta since the last tick is added.
func reportFeedCounters(ctx context.Context, plane *marketPlane, met *observability.PrometheusMetrics) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	var reconnects, drops uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n := plane.source.Reconnects(); n > reconnects {
				met.AddFeedReconnect("binance", n-reconnects)
				reconnects = n
			}
			if n := plane.fanout.Dropped(); n > drops {
				met.AddFeedDrop("fanout", n-drops)
				drops = n
			}
		}
	}
}

// referencePrice builds the mid-price provider used by the price-band check. It
// prefers the live market book and falls back to "no reference" (0) when data
// is unavailable, which disables the check instead of rejecting every order.
// Depth levels are already integers in the instrument's minimal unit, so no
// string parsing or float conversion is involved.
func referencePrice(snap domain.Snapshotter) func(string) int64 {
	if snap == nil {
		return nil
	}
	return func(symbol string) int64 {
		depth, ok := snap.Depth(symbol)
		if !ok || len(depth.Bids) == 0 || len(depth.Asks) == 0 {
			return 0
		}
		bid := depth.Bids[0].Price
		ask := depth.Asks[0].Price
		if bid <= 0 || ask <= 0 || ask < bid {
			return 0
		}
		return bid + (ask-bid)/2
	}
}

// referenceDepth builds the opposing-depth provider used by the market impact
// check. It sums resting quantity over the top levels on each side of the book.
func referenceDepth(snap domain.Snapshotter, levels int) func(string) (int64, int64, bool) {
	if snap == nil {
		return nil
	}
	if levels <= 0 {
		levels = 5
	}
	return func(symbol string) (int64, int64, bool) {
		depth, ok := snap.Depth(symbol)
		if !ok || len(depth.Bids) == 0 || len(depth.Asks) == 0 {
			return 0, 0, false
		}
		return sumLevels(depth.Bids, levels), sumLevels(depth.Asks, levels), true
	}
}

// sumLevels adds quantities over at most n levels, saturating on overflow.
func sumLevels(levels []domain.Level, n int) int64 {
	var sum int64
	for i := 0; i < len(levels) && i < n; i++ {
		q := levels[i].Qty
		if q <= 0 {
			continue
		}
		if sum > math.MaxInt64-q {
			return math.MaxInt64
		}
		sum += q
	}
	return sum
}

func pow10(exp int) (int64, error) {
	if exp < 0 || exp > 18 {
		return 0, fmt.Errorf("invalid precision exponent %d", exp)
	}
	v := int64(1)
	for i := 0; i < exp; i++ {
		if v > math.MaxInt64/10 {
			return 0, fmt.Errorf("precision exponent %d overflows", exp)
		}
		v *= 10
	}
	return v, nil
}

// scaleBy converts a human-readable limit into engine integer units. A zero or
// negative limit is passed through so the risk config stays disabled.
func scaleBy(v, scale int64) (int64, error) {
	if v <= 0 {
		return v, nil
	}
	if scale <= 0 {
		return 0, fmt.Errorf("scale must be positive")
	}
	if v > math.MaxInt64/scale {
		return 0, fmt.Errorf("value %d overflows with scale %d", v, scale)
	}
	return v * scale, nil
}

func scaleNotional(v, priceScale, quantityScale int64) (int64, error) {
	if v <= 0 {
		return v, nil
	}
	if priceScale <= 0 || quantityScale <= 0 {
		return 0, fmt.Errorf("scales must be positive")
	}
	if v > math.MaxInt64/priceScale {
		return 0, fmt.Errorf("value %d overflows with price scale %d", v, priceScale)
	}
	v *= priceScale
	if v > math.MaxInt64/quantityScale {
		return 0, fmt.Errorf("value %d overflows with quantity scale %d", v, quantityScale)
	}
	return v * quantityScale, nil
}

// listenServers binds both HTTP listeners before any serving starts. This makes
// bind failures synchronous and prevents a half-started process.
func listenServers(cfg *Config) (net.Listener, net.Listener, error) {
	apiLn, err := net.Listen("tcp", cfg.Server.APIAddr)
	if err != nil {
		return nil, nil, fmt.Errorf("listen api %s: %w", cfg.Server.APIAddr, err)
	}

	metricsLn, err := net.Listen("tcp", cfg.Server.MetricsAddr)
	if err != nil {
		_ = apiLn.Close()
		return nil, nil, fmt.Errorf("listen metrics %s: %w", cfg.Server.MetricsAddr, err)
	}

	return apiLn, metricsLn, nil
}

// serveServers runs both HTTP servers and returns the first unexpected serve
// error. Normal Shutdown results (http.ErrServerClosed) are ignored.
func serveServers(ctx context.Context, apiSrv, metricsSrv *http.Server, apiLn, metricsLn net.Listener) error {
	var wg sync.WaitGroup
	serveErrCh := make(chan error, 2)

	wg.Add(2)
	go func() {
		defer wg.Done()
		log.Printf("trading api listening on %s", apiLn.Addr())
		if err := apiSrv.Serve(apiLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrCh <- fmt.Errorf("api serve: %w", err)
		}
	}()
	go func() {
		defer wg.Done()
		log.Printf("metrics listening on %s", metricsLn.Addr())
		if err := metricsSrv.Serve(metricsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErrCh <- fmt.Errorf("metrics serve: %w", err)
		}
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-serveErrCh:
		log.Printf("server stopped with error: %v", runErr)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := apiSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("api shutdown failed: %v", err)
	}
	shutdownCancel()

	shutdownCtx, shutdownCancel = context.WithTimeout(context.Background(), 3*time.Second)
	if err := metricsSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("metrics shutdown failed: %v", err)
	}
	shutdownCancel()

	wg.Wait()
	return runErr
}
