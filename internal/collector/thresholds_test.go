package collector_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/collector"
	"github.com/riccardoalv/omini/internal/insights"
	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
)

func TestDisabledAlertTypesStoredAndCleaned(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if got := e.coll.AlertThresholds(ctx).DisabledRules; got == nil || len(got) != 0 {
		t.Fatalf("default: %#v", got)
	}
	bad := insights.DefaultThresholds()
	bad.DisabledRules = []string{"nope"}
	if _, err := e.coll.SetAlertThresholds(ctx, bad); !errors.Is(err, insights.ErrInvalidThresholds) {
		t.Fatalf("unknown type: %v", err)
	}
	want := insights.DefaultThresholds()
	want.DisabledRules = []string{"weak_wifi", "fast_ethernet", "weak_wifi"}
	got, err := e.coll.SetAlertThresholds(ctx, want)
	if err != nil || !slices.Equal(got.DisabledRules, []string{"fast_ethernet", "weak_wifi"}) {
		t.Fatalf("set: %v %v", got.DisabledRules, err)
	}
	// A type an older version raised is dropped; the rest is kept.
	if err := e.st.SetSetting(ctx, collector.ThresholdsSetting, `{"weak_signal_dbm": -80, "disabled_rules": ["gone_rule", "weak_wifi"]}`); err != nil {
		t.Fatal(err)
	}
	if got := e.coll.AlertThresholds(ctx); got.WeakSignalDBM != -80 || !slices.Equal(got.DisabledRules, []string{"weak_wifi"}) {
		t.Fatalf("stored: %+v", got)
	}
}

// A type turned off resolves its open alerts on the next round, silently,
// and is never raised (nor notified) while off.
func TestDisabledAlertTypeResolvesSilently(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var told []store.AlertChange
	e.coll = collector.New(e.st, e.reg, e.box, collector.Options{
		Now:      func() time.Time { return e.clock },
		OnAlerts: func(ch []store.AlertChange) { told = append(told, ch...) },
	})
	e.addIntegration(t, "fake", integration.Config{})
	nas := model.Device{
		Key: "aa:00:00:00:00:09", Name: "nas",
		Storage: []model.Storage{{Mount: "/", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(95))}},
	}
	e.fake.set([]model.Device{nas}, nil)
	rules := func(list []store.Alert) []string {
		var out []string
		for _, a := range list {
			out = append(out, a.Rule)
		}
		return out
	}
	if s := e.collect(t); !slices.Contains(rules(s.Alerts), "disk_full") {
		t.Fatalf("no disk_full: %v", rules(s.Alerts))
	}
	if len(told) == 0 {
		t.Fatal("the opening was not told")
	}

	told = nil
	if _, err := e.coll.UpdateAlertThresholds(ctx, func(th *insights.Thresholds) error {
		th.DisabledRules = []string{"disk_full"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.clock = e.clock.Add(time.Minute)
	if s := e.collect(t); slices.Contains(rules(s.Alerts), "disk_full") {
		t.Fatalf("disk_full still open: %v", rules(s.Alerts))
	}
	for _, c := range told {
		if c.Alert.Rule == "disk_full" {
			t.Fatalf("a disabled type was told: %+v", c)
		}
	}
	resolved, _ := e.st.ListAlerts(ctx, e.clock.Add(-time.Hour))
	if !slices.Contains(rules(resolved), "disk_full") {
		t.Fatalf("not resolved: %v", rules(resolved))
	}
	e.clock = e.clock.Add(time.Minute)
	if s := e.collect(t); slices.Contains(rules(s.Alerts), "disk_full") {
		t.Fatal("raised again while off")
	}

	// Turned on again: a new alert.
	if _, err := e.coll.UpdateAlertThresholds(ctx, func(th *insights.Thresholds) error {
		th.DisabledRules = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.clock = e.clock.Add(time.Minute)
	if s := e.collect(t); !slices.Contains(rules(s.Alerts), "disk_full") {
		t.Fatalf("not raised again: %v", rules(s.Alerts))
	}
}

func TestAlertThresholdsStoredAndValidated(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if got := e.coll.AlertThresholds(ctx); !reflect.DeepEqual(got, insights.DefaultThresholds()) {
		t.Fatalf("defaults: %+v", got)
	}
	bad := insights.DefaultThresholds()
	bad.DiskWarnPct = 95
	if _, err := e.coll.SetAlertThresholds(ctx, bad); !errors.Is(err, insights.ErrInvalidThresholds) {
		t.Fatalf("warn above crit: %v", err)
	}
	if got := e.coll.AlertThresholds(ctx); !reflect.DeepEqual(got, insights.DefaultThresholds()) {
		t.Fatalf("changed by a refused update: %+v", got)
	}
	want := insights.DefaultThresholds()
	want.WifiErrorsPerMin, want.WeakSignalDBM = 600, -80
	if got, err := e.coll.SetAlertThresholds(ctx, want); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("set: %+v %v", got, err)
	}
	if got := e.coll.AlertThresholds(ctx); !reflect.DeepEqual(got, want) {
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
	if got := e.coll.AlertThresholds(ctx); !reflect.DeepEqual(got, want) {
		t.Fatalf("partial: %+v", got)
	}
	for _, raw := range []string{`not json`, `{"disk_warn_pct": 99, "disk_crit_pct": 50}`} {
		if err := e.st.SetSetting(ctx, collector.ThresholdsSetting, raw); err != nil {
			t.Fatal(err)
		}
		if got := e.coll.AlertThresholds(ctx); !reflect.DeepEqual(got, insights.DefaultThresholds()) {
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
