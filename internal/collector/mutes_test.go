package collector_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/collector"
	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
)

// A muted device's open alerts resolve on the next round, silently; none is
// raised or told while muted; when the mute ends they come back as new ones,
// and are told.
func TestMutedDeviceResolvesSilentlyUntilTheMuteEnds(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var told []store.AlertChange
	e.coll = collector.New(e.st, e.reg, e.box, collector.Options{
		Now:      func() time.Time { return e.clock },
		OnAlerts: func(ch []store.AlertChange) { told = append(told, ch...) },
	})
	e.addIntegration(t, "fake", integration.Config{})
	full := []model.Storage{{Mount: "/", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(95))}}
	nas := model.Device{Key: "aa:00:00:00:00:09", Name: "nas", Storage: full}
	other := model.Device{Key: "aa:00:00:00:00:0a", Name: "other", Storage: full}
	e.fake.set([]model.Device{nas, other}, nil)
	const id = "dev:aa:00:00:00:00:09"
	diskOf := func(list []store.Alert) []string {
		var out []string
		for _, a := range list {
			if a.Rule == "disk_full" {
				out = append(out, a.NodeID)
			}
		}
		slices.Sort(out)
		return out
	}
	toldAbout := func() []string {
		var out []string
		for _, c := range told {
			if c.Alert.NodeID == id {
				out = append(out, c.Alert.Rule)
			}
		}
		return out
	}
	if got := diskOf(e.collect(t).Alerts); len(got) != 2 {
		t.Fatalf("before: %v", got)
	}

	told = nil
	until := e.clock.Add(time.Hour)
	if _, err := e.st.MuteNode(ctx, id, &until, e.clock); err != nil {
		t.Fatal(err)
	}
	e.clock = e.clock.Add(time.Minute)
	if got := diskOf(e.collect(t).Alerts); !slices.Equal(got, []string{"dev:aa:00:00:00:00:0a"}) {
		t.Fatalf("muted: %v", got)
	}
	if len(toldAbout()) != 0 {
		t.Fatalf("a muted device was told: %v", toldAbout())
	}
	resolved, _ := e.st.ListAlerts(ctx, e.clock.Add(-time.Hour))
	if len(diskOf(resolved)) != 2 { // the muted one resolved, the other still open
		t.Fatalf("not resolved: %v", diskOf(resolved))
	}
	e.clock = e.clock.Add(30 * time.Minute)
	if got := diskOf(e.collect(t).Alerts); len(got) != 1 || len(toldAbout()) != 0 {
		t.Fatalf("still muted: %v %v", got, toldAbout())
	}

	// The hour is over: it unmutes by itself.
	e.clock = e.clock.Add(31 * time.Minute)
	if got := diskOf(e.collect(t).Alerts); len(got) != 2 {
		t.Fatalf("after the mute: %v", got)
	}
	if !slices.Equal(toldAbout(), []string{"disk_full"}) {
		t.Fatalf("the alert that came back was not told: %v", toldAbout())
	}
	if list, _ := e.st.ListMutes(ctx, e.clock); len(list) != 0 {
		t.Fatalf("mute left: %+v", list)
	}
}
