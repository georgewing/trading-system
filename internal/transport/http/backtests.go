package http

// Backtest job API: submit a run, list jobs, fetch one report.
//
// Jobs need Postgres; without it the endpoint answers 503 so a caller never
// believes a run was queued.

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

const (
	defaultBacktestListLimit = 50
	maxBacktestListLimit     = 200
)

// BacktestSubmitRequest is the body of POST /api/v1/backtests.
type BacktestSubmitRequest struct {
	Strategy    string            `json:"strategy"`
	Params      map[string]string `json:"params"`
	DataPath    string            `json:"data_path"`
	InitialCash int64             `json:"initial_cash"`
	MakerFeeBps int64             `json:"maker_fee_bps"`
	TakerFeeBps int64             `json:"taker_fee_bps"`
	SlippageBps int64             `json:"slippage_bps"`
	TimerMillis int64             `json:"timer_millis"`
	BarSeconds  int64             `json:"bar_seconds"`
}

// BacktestSummary is one row without the report payload.
type BacktestSummary struct {
	ID         int64    `json:"id"`
	Status     string   `json:"status"`
	Strategy   string   `json:"strategy"`
	DataPath   string   `json:"data_path"`
	Symbols    []string `json:"symbols"`
	Events     int      `json:"events"`
	Error      string   `json:"error,omitempty"`
	CreatedAt  int64    `json:"created_at"`
	StartedAt  int64    `json:"started_at,omitempty"`
	FinishedAt int64    `json:"finished_at,omitempty"`
}

// BacktestDetail adds the params and the report.
type BacktestDetail struct {
	BacktestSummary
	Params map[string]string `json:"params,omitempty"`
	Report json.RawMessage   `json:"report,omitempty"`
}

// BacktestService is the job surface the endpoint calls.
type BacktestService interface {
	Submit(ctx context.Context, req BacktestSubmitRequest) (int64, error)
	List(ctx context.Context, limit int) ([]BacktestSummary, error)
	Get(ctx context.Context, id int64) (BacktestDetail, bool, error)
}

// MakeBacktestsEndpoint serves /api/v1/backtests and /api/v1/backtests/{id}.
func MakeBacktestsEndpoint(svc BacktestService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			writeError(w, http.StatusServiceUnavailable, "backtests unavailable: postgres is not enabled")
			return
		}

		rawID := strings.TrimPrefix(r.URL.Path, "/api/v1/backtests/")
		hasID := rawID != "" && rawID != r.URL.Path

		switch {
		case r.Method == http.MethodPost && !hasID:
			submitBacktest(w, r, svc)
		case r.Method == http.MethodGet && !hasID:
			listBacktests(w, r, svc)
		case r.Method == http.MethodGet && hasID:
			getBacktest(w, r, svc, rawID)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})
}

func submitBacktest(w http.ResponseWriter, r *http.Request, svc BacktestService) {
	var req BacktestSubmitRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	req.Strategy = strings.TrimSpace(req.Strategy)
	req.DataPath = strings.TrimSpace(req.DataPath)
	if req.DataPath == "" {
		writeError(w, http.StatusBadRequest, "data_path is required")
		return
	}

	id, err := svc.Submit(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "submit backtest failed: "+err.Error())
		return
	}

	writeJSON(w, http.StatusAccepted, map[string]any{"id": id, "status": "queued"})
}

func listBacktests(w http.ResponseWriter, r *http.Request, svc BacktestService) {
	limit := queryLimit(r, defaultBacktestListLimit, maxBacktestListLimit)

	jobs, err := svc.List(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "list backtests failed: "+err.Error())
		return
	}
	if jobs == nil {
		jobs = []BacktestSummary{}
	}

	writeJSON(w, http.StatusOK, map[string]any{"backtests": jobs})
}

func getBacktest(w http.ResponseWriter, r *http.Request, svc BacktestService, rawID string) {
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid backtest id")
		return
	}

	job, ok, err := svc.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "get backtest failed: "+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "backtest not found")
		return
	}

	writeJSON(w, http.StatusOK, job)
}
