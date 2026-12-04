package risk

import (
	"testing"
	"time"
)

func testSubject() Subject {
	return Subject{AccountID: 7, Strategy: "mm"}
}

func TestOnFillTripsAbnormalFill(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	m := NewMonitor(IntradayConfig{
		MaxOpenOrders:       10,
		MaxFillDeviationBps: 500,
		ResumeAuto:          true,
		Cooldown:            time.Minute,
	}, nil)
	sub := testSubject()

	if triggers := m.OnFill(sub, 10_500, 10_000, now); len(triggers) != 0 {
		t.Fatalf("at the limit triggers = %+v, want none", triggers)
	}

	triggers := m.OnFill(sub, 11_000, 10_000, now)
	if len(triggers) != 1 || triggers[0].Code != CodeAbnormalFill {
		t.Fatalf("triggers = %+v, want one %s", triggers, CodeAbnormalFill)
	}

	action, _ := m.State(sub)
	if action != ActionPause {
		t.Fatalf("state = %q, want %q", action, ActionPause)
	}
}

func TestOnFillIgnoresMissingReference(t *testing.T) {
	m := NewMonitor(IntradayConfig{
		MaxOpenOrders:       10,
		MaxFillDeviationBps: 100,
	}, nil)

	if triggers := m.OnFill(testSubject(), 20_000, 0, time.Now()); len(triggers) != 0 {
		t.Fatalf("triggers = %+v, want none without a reference", triggers)
	}
}

func TestThrottleTripsAndExpires(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	m := NewMonitor(IntradayConfig{
		MaxOpenOrders:           100,
		ThrottleOrdersPerWindow: 2,
		ThrottleWindow:          time.Minute,
	}, nil)
	sub := testSubject()

	for i := 0; i < 3; i++ {
		m.OnOrderAccepted(sub, now)
	}

	d, triggers := m.Check(sub, now)
	if d.Approved || d.Code != CodeThrottled {
		t.Fatalf("decision = %+v, want %s", d, CodeThrottled)
	}
	if len(triggers) != 1 || triggers[0].Action != ActionThrottle {
		t.Fatalf("triggers = %+v, want one throttle", triggers)
	}

	// Still inside the window.
	if d, _ := m.Check(sub, now.Add(30*time.Second)); d.Code != CodeThrottled {
		t.Fatalf("inside window decision = %+v, want throttled", d)
	}

	// After the window the state clears and trading resumes.
	if d, _ := m.Check(sub, now.Add(2*time.Minute)); !d.Approved {
		t.Fatalf("after window decision = %+v, want approved", d)
	}
}

func TestSetCancelOnlyAndReset(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	m := NewMonitor(IntradayConfig{MaxOpenOrders: 10}, nil)
	sub := testSubject()

	m.SetCancelOnly(sub, "")
	if d, _ := m.Check(sub, now); d.Approved || d.Code != CodeCancelOnly {
		t.Fatalf("decision = %+v, want %s", d, CodeCancelOnly)
	}

	m.Reset(sub)
	if d, _ := m.Check(sub, now); !d.Approved {
		t.Fatalf("after reset decision = %+v, want approved", d)
	}
}
