package app

// Execution-trade read adapter. It lives in its own file so the conversion from
// storage units (integer ticks and scaled quantity) to the wire contract stays
// out of the persistence lifecycle code.

import (
	"context"
	"strconv"

	"trading-system/internal/storage/postgres"
	tradinghttp "trading-system/internal/transport/http"
	"trading-system/internal/transport/wire"
)

// tradeLister adapts the Postgres reader to the HTTP endpoint contract. Trades
// are formatted with the instrument's precisions here so the endpoint stays a
// thin transport. A nil writer yields a nil lister, which the endpoint renders
// as an empty page.
func tradeLister(w *postgres.Writer, pricePrecision, qtyPrecision int) tradinghttp.TradeLister {
	if w == nil {
		return nil
	}
	return func(ctx context.Context, q tradinghttp.TradeListQuery) ([]tradinghttp.TradeRecord, error) {
		rows, err := w.ListTrades(ctx, postgres.TradeQuery{Limit: q.Limit, Symbol: q.Symbol})
		if err != nil {
			return nil, err
		}

		out := make([]tradinghttp.TradeRecord, 0, len(rows))
		for _, row := range rows {
			rec := tradinghttp.TradeRecord{
				ID:          strconv.FormatUint(row.ID, 10),
				Symbol:      row.Symbol,
				Price:       wire.Decimal(row.Price, pricePrecision),
				Quantity:    wire.Decimal(row.Quantity, qtyPrecision),
				BuyOrderID:  strconv.FormatUint(row.BuyOrderID, 10),
				SellOrderID: strconv.FormatUint(row.SellOrderID, 10),
				Ts:          row.TradedAt.UnixMilli(),
			}
			if row.MakerOrderID != 0 {
				rec.MakerOrderID = strconv.FormatUint(row.MakerOrderID, 10)
			}
			out = append(out, rec)
		}
		return out, nil
	}
}
