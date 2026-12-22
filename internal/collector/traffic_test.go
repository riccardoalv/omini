package collector

import (
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

func snapshot(at time.Time, rx, tx uint64, ok bool) store.Snapshot {
	return store.Snapshot{
		IntegrationID: 2, CollectedAt: at, OK: ok,
		Devices: []model.Device{{
			Key: "58:9c:fc:00:00:01", Name: "fw",
			Interfaces: []model.Interface{
				{Name: "re0", RxBytes: model.Ptr(rx), TxBytes: model.Ptr(tx)},
				{Name: "vtnet0"}, // no counters
			},
		}},
	}
}

func TestTrafficRatesBetweenCollections(t *testing.T) {
	m := newTrafficMeter()
	t0 := time.Unix(1_790_000_000, 0)
	topo := func() topology.Topology {
		tp := topology.Topology{Nodes: []topology.Node{{ID: "dev:58:9c:fc:00:00:01", Kind: topology.KindDevice}}}
		m.attach(&tp)
		return tp
	}

	m.observe(snapshot(t0, 1_000_000, 500_000, true), time.Minute/2)
	if tr := topo().Nodes[0].Traffic; tr != nil {
		t.Fatalf("one collection gives no rate yet: %v", tr)
	}

	// 60 s later: 75 MB received, 7.5 MB sent → 10 Mbit/s and 1 Mbit/s.
	m.observe(snapshot(t0.Add(time.Minute), 76_000_000, 8_000_000, true), time.Minute/2)
	r := topo().Nodes[0].Traffic["re0"]
	if r.RxBps != 10_000_000 || r.TxBps != 1_000_000 {
		t.Fatalf("rate = %+v", r)
	}
	if _, ok := topo().Nodes[0].Traffic["vtnet0"]; ok {
		t.Fatal("interfaces without counters have no rate")
	}

	// Counters reset (reboot): no rate for one round instead of a huge one.
	m.observe(snapshot(t0.Add(2*time.Minute), 10, 10, true), time.Minute/2)
	if _, ok := topo().Nodes[0].Traffic["re0"]; ok {
		t.Fatal("a counter reset must not give a rate")
	}

	// A failed collection clears the rates: the data is stale.
	m.observe(snapshot(t0.Add(3*time.Minute), 20, 20, true), time.Minute/2)
	m.observe(snapshot(t0.Add(4*time.Minute), 0, 0, false), time.Minute/2)
	if tr := topo().Nodes[0].Traffic; tr != nil {
		t.Fatalf("stale rates: %v", tr)
	}
}

func TestInterfaceErrorsBetweenCollections(t *testing.T) {
	m := newTrafficMeter()
	t0 := time.Unix(1_790_000_000, 0)
	snap := func(at time.Time, rxErr uint64) store.Snapshot {
		s := snapshot(at, 1000, 1000, true)
		s.Devices[0].Interfaces[0].RxErrors = model.Ptr(rxErr)
		s.Devices[0].Interfaces[0].TxErrors = model.Ptr(uint64(3))
		return s
	}
	m.observe(snap(t0, 40), time.Minute/2)
	m.observe(snap(t0.Add(time.Minute), 52), time.Minute/2)
	tp := topology.Topology{Nodes: []topology.Node{{ID: "dev:58:9c:fc:00:00:01", Kind: topology.KindDevice}}}
	m.attach(&tp)
	if r := tp.Nodes[0].Traffic["re0"]; r.RxErrors != 12 || r.TxErrors != 0 || r.IntervalS != 60 {
		t.Fatalf("errors during the interval: %+v", r)
	}
}

// A 100 Mbit/s port cannot carry 1.8 Gbit/s: such a jump is a counter
// glitch, not traffic, and gives no rate (no "1800 % saturated" alert).
func TestImpossibleRateIsDiscarded(t *testing.T) {
	m := newTrafficMeter()
	t0 := time.Unix(1_790_000_000, 0)
	snap := func(at time.Time, rx uint64) store.Snapshot {
		return store.Snapshot{IntegrationID: 2, CollectedAt: at, OK: true, Devices: []model.Device{{
			Key: "sw", Name: "sw",
			Interfaces: []model.Interface{{Name: "Port 1", SpeedMbps: model.Ptr(uint64(100)), RxBytes: model.Ptr(rx), TxBytes: model.Ptr(uint64(0))}},
		}}}
	}
	m.observe(snap(t0, 0), time.Minute/2)
	m.observe(snap(t0.Add(time.Minute), 13_500_000_000), time.Minute/2) // 1.8 Gbit/s over a minute
	tp := topology.Topology{Nodes: []topology.Node{{ID: "dev:sw", Kind: topology.KindDevice, Device: &model.Device{Key: "sw"}}}}
	m.attach(&tp)
	if _, ok := tp.Nodes[0].Traffic["Port 1"]; ok {
		t.Fatalf("an impossible rate was kept: %+v", tp.Nodes[0].Traffic)
	}
	// A plausible minute after it is measured again (50 Mbit/s).
	m.observe(snap(t0.Add(2*time.Minute), 13_500_000_000+375_000_000), time.Minute/2)
	tp = topology.Topology{Nodes: []topology.Node{{ID: "dev:sw", Kind: topology.KindDevice, Device: &model.Device{Key: "sw"}}}}
	m.attach(&tp)
	if r := tp.Nodes[0].Traffic["Port 1"]; r.RxBps != 50_000_000 {
		t.Fatalf("plausible rate: %+v", tp.Nodes[0].Traffic)
	}
}

// At 15 s rounds the errors are counted over each round as long as it is; a
// refresh 2 seconds after a round is too short to judge: it reports the last
// round's errors (an alert open stays open, a closed one stays closed) and
// the next round counts over the whole time since.
func TestInterfaceErrorsSkipARefreshRightAfterARound(t *testing.T) {
	m := newTrafficMeter()
	t0 := time.Unix(1_790_000_000, 0)
	window := 15 * time.Second / 2 // half a 15 s round
	snap := func(at time.Duration, rxErr uint64) store.Snapshot {
		s := snapshot(t0.Add(at), 1000, 1000, true)
		s.Devices[0].Interfaces[0].RxErrors = model.Ptr(rxErr)
		return s
	}
	rate := func() topology.Rate {
		tp := topology.Topology{Nodes: []topology.Node{{ID: "dev:58:9c:fc:00:00:01", Kind: topology.KindDevice}}}
		m.attach(&tp)
		return tp.Nodes[0].Traffic["re0"]
	}
	m.observe(snap(0, 100), window)
	m.observe(snap(15*time.Second, 106), window)
	if r := rate(); r.RxErrors != 6 || r.IntervalS != 15 {
		t.Fatalf("a 15 s round: %+v", r)
	}
	// The refresh: no new error in 2 seconds is no healed cable.
	m.observe(snap(17*time.Second, 106), window)
	if r := rate(); r.RxErrors != 6 || r.IntervalS != 15 {
		t.Fatalf("the refresh judged its 2 seconds: %+v", r)
	}
	// The next round counts since the last one judged: 15 seconds.
	m.observe(snap(30*time.Second, 113), window)
	if r := rate(); r.RxErrors != 7 || r.IntervalS != 15 {
		t.Fatalf("after the refresh: %+v", r)
	}
	// Counters reset (a reboot): no errors until a window is judged again.
	m.observe(snap(45*time.Second, 2), window)
	if r := rate(); r.RxErrors != 0 {
		t.Fatalf("after a reset: %+v", r)
	}
	m.observe(snap(60*time.Second, 5), window)
	if r := rate(); r.RxErrors != 3 || r.IntervalS != 15 {
		t.Fatalf("after a reset, a round: %+v", r)
	}
}
