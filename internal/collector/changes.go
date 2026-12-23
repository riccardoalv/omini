package collector

import (
	"time"

	"github.com/riccardoalv/omini/internal/insights"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/plugins"
	"github.com/riccardoalv/omini/internal/topology"
)

// changeTracker remembers, between rounds, what the alerts need to see change:
// ports going up and down, devices restarting.
type changeTracker struct {
	up      map[string]bool        // "node|iface" → up at the last round
	flaps   map[string][]time.Time // "node|iface" → when it changed state
	uptime  map[string]uint64      // node → uptime at the last round
	reboots map[string]time.Time   // node → when it restarted
	roots   map[string]string      // node → spanning tree root at the last round
	moved   map[string]insights.RootChange
	vpn     map[string]time.Time // "node|peer" → when it was last seen connected
	cpu     map[string]time.Time // node → since when its CPU is above the warning threshold
	// loops: candidates of a client learned on two edge ports, see observeLoops.
	loops map[string]loopSeen
	// toggled: "node|iface" → when Omini last enabled or disabled the port; its
	// ups and downs in the hour after are Omini's, not a flapping link.
	toggled map[string]time.Time
}

// observeChanges compares this round with the last one: a port that changed
// state counts as a flap (kept an hour), a device whose uptime went back
// restarted (kept RebootWindow), and a CPU above the warning threshold the
// user set (th) is timed.
func (c *Collector) observeChanges(topo topology.Topology, now time.Time, th insights.Thresholds) insights.History {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &c.changes
	if t.up == nil {
		t.up, t.flaps = map[string]bool{}, map[string][]time.Time{}
		t.uptime, t.reboots = map[string]uint64{}, map[string]time.Time{}
		t.roots, t.moved = map[string]string{}, map[string]insights.RootChange{}
	}
	if t.vpn == nil {
		t.vpn = map[string]time.Time{}
	}
	if t.cpu == nil {
		t.cpu = map[string]time.Time{}
	}
	busy := map[string]bool{}
	for _, n := range topo.Nodes {
		if n.Kind != topology.KindDevice || n.Device == nil || !n.Online {
			continue
		}
		if c := n.Device.CPUPct; c != nil && *c > th.CPUWarnPct {
			busy[n.ID] = true
			if _, ok := t.cpu[n.ID]; !ok {
				t.cpu[n.ID] = now
			}
		}
		for _, i := range n.Device.Interfaces {
			if i.Up == nil || (i.Type != nil && *i.Type != model.InterfaceTypeEthernet) {
				continue
			}
			key := n.ID + "|" + i.Name
			if was, ok := t.up[key]; ok && was != *i.Up && !t.byOmini(key, now) {
				t.flaps[key] = append(t.flaps[key], now)
			}
			t.up[key] = *i.Up
		}
		if root := model.Deref(n.Device.StpRoot); root != "" {
			if was, ok := t.roots[n.ID]; ok && was != root {
				t.moved[n.ID] = insights.RootChange{From: was, To: root, At: now}
			}
			t.roots[n.ID] = root
		}
		for _, p := range n.Device.VpnPeers {
			if model.Deref(p.Connected) {
				t.vpn[n.ID+"|"+p.Name] = now
			}
		}
		if u := n.Device.UptimeS; u != nil {
			if was, ok := t.uptime[n.ID]; ok && *u < was {
				t.reboots[n.ID] = now.Add(-time.Duration(*u) * time.Second)
			}
			t.uptime[n.ID] = *u
		}
	}
	h := insights.History{
		Flaps: map[string]int{}, Reboots: map[string]time.Time{}, RootChanges: map[string]insights.RootChange{},
		VPNConnected: map[string]time.Time{}, HighCPU: map[string]time.Time{},
	}
	for id, since := range t.cpu {
		if !busy[id] {
			delete(t.cpu, id) // a reading below, or offline: it starts over
			continue
		}
		h.HighCPU[id] = since
	}
	for key, at := range t.vpn {
		if now.Sub(at) > insights.VPNWindow {
			delete(t.vpn, key)
			continue
		}
		h.VPNConnected[key] = at
	}
	for id, m := range t.moved {
		if now.Sub(m.At) > insights.RebootWindow {
			delete(t.moved, id)
			continue
		}
		h.RootChanges[id] = m
	}
	for key, times := range t.flaps {
		kept := times[:0]
		for _, at := range times {
			if now.Sub(at) <= time.Hour {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(t.flaps, key)
			continue
		}
		t.flaps[key] = kept
		h.Flaps[key] = len(kept)
	}
	for id, at := range t.reboots {
		if now.Sub(at) > insights.RebootWindow {
			delete(t.reboots, id)
			continue
		}
		h.Reboots[id] = at
	}
	return h
}

// portToggled records that Omini enabled or disabled a port now.
func (c *Collector) portToggled(node, port string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.changes.toggled == nil {
		c.changes.toggled = map[string]time.Time{}
	}
	c.changes.toggled[node+"|"+port] = c.opts.Now()
}

// byOmini reports whether Omini enabled or disabled the port within the hour
// (and forgets older toggles).
func (t *changeTracker) byOmini(key string, now time.Time) bool {
	at, ok := t.toggled[key]
	if ok && now.Sub(at) > time.Hour {
		delete(t.toggled, key)
		return false
	}
	return ok
}

// detectors: what each integration of the plugin store can read, by the
// identification of the devices (catalog "detect").
func detectors() []insights.Detector {
	var out []insights.Detector
	for _, e := range plugins.Catalog() {
		if e.Detect == nil {
			continue
		}
		out = append(out, insights.Detector{
			Type: e.ID, Name: e.Name, Products: e.Detect.Products, Brands: e.Detect.Brands, OS: e.Detect.OS,
		})
	}
	return out
}

// loopSeen is a candidate of a client learned on two edge ports of a switch
// (insights.ClientLoops): the switch's collection it was last seen in, and in
// how many collections in a row.
type loopSeen struct {
	at     time.Time
	rounds int
}

// observeLoops counts, for each candidate of a client learned on two edge
// ports of a switch, the collections of that switch in a row that show it.
// The map is rebuilt more often than devices are read (a change, a refresh):
// only a new, successful collection of the switch's integration counts.
func (c *Collector) observeLoops(topo topology.Topology, statuses []Status) map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &c.changes
	if t.loops == nil {
		t.loops = map[string]loopSeen{}
	}
	integration := map[string]int64{}
	for _, n := range topo.Nodes {
		integration[n.ID] = n.IntegrationID
	}
	byID := map[int64]Status{}
	for _, s := range statuses {
		byID[s.IntegrationID] = s
	}
	now := insights.ClientLoops(topo)
	for key := range t.loops {
		if _, ok := now[key]; !ok {
			delete(t.loops, key) // gone: it starts over
		}
	}
	out := map[string]int{}
	for key, node := range now {
		s, ok := byID[integration[node]]
		seen := t.loops[key]
		if ok && s.OK && !s.CollectedAt.Equal(seen.at) {
			seen = loopSeen{at: s.CollectedAt, rounds: seen.rounds + 1}
		}
		t.loops[key] = seen
		out[key] = seen.rounds
	}
	return out
}
