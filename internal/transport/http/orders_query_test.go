package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"trading-system/internal/hft/engine"
	"trading-system/internal/hft/infra/orders"
)

// newOrderBook builds a book with three orders across two accounts and two
// symbols, plus one filled and one rejected order for status filtering.
func newOrderBook() *orders.Book {
	b := orders.NewBook(100)
	b.Add(engine.Order{
		ID: 1, ClientOrderID: "c1", AccountID: 1, Symbol: "BTCUSDT",
		Strategy: "manual", Side: engine.SideBuy,
		Type: engine.OrderTypeLimit, TIF: engine.TimeInForceGTC, Price: 100, Quantity: "1",
	}, 1000)
	b.Add(engine.Order{
		ID: 2, ClientOrderID: "c2", AccountID: 9, Symbol: "BTCUSDT",
		Strategy: "market_maker", Side: engine.SideSell,
		Type: engine.OrderTypeLimit, TIF: engine.TimeInForceGTC, Price: 200, Quantity: "2",
	}, 2000)
	b.Add(engine.Order{
		ID: 3, ClientOrderID: "c3", AccountID: 9, Symbol: "ETHUSDT",
		Strategy: "market_maker", Side: engine.SideBuy,
		Type: engine.OrderTypeLimit, TIF: engine.TimeInForceGTC, Price: 300, Quantity: "3",
	}, 3000)
	b.Apply(engine.ExecReport{OrderID: 1, Status: engine.OrderStatusFilled, Filled: 1}, 4000)
	b.Apply(engine.ExecReport{OrderID: 3, Status: engine.OrderStatusRejected, Reason: "PRICE_BAND"}, 4000)
	return b
}

type ordersBody struct {
	Orders []struct {
		OrderID   string `json:"order_id"`
		AccountID uint64 `json:"account_id"`
		Email     string `json:"-"`
		Strategy  string `json:"strategy"`
		Status    string `json:"status"`
	} `json:"orders"`
}

func serveOrders(t *testing.T, url string) (int, ordersBody) {
	t.Helper()

	h := MakeOrdersEndpoint(newOrderBook())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))

	var body ordersBody
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return rec.Code, body
}

func orderIDs(body ordersBody) []string {
	out := make([]string, 0, len(body.Orders))
	for _, o := range body.Orders {
		out = append(out, o.OrderID)
	}
	return out
}

func TestOrdersFilterByAccount(t *testing.T) {
	code, body := serveOrders(t, "/api/v1/orders?account_id=9")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if got := orderIDs(body); len(got) != 2 || got[0] != "3" || got[1] != "2" {
		t.Fatalf("ids = %v, want [3 2]", got)
	}
}

func TestOrdersFilterBySymbol(t *testing.T) {
	code, body := serveOrders(t, "/api/v1/orders?symbol=BTCUSDT")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if got := orderIDs(body); len(got) != 2 || got[0] != "2" || got[1] != "1" {
		t.Fatalf("ids = %v, want [2 1]", got)
	}
}

func TestOrdersFilterByStatusIsCaseInsensitive(t *testing.T) {
	code, body := serveOrders(t, "/api/v1/orders?status=filled")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if got := orderIDs(body); len(got) != 1 || got[0] != "1" {
		t.Fatalf("ids = %v, want [1]", got)
	}
	if body.Orders[0].Status != "FILLED" {
		t.Fatalf("status = %q, want FILLED", body.Orders[0].Status)
	}
}

func TestOrdersFilterByTimeRange(t *testing.T) {
	code, body := serveOrders(t, "/api/v1/orders?from=2000&to=3000")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if got := orderIDs(body); len(got) != 2 || got[0] != "3" || got[1] != "2" {
		t.Fatalf("ids = %v, want [3 2]", got)
	}
}

func TestOrdersExposeStrategy(t *testing.T) {
	code, body := serveOrders(t, "/api/v1/orders?account_id=9&symbol=ETHUSDT")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if len(body.Orders) != 1 {
		t.Fatalf("orders = %d, want 1", len(body.Orders))
	}
	if body.Orders[0].Strategy != "market_maker" {
		t.Fatalf("strategy = %q, want market_maker", body.Orders[0].Strategy)
	}
}

func TestOrdersRejectBadFilters(t *testing.T) {
	urls := []string{
		"/api/v1/orders?account_id=abc",
		"/api/v1/orders?status=bogus",
		"/api/v1/orders?from=abc",
		"/api/v1/orders?from=-1",
		"/api/v1/orders?to=abc",
	}
	for _, url := range urls {
		t.Run(url, func(t *testing.T) {
			code, _ := serveOrders(t, url)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", code)
			}
		})
	}
}
