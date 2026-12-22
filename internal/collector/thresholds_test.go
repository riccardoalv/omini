package collector_test

import (
	"context"
	"errors"
	"sync"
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

// Changes made at once (two people saving, two tabs) each keep their field:
// none starts from values another is about to replace.
func TestAlertThresholdsUpdatesRunOneAtATime(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, err := e.coll.UpdateAlertThresholds(ctx, func(th *insights.Thresholds) error {
				if i%2 == 0 {
					th.WiredErrorsPerMin++
				} else {
					th.WifiErrorsPerMin++
				}
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got := e.coll.AlertThresholds(ctx)
	if got.WiredErrorsPerMin != insights.WiredErrorsPerMin+10 || got.WifiErrorsPerMin != insights.WifiErrorsPerMin+10 {
		t.Fatalf("lost updates: %+v", got)
	}
	// An error from apply changes nothing.
	refused := errors.New("bad body")
	if _, err := e.coll.UpdateAlertThresholds(ctx, func(th *insights.Thresholds) error {
		th.DiskWarnPct = 50
		return refused
	}); !errors.Is(err, refused) || e.coll.AlertThresholds(ctx).DiskWarnPct != insights.DiskWarnPct {
		t.Fatalf("refused: %v", err)
	}
}
