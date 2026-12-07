package api_test

import (
	"net/http"
	"testing"
)

func TestAlertThresholdsRoundTrip(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	var got struct {
		Values   map[string]float64 `json:"values"`
		Defaults map[string]float64 `json:"defaults"`
	}
	if code := h.do("GET", "/api/alert-thresholds", nil, &got); code != http.StatusOK ||
		got.Values["wired_errors_per_min"] != 10 || got.Values["wifi_errors_per_min"] != 120 ||
		got.Values["weak_signal_dbm"] != -75 || got.Values["slow_uplink_mbps"] != 1000 || got.Defaults["disk_crit_pct"] != 90 {
		t.Fatalf("defaults: %d %+v", code, got)
	}
	if code := h.do("PUT", "/api/alert-thresholds", map[string]any{"wifi_errors_per_min": 600, "disk_warn_pct": 85}, &got); code != http.StatusOK ||
		got.Values["wifi_errors_per_min"] != 600 || got.Values["disk_warn_pct"] != 85 || got.Values["disk_crit_pct"] != 90 ||
		got.Defaults["wifi_errors_per_min"] != 120 {
		t.Fatalf("set: %d %+v", code, got)
	}
	for _, bad := range []map[string]any{
		{"disk_warn_pct": 95}, // above the critical 90
		{"cpu_temp_warn_c": 90, "cpu_temp_crit_c": 80},
		{"weak_signal_dbm": -20},
		{"wired_errors_per_min": -1},
		{"slow_uplink_mbps": 300},
		{"weak_signal_dbm": "low"},
		{"memory_pct": 50}, // not a threshold
	} {
		if code := h.do("PUT", "/api/alert-thresholds", bad, nil); code != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, code)
		}
	}
	if h.do("GET", "/api/alert-thresholds", nil, &got); got.Values["wifi_errors_per_min"] != 600 || got.Values["disk_warn_pct"] != 85 {
		t.Fatalf("after refused ones: %+v", got)
	}
}
