package app

// System-metric feed: adapts the pipeline's queue depths and drop counters to
// the WebSocket "system" topic so the terminal can show backpressure without
// scraping /metrics.

import (
	"trading-system/internal/pipeline"
	"trading-system/internal/transport/ws"
)

// busSystemFeed reads live queue state from the event bus.
type busSystemFeed struct {
	bus *pipeline.EventBus
}

func (f busSystemFeed) Snapshot() ws.SystemMetric {
	if f.bus == nil {
		return ws.SystemMetric{}
	}
	var outbound uint64
	if q := f.bus.Outbound(); q != nil {
		outbound = q.Len()
	}
	return ws.SystemMetric{
		InboundBacklog:  f.bus.InboundLen(),
		OutboundBacklog: outbound,
		DroppedInbound:  f.bus.DroppedInbound(),
		DroppedOutbound: f.bus.DroppedOutbound(),
	}
}

var _ ws.SystemFeed = busSystemFeed{}
