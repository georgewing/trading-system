package app

// Backtest job service: persists a queued row, runs the backtest off the request
// goroutine, then stores the report.
//
// Concurrency is 1 by default so a burst of submissions cannot starve the
// trading process of CPU. The data path is confined to a configured directory so
// an HTTP caller cannot read arbitrary files.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"trading-system/internal/backtest"
	"trading-system/internal/storage/postgres"
	"trading-system/internal/strategy"
	tradinghttp "trading-system/internal/transport/http"
)

const backtestDBTimeout = 5 * time.Second

type backtestJobs struct {
	writer  *postgres.Writer
	dataDir string
	ctx     context.Context
	sem     chan struct{}
	wg      sync.WaitGroup
}

func newBacktestJobs(ctx context.Context, w *postgres.Writer, dataDir string) *backtestJobs {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "."
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	return &backtestJobs{
		writer:  w,
		dataDir: dataDir,
		ctx:     ctx,
		sem:     make(chan struct{}, 1),
	}
}

// resolveDataPath confines path to the configured directory.
func (s *backtestJobs) resolveDataPath(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("invalid data_path: %w", err)
	}
	if abs != s.dataDir && !strings.HasPrefix(abs, s.dataDir+string(filepath.Separator)) {
		return "", fmt.Errorf("data_path must live under %s", s.dataDir)
	}
	return abs, nil
}

func (s *backtestJobs) Submit(_ context.Context, req tradinghttp.BacktestSubmitRequest) (int64, error) {
	path, err := s.resolveDataPath(req.DataPath)
	if err != nil {
		return 0, err
	}
	if _, err := strategy.NewByName(req.Strategy); err != nil {
		return 0, err
	}

	params, err := json.Marshal(req.Params)
	if err != nil {
		return 0, fmt.Errorf("encode params: %w", err)
	}

	dbCtx, cancel := context.WithTimeout(context.Background(), backtestDBTimeout)
	defer cancel()

	id, err := s.writer.CreateBacktest(dbCtx, req.Strategy, params, path)
	if err != nil {
		return 0, err
	}

	s.wg.Add(1)
	go s.run(id, req, path)
	return id, nil
}

func (s *backtestJobs) run(id int64, req tradinghttp.BacktestSubmitRequest, path string) {
	defer s.wg.Done()

	select {
	case s.sem <- struct{}{}:
	case <-s.ctx.Done():
		s.finish(id, nil, nil, 0, "server shutting down")
		return
	}
	defer func() { <-s.sem }()

	dbCtx, cancel := context.WithTimeout(context.Background(), backtestDBTimeout)
	err := s.writer.MarkBacktestRunning(dbCtx, id)
	cancel()
	if err != nil {
		log.Printf("backtest %d: mark running: %v", id, err)
		return
	}

	src, err := backtest.OpenJSONL(path)
	if err != nil {
		s.finish(id, nil, nil, 0, err.Error())
		return
	}
	defer src.Close()

	strat, err := strategy.NewByName(req.Strategy)
	if err != nil {
		s.finish(id, nil, nil, 0, err.Error())
		return
	}

	report, err := backtest.Run(s.ctx, src, strat, backtest.JobConfig{
		Sim: backtest.Config{
			InitialCash: backtestInitialCash(req.InitialCash),
			Fee: backtest.FeeModel{
				MakerBps: req.MakerFeeBps,
				TakerBps: req.TakerFeeBps,
			},
			SlippageBps: req.SlippageBps,
			MaxLevels:   backtestMaxLevels(),
			Seed:        1,
		},
		Runner: strategy.RunnerConfig{
			MaxOrderRate:  10,
			MaxOpenOrders: 2,
			MaxPanics:     3,
		},
		Params:    req.Params,
		BarMillis: backtestBarMillis(req.BarSeconds),
	})
	if err != nil {
		s.finish(id, nil, nil, 0, err.Error())
		return
	}

	payload, err := json.Marshal(report)
	if err != nil {
		s.finish(id, nil, nil, 0, "encode report: "+err.Error())
		return
	}
	symbols, err := json.Marshal(report.Symbols)
	if err != nil {
		symbols = []byte("[]")
	}

	s.finish(id, payload, symbols, report.Events, "")
	log.Printf("backtest %d done: strategy=%s events=%d", id, report.Strategy, report.Events)
}

func (s *backtestJobs) finish(id int64, report, symbols []byte, events int, errMsg string) {
	dbCtx, cancel := context.WithTimeout(context.Background(), backtestDBTimeout)
	defer cancel()

	if err := s.writer.FinishBacktest(dbCtx, id, report, symbols, events, errMsg); err != nil {
		log.Printf("backtest %d: finish: %v", id, err)
	}
}

func (s *backtestJobs) List(ctx context.Context, limit int) ([]tradinghttp.BacktestSummary, error) {
	jobs, err := s.writer.ListBacktests(ctx, limit)
	if err != nil {
		return nil, err
	}

	out := make([]tradinghttp.BacktestSummary, 0, len(jobs))
	for _, job := range jobs {
		out = append(out, toBacktestSummary(job))
	}
	return out, nil
}

func (s *backtestJobs) Get(ctx context.Context, id int64) (tradinghttp.BacktestDetail, bool, error) {
	job, ok, err := s.writer.GetBacktest(ctx, id)
	if err != nil || !ok {
		return tradinghttp.BacktestDetail{}, ok, err
	}

	detail := tradinghttp.BacktestDetail{BacktestSummary: toBacktestSummary(job)}
	if len(job.Params) > 0 {
		_ = json.Unmarshal(job.Params, &detail.Params)
	}
	if len(job.Report) > 0 {
		detail.Report = json.RawMessage(job.Report)
	}
	return detail, true, nil
}

func toBacktestSummary(job postgres.BacktestJob) tradinghttp.BacktestSummary {
	var symbols []string
	if len(job.Symbols) > 0 {
		_ = json.Unmarshal(job.Symbols, &symbols)
	}

	out := tradinghttp.BacktestSummary{
		ID:        job.ID,
		Status:    job.Status,
		Strategy:  job.Strategy,
		DataPath:  job.DataPath,
		Symbols:   symbols,
		Events:    job.Events,
		Error:     job.Error,
		CreatedAt: job.CreatedAt.UnixMilli(),
	}
	if job.StartedAt != nil {
		out.StartedAt = job.StartedAt.UnixMilli()
	}
	if job.FinishedAt != nil {
		out.FinishedAt = job.FinishedAt.UnixMilli()
	}
	return out
}

func backtestInitialCash(v int64) int64 {
	if v > 0 {
		return v
	}
	return 1_000_000_000
}

func backtestMaxLevels() int { return 10 }

func backtestBarMillis(seconds int64) int64 {
	if seconds <= 0 {
		seconds = 60
	}
	return seconds * 1000
}

var _ tradinghttp.BacktestService = (*backtestJobs)(nil)
