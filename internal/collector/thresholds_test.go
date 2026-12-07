package collector_test

import (
	"context"
	"errors"
	"testing"

	"github.com/riccardoalv/omini/internal/collector"
	"github.com/riccardoalv/omini/internal/insights"
)

func TestAlertThresholdsStoredAndValidated(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if got := e.coll.AlertThresholds(ctx); got != insights.DefaultThresholds() {
		t.Fatalf("defaults: %+v", got)
	}
	bad := insights.DefaultThresholds()
	bad.DiskWarnPct = 95
	if _, err := e.coll.SetAlertThresholds(ctx, bad); !errors.Is(err, insights.ErrInvalidThresholds) {
		t.Fatalf("warn above crit: %v", err)
	}
	if got := e.coll.AlertThresholds(ctx); got != insights.DefaultThresholds() {
		t.Fatalf("changed by a refused update: %+v", got)
	}
	want := insights.DefaultThresholds()
	want.WifiErrorsPerMin, want.WeakSignalDBM = 600, -80
	if got, err := e.coll.SetAlertThresholds(ctx, want); err != nil || got != want {
		t.Fatalf("set: %+v %v", got, err)
	}
	if got := e.coll.AlertThresholds(ctx); got != want {
		t.Fatalf("read back: %+v", got)
	}
}

func TestAlertThresholdsIgnoreABadStoredValue(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	// Saved by an older version: missing fields keep their defaults.
	if err := e.st.SetSetting(ctx, collector.ThresholdsSetting, `{"wifi_errors_per_min": 300}`); err != nil {
		t.Fatal(err)
	}
	want := insights.DefaultThresholds()
	want.WifiErrorsPerMin = 300
	if got := e.coll.AlertThresholds(ctx); got != want {
		t.Fatalf("partial: %+v", got)
	}
	for _, raw := range []string{`not json`, `{"disk_warn_pct": 99, "disk_crit_pct": 50}`} {
		if err := e.st.SetSetting(ctx, collector.ThresholdsSetting, raw); err != nil {
			t.Fatal(err)
		}
		if got := e.coll.AlertThresholds(ctx); got != insights.DefaultThresholds() {
			t.Fatalf("%s: %+v", raw, got)
		}
	}
}
