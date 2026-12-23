package collector

import (
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/insights"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// The collector remembers when each VPN peer was last connected, for a day.
func TestObserveChangesRemembersVPNPeers(t *testing.T) {
	c := &Collector{}
	def := insights.DefaultThresholds()
	now := time.Unix(1_790_000_000, 0).UTC()
	topo := func(connected bool) topology.Topology {
		return topology.Topology{Nodes: []topology.Node{{
			ID: "dev:fw", Kind: topology.KindDevice, Online: true,
			Device: &model.Device{VpnPeers: []model.VpnPeer{{Name: "office", Connected: model.Ptr(connected)}}},
		}}}
	}
	c.observeChanges(topo(true), now, def)
	h := c.observeChanges(topo(false), now.Add(time.Hour), def)
	if at := h.VPNConnected["dev:fw|office"]; !at.Equal(now) {
		t.Fatalf("last connected: %v", at)
	}
	if h := c.observeChanges(topo(false), now.Add(25*time.Hour), def); len(h.VPNConnected) != 0 {
		t.Fatalf("kept after a day: %v", h.VPNConnected)
	}
}

// The collector remembers since when a device's CPU is high; a reading below
// (or the device going offline) starts it over.
func TestObserveChangesTracksHighCPU(t *testing.T) {
	c := &Collector{}
	def := insights.DefaultThresholds()
	now := time.Unix(1_790_000_000, 0).UTC()
	topo := func(cpu float64, online bool) topology.Topology {
		return topology.Topology{Nodes: []topology.Node{{
			ID: "dev:fw", Kind: topology.KindDevice, Online: online,
			Device: &model.Device{CPUPct: model.Ptr(cpu)},
		}}}
	}
	c.observeChanges(topo(97, true), now, def)
	if h := c.observeChanges(topo(97, true), now.Add(3*time.Minute), def); !h.HighCPU["dev:fw"].Equal(now) {
		t.Fatalf("high since: %v", h.HighCPU)
	}
	if h := c.observeChanges(topo(20, true), now.Add(4*time.Minute), def); len(h.HighCPU) != 0 {
		t.Fatalf("a reading below: %v", h.HighCPU)
	}
	if h := c.observeChanges(topo(97, true), now.Add(5*time.Minute), def); !h.HighCPU["dev:fw"].Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("started over: %v", h.HighCPU)
	}
	if h := c.observeChanges(topo(97, false), now.Add(6*time.Minute), def); len(h.HighCPU) != 0 {
		t.Fatalf("offline: %v", h.HighCPU)
	}
}

// A client on two edge ports of a switch counts once per collection of the
// switch: a rebuild without a new collection (a refresh) or a failed one
// does not count, and a round without it starts over.
func TestObserveLoopsCountsCollections(t *testing.T) {
	c := &Collector{}
	now := time.Unix(1_790_000_000, 0).UTC()
	topo := func(looped bool) topology.Topology {
		sw := topology.Node{
			ID: "dev:sw", Kind: topology.KindDevice, Role: "switch", Online: true, IntegrationID: 7,
			Device: &model.Device{
				Interfaces: []model.Interface{{Name: "p3"}, {Name: "p4"}},
				Fdb:        []model.FdbEntry{{MAC: "aa:bb:cc:00:00:01", Port: "p3"}},
			},
		}
		if looped {
			sw.Device.Fdb = append(sw.Device.Fdb, model.FdbEntry{MAC: "aa:bb:cc:00:00:01", Port: "p4"})
		}
		return topology.Topology{Nodes: []topology.Node{sw}}
	}
	status := func(at time.Time, ok bool) []Status { return []Status{{IntegrationID: 7, OK: ok, CollectedAt: at}} }
	const key = "dev:sw|0|aa:bb:cc:00:00:01|p3,p4"
	steps := []struct {
		looped bool
		at     time.Time
		ok     bool
		want   int
	}{
		{true, now, true, 1},
		{true, now, true, 1}, // a refresh: the same collection
		{true, now.Add(time.Minute), false, 1},
		{true, now.Add(2 * time.Minute), true, 2},
		{false, now.Add(3 * time.Minute), true, 0},
		{true, now.Add(4 * time.Minute), true, 1},
	}
	for i, s := range steps {
		if got := c.observeLoops(topo(s.looped), status(s.at, s.ok))[key]; got != s.want {
			t.Fatalf("step %d: %d rounds, want %d", i, got, s.want)
		}
	}
}

// A port's traffic sample carries its optical module's power and temperature.
func TestTrafficSamplesCarryTheOpticalModule(t *testing.T) {
	topo := topology.Topology{Nodes: []topology.Node{{
		ID: "dev:sw", Kind: topology.KindDevice, Online: true,
		Traffic: map[string]topology.Rate{"SFP 1": {RxBps: 10}, "Port 1": {RxBps: 5}},
		Device: &model.Device{Interfaces: []model.Interface{
			{Name: "SFP 1", Transceiver: &model.Transceiver{RxPowerDBM: model.Ptr(-9.5), TemperatureC: model.Ptr(41.0)}},
			{Name: "Port 1"},
		}},
	}}}
	for _, s := range trafficSamples(topo) {
		switch s.Iface {
		case "SFP 1":
			if s.RxPowerDBM == nil || *s.RxPowerDBM != -9.5 || s.TempC == nil || *s.TempC != 41 {
				t.Errorf("SFP 1: %+v", s)
			}
		case "Port 1":
			if s.RxPowerDBM != nil || s.TempC != nil {
				t.Errorf("Port 1: %+v", s)
			}
		}
	}
}

// The CPU is timed against the warning level the user set: high_cpu opens
// after 5 minutes above it, counted from when it crossed that level.
func TestHighCPUFollowsTheUserThreshold(t *testing.T) {
	now := time.Unix(1_790_000_000, 0).UTC()
	topo := func(cpu float64) topology.Topology {
		return topology.Topology{Nodes: []topology.Node{{
			ID: "dev:fw", Kind: topology.KindDevice, Online: true,
			Device: &model.Device{CPUPct: model.Ptr(cpu)},
		}}}
	}
	// round evaluates high_cpu after a reading at minute m.
	round := func(c *Collector, th insights.Thresholds, cpu float64, m int) bool {
		at := now.Add(time.Duration(m) * time.Minute)
		in := insights.Input{Topology: topo(cpu), Now: at, History: c.observeChanges(topo(cpu), at, th), Thresholds: &th}
		for _, f := range insights.Evaluate(in) {
			if f.Rule == "high_cpu" {
				return true
			}
		}
		return false
	}

	low := insights.DefaultThresholds()
	low.CPUWarnPct = 60
	c := &Collector{}
	for m := range 5 {
		if round(c, low, 70, m) {
			t.Fatalf("70 %% over 60 %% alerted at minute %d", m)
		}
	}
	if !round(c, low, 70, 5) {
		t.Fatal("70 % for 5 minutes over a 60 % threshold: no alert")
	}

	high := insights.DefaultThresholds()
	high.CPUWarnPct = 90
	c = &Collector{}
	round(c, high, 85, 0) // above the default 80 %, below the user's 90 %
	for m := 1; m < 6; m++ {
		if round(c, high, 95, m) {
			t.Fatalf("alerted %d minutes after crossing 90 %%", m-1)
		}
	}
	if !round(c, high, 95, 6) {
		t.Fatal("95 % for 5 minutes since crossing 90 %: no alert")
	}
}
