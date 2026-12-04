package postgres

// Backtest job persistence: one row per submitted backtest, carrying the
// request params and, once finished, the performance report as JSONB.

import (
	"context"
	"fmt"
	"time"
)

// Backtest status values.
const (
	BacktestQueued  = "queued"
	BacktestRunning = "running"
	BacktestDone    = "done"
	BacktestFailed  = "failed"
)

// BacktestJob is one persisted backtest. Params, Symbols and Report are JSON
// payloads; Report is nil until the run finishes.
type BacktestJob struct {
	ID         int64
	Status     string
	Strategy   string
	Params     []byte
	DataPath   string
	Symbols    []byte
	Events     int
	Report     []byte
	Error      string
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
}

// CreateBacktest inserts a queued job and returns its id.
func (w *Writer) CreateBacktest(ctx context.Context, strategy string, params []byte, dataPath string) (int64, error) {
	if err := w.ready(); err != nil {
		return 0, err
	}
	if len(params) == 0 {
		params = []byte("{}")
	}

	var id int64
	err := w.db.QueryRowContext(ctx, insertBacktestSQL, strategy, params, dataPath).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("postgres: create backtest: %w", err)
	}
	return id, nil
}

// MarkBacktestRunning flips a queued job to running and stamps started_at.
func (w *Writer) MarkBacktestRunning(ctx context.Context, id int64) error {
	if err := w.ready(); err != nil {
		return err
	}
	if _, err := w.db.ExecContext(ctx, markBacktestRunningSQL, id); err != nil {
		return fmt.Errorf("postgres: start backtest %d: %w", id, err)
	}
	return nil
}

// FinishBacktest stores the outcome. A non-empty errMsg marks the job failed.
func (w *Writer) FinishBacktest(ctx context.Context, id int64, report []byte, symbols []byte, events int, errMsg string) error {
	if err := w.ready(); err != nil {
		return err
	}
	status := BacktestDone
	if errMsg != "" {
		status = BacktestFailed
	}
	if len(symbols) == 0 {
		symbols = []byte("[]")
	}

	var reportArg any
	if len(report) > 0 {
		reportArg = report
	}

	_, err := w.db.ExecContext(ctx, finishBacktestSQL, id, status, reportArg, symbols, events, errMsg)
	if err != nil {
		return fmt.Errorf("postgres: finish backtest %d: %w", id, err)
	}
	return nil
}

// ListBacktests returns the newest jobs first, without report payloads.
func (w *Writer) ListBacktests(ctx context.Context, limit int) ([]BacktestJob, error) {
	if err := w.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}

	rows, err := w.db.QueryContext(ctx, listBacktestsSQL, limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: list backtests: %w", err)
	}
	defer func() { _ = rows.Close() }()

	return scanBacktests(rows)
}

// GetBacktest returns one job including its report.
func (w *Writer) GetBacktest(ctx context.Context, id int64) (BacktestJob, bool, error) {
	if err := w.ready(); err != nil {
		return BacktestJob{}, false, err
	}

	rows, err := w.db.QueryContext(ctx, getBacktestSQL, id)
	if err != nil {
		return BacktestJob{}, false, fmt.Errorf("postgres: get backtest %d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()

	jobs, err := scanBacktests(rows)
	if err != nil {
		return BacktestJob{}, false, err
	}
	if len(jobs) == 0 {
		return BacktestJob{}, false, nil
	}
	return jobs[0], true, nil
}

func scanBacktests(rows Rows) ([]BacktestJob, error) {
	var out []BacktestJob
	for rows.Next() {
		var job BacktestJob
		var report []byte
		if err := rows.Scan(
			&job.ID, &job.Status, &job.Strategy, &job.Params, &job.DataPath,
			&job.Symbols, &job.Events, &report, &job.Error,
			&job.CreatedAt, &job.StartedAt, &job.FinishedAt,
		); err != nil {
			return nil, fmt.Errorf("postgres: scan backtest: %w", err)
		}
		job.Report = report
		out = append(out, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list backtests: %w", err)
	}
	return out, nil
}

const insertBacktestSQL = `INSERT INTO backtests (status, strategy, params, data_path)
VALUES ('queued', $1, $2, $3)
RETURNING id`

const markBacktestRunningSQL = `UPDATE backtests
SET status = 'running', started_at = NOW()
WHERE id = $1`

const finishBacktestSQL = `UPDATE backtests
SET status = $2, report = $3, symbols = $4, events = $5, error = $6, finished_at = NOW()
WHERE id = $1`

const listBacktestsSQL = `SELECT
	id, status, strategy, params, data_path, symbols, events, NULL::jsonb, error,
	created_at, started_at, finished_at
FROM backtests
ORDER BY id DESC
LIMIT $1`

const getBacktestSQL = `SELECT
	id, status, strategy, params, data_path, symbols, events, report, error,
	created_at, started_at, finished_at
FROM backtests
WHERE id = $1`
