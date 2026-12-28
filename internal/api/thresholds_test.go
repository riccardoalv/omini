package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

// numbers are the numeric thresholds of an answer (disabled_rules aside).
type numbers map[string]float64

func (n *numbers) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*n = numbers{}
	for k, v := range raw {
		var f float64
		if json.Unmarshal(v, &f) == nil {
			(*n)[k] = f
		}
	}
	return nil
}

func TestAlertTypesTurnedOff(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	type answer struct {
		Values struct {
			Disabled []string `json:"disabled_rules"`
		} `json:"values"`
		Defaults struct {
			Disabled []string `json:"disabled_rules"`
		} `json:"defaults"`
		Rules []string `json:"rules"`
	}
	var got answer
	if code := h.do("GET", "/api/alert-thresholds", nil, &got); code != http.StatusOK ||
		got.Values.Disabled == nil || len(got.Values.Disabled) != 0 || got.Defaults.Disabled == nil ||
		!slices.Contains(got.Rules, "weak_wifi") || !slices.Contains(got.Rules, "wan_down") || slices.Contains(got.Rules, "wan_status") {
		t.Fatalf("defaults: %d %+v", code, got)
	}
	// Only the list changes; the thresholds keep their values.
	var nums struct {
		Values numbers `json:"values"`
	}
	h.do("PUT", "/api/alert-thresholds", map[string]any{"weak_signal_dbm": -80}, nil)
	if code := h.do("PUT", "/api/alert-thresholds", map[string]any{"disabled_rules": []string{"weak_wifi", "fast_ethernet"}}, &got); code != http.StatusOK ||
		!slices.Equal(got.Values.Disabled, []string{"fast_ethernet", "weak_wifi"}) {
		t.Fatalf("set: %d %+v", code, got)
	}
	if h.do("GET", "/api/alert-thresholds", nil, &nums); nums.Values["weak_signal_dbm"] != -80 {
		t.Fatalf("thresholds lost: %+v", nums)
	}
	var refused struct{ Error, Field, Code string }
	if code := h.do("PUT", "/api/alert-thresholds", map[string]any{"disabled_rules": []string{"nope"}}, &refused); code != http.StatusBadRequest ||
		refused.Field != "disabled_rules" || refused.Code != "choice" {
		t.Fatalf("unknown type: %d %+v", code, refused)
	}
	if code := h.do("PUT", "/api/alert-thresholds", map[string]any{"disabled_rules": "weak_wifi"}, &refused); code != http.StatusBadRequest ||
		refused.Field != "disabled_rules" || refused.Code != "type" {
		t.Fatalf("not a list: %d %+v", code, refused)
	}
	if h.do("GET", "/api/alert-thresholds", nil, &got); !slices.Equal(got.Values.Disabled, []string{"fast_ethernet", "weak_wifi"}) {
		t.Fatalf("after refused ones: %+v", got)
	}
}

func TestAlertThresholdsRoundTrip(t *testing.T) {
	h := newHarness(t, nil)
	h.login()
	var got struct {
		Values   numbers `json:"values"`
		Defaults numbers `json:"defaults"`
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
	for _, c := range []struct {
		body        map[string]any
		field, code string
	}{
		{map[string]any{"disk_warn_pct": 95}, "disk_warn_pct", "order"}, // above the critical 90
		{map[string]any{"cpu_temp_warn_c": 90, "cpu_temp_crit_c": 80}, "cpu_temp_warn_c", "order"},
		{map[string]any{"weak_signal_dbm": -20}, "weak_signal_dbm", "range"},
		{map[string]any{"wired_errors_per_min": -1}, "wired_errors_per_min", "range"},
		{map[string]any{"slow_uplink_mbps": 300}, "slow_uplink_mbps", "choice"},
		{map[string]any{"weak_signal_dbm": "low"}, "weak_signal_dbm", "type"},
		{map[string]any{"weak_signal_dbm": -72.5}, "weak_signal_dbm", "type"}, // whole dBm only
		{map[string]any{"memory_pct": 50}, "", ""},                            // not a threshold
	} {
		var refused struct{ Error, Field, Code string }
		if code := h.do("PUT", "/api/alert-thresholds", c.body, &refused); code != http.StatusBadRequest ||
			refused.Field != c.field || refused.Code != c.code || refused.Error == "" {
			t.Fatalf("%v: %d %+v", c.body, code, refused)
		}
	}
	if h.do("GET", "/api/alert-thresholds", nil, &got); got.Values["wifi_errors_per_min"] != 600 || got.Values["disk_warn_pct"] != 85 {
		t.Fatalf("after refused ones: %+v", got)
	}
}
