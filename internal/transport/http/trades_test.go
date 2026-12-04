package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTradeListMethodNotAllowed(t *testing.T) {
	h := MakeTradeListEndpoint(nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/trades", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestTradeListNilListerReturnsEmptyArray(t *testing.T) {
	h := MakeTradeListEndpoint(nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/trades", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body struct {
		Trades []TradeRecord `json:"trades"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Trades == nil || len(body.Trades) != 0 {
		t.Fatalf("trades = %#v, want empty array", body.Trades)
	}
}

func TestTradeListPassesQueryAndReturnsRows(t *testing.T) {
	var got TradeListQuery
	h := MakeTradeListEndpoint(func(_ context.Context, q TradeListQuery) ([]TradeRecord, error) {
		got = q
		return []TradeRecord{{
			ID:          "10",
			Symbol:      "BTCUSDT",
			Price:       "62975.48",
			Quantity:    "0.001",
			BuyOrderID:  "9001",
			SellOrderID: "9002",
			Ts:          1733300000000,
		}}, nil
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/trades?limit=7&symbol=BTCUSDT", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got.Limit != 7 || got.Symbol != "BTCUSDT" {
		t.Fatalf("query = %+v, want limit=7 symbol=BTCUSDT", got)
	}

	var body struct {
		Trades []TradeRecord `json:"trades"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Trades) != 1 || body.Trades[0].ID != "10" {
		t.Fatalf("trades = %#v", body.Trades)
	}
}

func TestTradeListClampsLimit(t *testing.T) {
	var got TradeListQuery
	h := MakeTradeListEndpoint(func(_ context.Context, q TradeListQuery) ([]TradeRecord, error) {
		got = q
		return nil, nil
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/trades?limit=99999", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got.Limit != maxTradeListLimit {
		t.Fatalf("limit = %d, want %d", got.Limit, maxTradeListLimit)
	}
}

func TestTradeListListerError(t *testing.T) {
	h := MakeTradeListEndpoint(func(context.Context, TradeListQuery) ([]TradeRecord, error) {
		return nil, errors.New("db down")
	})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/trades", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}
