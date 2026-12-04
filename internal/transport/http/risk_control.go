package http

// Strategy risk control: operator overrides for the intraday supervisor
// (人工确认 / 只撤不下). Kept separate from the read-only risk endpoints because
// it mutates breaker state.

import (
	"encoding/json"
	"net/http"
	"strings"
)

// StrategyControlRequest is the body of POST /api/v1/risk/strategy.
type StrategyControlRequest struct {
	AccountID uint64 `json:"account_id"`
	Strategy  string `json:"strategy"`
	// Action is "reset" (clear a pause/halt) or "cancel_only" (只撤不下).
	Action  string `json:"action"`
	Message string `json:"message"`
}

// StrategyController applies operator overrides to one strategy's state.
type StrategyController interface {
	ResetStrategy(accountID uint64, strategy string)
	SetCancelOnly(accountID uint64, strategy, message string)
}

// MakeRiskControlEndpoint serves POST /api/v1/risk/strategy.
func MakeRiskControlEndpoint(controller StrategyController) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if controller == nil {
			writeError(w, http.StatusServiceUnavailable, "risk control unavailable: risk is not enabled")
			return
		}

		var req StrategyControlRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid body")
			return
		}
		if req.AccountID == 0 {
			writeError(w, http.StatusBadRequest, "account_id is required")
			return
		}

		switch strings.ToLower(strings.TrimSpace(req.Action)) {
		case "reset":
			controller.ResetStrategy(req.AccountID, req.Strategy)
		case "cancel_only":
			controller.SetCancelOnly(req.AccountID, req.Strategy, req.Message)
		default:
			writeError(w, http.StatusBadRequest, "action must be reset or cancel_only")
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "action": req.Action})
	})
}
