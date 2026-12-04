package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStrategyMetricsMethodNotAllowed(t *testing.T) {
	h := MakeStrategyMetricsEndpoint(nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/strategies", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestStrategyMetricsNilReader(t *testing.T) {
	h := MakeStrategyMetricsEndpoint(nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/strategies", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Strategies []StrategyMetric `json:"strategies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Strategies == nil || len(body.Strategies) != 0 {
		t.Fatalf("strategies = %#v, want empty array", body.Strategies)
	}
}

func TestStrategyMetricsReturnsRows(t *testing.T) {
	h := MakeStrategyMetricsEndpoint(func(context.Context) []StrategyMetric {
		return []StrategyMetric{{
			AccountID: 9, Strategy: "market_maker", State: "RUNNING",
			Equity: "0.00", Orders: 4, Fills: 2, OpenOrders: 2,
		}}
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/strategies", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Strategies []StrategyMetric `json:"strategies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Strategies) != 1 {
		t.Fatalf("strategies = %d, want 1", len(body.Strategies))
	}
	row := body.Strategies[0]
	if row.Strategy != "market_maker" || row.Orders != 4 || row.Fills != 2 {
		t.Fatalf("row = %+v", row)
	}
}
