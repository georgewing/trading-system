package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeBacktests struct {
	submitReq BacktestSubmitRequest
	submitID  int64
	submitErr error

	list []BacktestSummary
	get  BacktestDetail
	ok   bool
}

func (f *fakeBacktests) Submit(_ context.Context, req BacktestSubmitRequest) (int64, error) {
	f.submitReq = req
	return f.submitID, f.submitErr
}

func (f *fakeBacktests) List(context.Context, int) ([]BacktestSummary, error) {
	return f.list, nil
}

func (f *fakeBacktests) Get(context.Context, int64) (BacktestDetail, bool, error) {
	return f.get, f.ok, nil
}

func serveBacktests(t *testing.T, svc BacktestService, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	h := MakeBacktestsEndpoint(svc)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBacktestsUnavailableWithoutService(t *testing.T) {
	rec := serveBacktests(t, nil, http.MethodGet, "/api/v1/backtests", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestSubmitBacktest(t *testing.T) {
	svc := &fakeBacktests{submitID: 12}

	rec := serveBacktests(t, svc, http.MethodPost, "/api/v1/backtests",
		`{"strategy":"market_maker","data_path":"/data/x.jsonl","params":{"half_spread_bps":"5"}}`)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != 12 {
		t.Fatalf("id = %d, want 12", body.ID)
	}
	if svc.submitReq.Strategy != "market_maker" || svc.submitReq.Params["half_spread_bps"] != "5" {
		t.Fatalf("submit request = %+v", svc.submitReq)
	}
}

func TestSubmitRequiresDataPath(t *testing.T) {
	rec := serveBacktests(t, &fakeBacktests{}, http.MethodPost, "/api/v1/backtests",
		`{"strategy":"market_maker"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestListBacktests(t *testing.T) {
	svc := &fakeBacktests{list: []BacktestSummary{{ID: 1, Status: "done", Strategy: "market_maker"}}}

	rec := serveBacktests(t, svc, http.MethodGet, "/api/v1/backtests?limit=5", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	var body struct {
		Backtests []BacktestSummary `json:"backtests"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Backtests) != 1 || body.Backtests[0].Strategy != "market_maker" {
		t.Fatalf("backtests = %+v", body.Backtests)
	}
}

func TestGetBacktest(t *testing.T) {
	svc := &fakeBacktests{
		ok:  true,
		get: BacktestDetail{BacktestSummary: BacktestSummary{ID: 3, Status: "done"}},
	}

	rec := serveBacktests(t, svc, http.MethodGet, "/api/v1/backtests/3", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	missing := serveBacktests(t, &fakeBacktests{ok: false}, http.MethodGet, "/api/v1/backtests/9", "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", missing.Code)
	}

	bad := serveBacktests(t, svc, http.MethodGet, "/api/v1/backtests/abc", "")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("bad id status = %d, want 400", bad.Code)
	}
}

func TestBacktestsMethodNotAllowed(t *testing.T) {
	rec := serveBacktests(t, &fakeBacktests{}, http.MethodPut, "/api/v1/backtests", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
