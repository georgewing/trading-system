package clickhouse

import "testing"

func TestResolveKlineInterval(t *testing.T) {
	r, err := NewReader(ReaderConfig{})
	if err != nil {
		t.Fatalf("NewReader() error = %v", err)
	}

	cases := []struct {
		in     string
		view   string
		name   string
		millis int64
	}{
		{"", DefaultView, "1m", 60_000},
		{"1m", DefaultView, "1m", 60_000},
		{"1s", "mkt_kline_1s", "1s", 1000},
		{"5m", "mkt_kline_5m", "5m", 300_000},
		{"1h", "mkt_kline_1h", "1h", 3_600_000},
	}

	for _, tc := range cases {
		view, millis, name, err := r.resolveKlineInterval(tc.in)
		if err != nil {
			t.Fatalf("resolveKlineInterval(%q) error = %v", tc.in, err)
		}
		if view != tc.view || millis != tc.millis || name != tc.name {
			t.Fatalf("resolveKlineInterval(%q) = (%q, %d, %q), want (%q, %d, %q)",
				tc.in, view, millis, name, tc.view, tc.millis, tc.name)
		}
	}

	if _, _, _, err := r.resolveKlineInterval("2m"); err == nil {
		t.Fatal("resolveKlineInterval(2m) error = nil, want unsupported error")
	}
}
