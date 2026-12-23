package insights

import (
	"slices"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

func byRule(list []Insight) map[string][]Insight {
	out := map[string][]Insight{}
	for _, i := range list {
		out[i.Rule] = append(out[i.Rule], i)
	}
	return out
}

func kind(k model.TemperatureKind) *model.TemperatureKind { return &k }

func iface(t model.InterfaceType) *model.InterfaceType { return &t }

func TestRules(t *testing.T) {
	now := time.Unix(1_790_000_000, 0).UTC()
	fw := topology.Node{
		ID: "dev:fw", Kind: topology.KindDevice, Role: "firewall", Label: "OPNsense", Online: true, IntegrationID: 2,
		Device: &model.Device{
			CPUPct: model.Ptr(97.0), MemPct: model.Ptr(91.0),
			Firmware: &model.Firmware{UpdateAvailable: model.Ptr(true), Latest: model.Ptr("25.7.1"), Updates: model.Ptr(uint64(12))},
			Storage: []model.Storage{
				{Mount: "/", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(93))},
				{Mount: "/var", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(81))},
				{Mount: "/tmp", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(10))},
			},
			Temperatures: []model.Temperature{
				{Sensor: "CPU 0", Celsius: 72, Kind: kind(model.TemperatureKindCPU)},
				{Sensor: "ada0", Celsius: 90, Kind: kind(model.TemperatureKindDisk)}, // a disk: not the CPU
			},
			Interfaces: []model.Interface{
				{Name: "igc0", SpeedMbps: model.Ptr(uint64(1000)), Up: model.Ptr(true)},
				{Name: "bridge0", SpeedMbps: model.Ptr(uint64(1000)), Type: iface(model.InterfaceTypeBridge)},
			},
		},
		Traffic: map[string]topology.Rate{
			"igc0":    {RxBps: 900_000_000, TxBps: 10, RxErrors: 40, IntervalS: 60},
			"bridge0": {RxBps: 950_000_000}, // not a physical port
		},
	}
	sw := topology.Node{ID: "dev:sw", Kind: topology.KindDevice, Role: "switch", Label: "Switch", Online: false, IntegrationID: 3, Device: &model.Device{}}
	ap := topology.Node{ID: "dev:ap", Kind: topology.KindDevice, Role: "ap", Label: "AP", Online: true, Device: &model.Device{}}
	topo := topology.Topology{
		Nodes: []topology.Node{
			fw, sw, ap,
			{ID: "wan:dev:fw|pppoe0", Kind: topology.KindWAN, Label: "WAN", WAN: &topology.WANLink{
				Interface: "pppoe0", Gateways: []model.Gateway{{Name: "GW", Status: model.GatewayStatusDegraded, LossPct: model.Ptr(12.0)}},
			}},
			{
				ID: "mac:01", Kind: topology.KindClient, Label: "Phone", Online: true, IP: "192.168.1.10", MAC: "aa:00:00:00:00:01",
				ParentID: "dev:ap", SignalDBM: model.Ptr(int64(-81)), SSID: "Home",
			},
			{ID: "mac:02", Kind: topology.KindClient, Label: "TV", Online: true, IP: "192.168.1.10", MAC: "aa:00:00:00:00:02"},
			{ID: "mac:03", Kind: topology.KindClient, Label: "Old", Online: false, IP: "192.168.1.11", MAC: "aa:00:00:00:00:03"},
			{ID: "mac:04", Kind: topology.KindClient, Label: "Old2", Online: true, IP: "192.168.1.11", MAC: "aa:00:00:00:00:04"},
			{ID: "seg:sw|Port 5", Kind: topology.KindSegment, Label: "Unmanaged", ParentID: "dev:sw", Port: "Port 5", MACCount: 4},
			{ID: "lldp:x", Kind: topology.KindUnmanaged, Label: "core-sw", ParentID: "dev:sw", Port: "Port 8"},
		},
		Edges: []topology.Edge{
			{ID: "e1", Source: "dev:fw", Target: "dev:ap", SourcePort: "igc1", SpeedMbps: 100, Kind: topology.EdgeLLDP},
			{ID: "e2", Source: "dev:fw", Target: "dev:sw", SourcePort: "igc0", SpeedMbps: 1000, Kind: topology.EdgeLLDP},
			{ID: "e3", Source: "dev:ap", Target: "mac:01", SpeedMbps: 54, Kind: topology.EdgeWifi},
		},
	}
	got := byRule(Evaluate(Input{
		Topology: topo,
		Integrations: []Integration{
			{ID: 2, Name: "OPNsense", OK: true},
			{ID: 3, Name: "Horaco", OK: false, Error: "timeout", Failures: 2},
			{ID: 4, Name: "Mercusys", OK: false, Error: "login refused", Failures: 3},
		},
		NewDevices: []NewDevice{{NodeID: "mac:02", FirstSeen: now.Add(-time.Hour)}, {NodeID: "mac:04", FirstSeen: now.Add(-48 * time.Hour)}},
		Now:        now,
		History:    History{HighCPU: map[string]time.Time{"dev:fw": now.Add(-CPUHighFor)}},
	}))

	check := func(rule string, n int, sev string) []Insight {
		t.Helper()
		if len(got[rule]) != n {
			t.Fatalf("%s: %d insights, want %d: %+v", rule, len(got[rule]), n, got[rule])
		}
		if n > 0 && sev != "" && got[rule][0].Severity != sev {
			t.Fatalf("%s: severity %s, want %s", rule, got[rule][0].Severity, sev)
		}
		return got[rule]
	}
	if off := check("device_offline", 1, Critical); off[0].NodeID != "dev:sw" || off[0].Params["error"] != "timeout" {
		t.Fatalf("offline: %+v", off)
	}
	// Horaco's failure is the switch being offline; Mercusys has nothing on the map.
	if f := check("integration_failed", 1, Critical); f[0].Params["integration"] != "Mercusys" {
		t.Fatalf("integration: %+v", f)
	}
	check("wan_degraded", 1, Warning)
	if d := check("duplicate_ip", 1, Warning); d[0].Params["ip"] != "192.168.1.10" {
		t.Fatalf("duplicate: %+v", d) // the offline Old does not count
	}
	if u := check("update_pending", 1, Warning); u[0].Params["latest"] != "25.7.1" {
		t.Fatalf("update: %+v", u)
	}
	disks := check("disk_full", 2, "")
	if disks[0].Severity != Critical || disks[0].Params["mount"] != "/" || disks[1].Severity != Warning {
		t.Fatalf("disks: %+v", disks)
	}
	if h := check("hot_cpu", 1, Warning); h[0].Params["celsius"] != 72.0 {
		t.Fatalf("hot: %+v", h)
	}
	check("high_cpu", 1, Critical)
	check("high_memory", 1, Warning)
	if s := check("slow_uplink", 1, Warning); s[0].NodeID != "dev:ap" || s[0].Params["speed_mbps"] != uint64(100) {
		t.Fatalf("slow: %+v", s)
	}
	if e := check("interface_errors", 1, Warning); e[0].Params["iface"] != "igc0" {
		t.Fatalf("errors: %+v", e)
	}
	if w := check("weak_wifi", 1, Warning); w[0].Params["ap"] != "AP" {
		t.Fatalf("wifi: %+v", w)
	}
	if s := check("saturated_link", 1, Warning); s[0].Params["iface"] != "igc0" || s[0].Params["pct"] != 90.0 {
		t.Fatalf("saturated: %+v", s)
	}
	check("unmanaged_switch", 1, Info)
	check("unknown_neighbor", 1, Info)
	if n := check("new_device", 1, Info); n[0].NodeID != "mac:02" || n[0].Params["mac"] != "aa:00:00:00:00:02" {
		t.Fatalf("new: %+v", n)
	}
}

func TestEvaluateOrderAndKeys(t *testing.T) {
	list := Evaluate(Input{
		Topology: topology.Topology{Nodes: []topology.Node{
			{ID: "seg:a", Kind: topology.KindSegment, Label: "a"},
			{ID: "dev:b", Kind: topology.KindDevice, Label: "b", Device: &model.Device{}},
		}},
		Now: time.Unix(0, 0),
	})
	if len(list) != 2 || list[0].Severity != Critical || list[1].Severity != Info {
		t.Fatalf("order: %+v", list)
	}
	if list[0].Key != "device_offline|dev:b" || list[1].Key != "unmanaged_switch|seg:a" {
		t.Fatalf("keys: %+v", list)
	}
	// A quiet network: nothing to say.
	if got := Evaluate(Input{Now: time.Unix(0, 0)}); len(got) != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

// A CPU peak is no alert: only a CPU above the threshold for CPUHighFor is.
func TestHighCPUMustLast(t *testing.T) {
	now := time.Unix(1_790_000_000, 0).UTC()
	topo := topology.Topology{Nodes: []topology.Node{{
		ID: "dev:fw", Kind: topology.KindDevice, Label: "OPNsense", Online: true,
		Device: &model.Device{CPUPct: model.Ptr(96.0)},
	}}}
	eval := func(h History) []Insight {
		return byRule(Evaluate(Input{Topology: topo, Now: now, History: h}))["high_cpu"]
	}
	if got := eval(History{}); len(got) != 0 {
		t.Fatalf("a first reading: %+v", got)
	}
	if got := eval(History{HighCPU: map[string]time.Time{"dev:fw": now.Add(-time.Minute)}}); len(got) != 0 {
		t.Fatalf("a minute: %+v", got)
	}
	if got := eval(History{HighCPU: map[string]time.Time{"dev:fw": now.Add(-CPUHighFor)}}); len(got) != 1 || got[0].Severity != Critical {
		t.Fatalf("five minutes: %+v", got)
	}
}

// TestOneFailedRoundIsNoAlertYet: a device whose integration failed once is
// offline on the map, but told only from the second failed round in a row.
func TestOneFailedRoundIsNoAlertYet(t *testing.T) {
	topo := topology.Topology{Nodes: []topology.Node{
		{ID: "dev:ap", Kind: topology.KindDevice, Label: "Halo", IntegrationID: 7, Device: &model.Device{Key: "ap"}},
	}}
	for failures, want := range []int{0, 0, 1, 1} {
		got := byRule(Evaluate(Input{Topology: topo, Integrations: []Integration{
			{ID: 7, Name: "Mercusys", OK: failures == 0, Error: "cut short", Failures: failures},
		}}))
		if len(got["device_offline"]) != want && failures > 0 {
			t.Fatalf("%d failed rounds: %+v", failures, got["device_offline"])
		}
	}
	got := byRule(Evaluate(Input{Integrations: []Integration{{ID: 8, Name: "New", Error: "refused", Failures: 1}}}))
	if len(got["integration_failed"]) != 0 {
		t.Fatalf("an integration that failed once: %+v", got["integration_failed"])
	}
}

// TestOfflineDeviceThatMoved: DHCP gave the device another address; its alert
// says where it answers now, for the button that updates the integration.
func TestOfflineDeviceThatMoved(t *testing.T) {
	topo := topology.Topology{Nodes: []topology.Node{
		{ID: "dev:sw", Kind: topology.KindDevice, Label: "Horaco", IntegrationID: 3, IP: "192.168.1.110", Device: &model.Device{}},
		{ID: "dev:ap", Kind: topology.KindDevice, Label: "AP", IntegrationID: 4, IP: "192.168.1.30", Device: &model.Device{}},
	}}
	got := byRule(Evaluate(Input{
		Topology: topo,
		Integrations: []Integration{
			{ID: 3, Name: "Horaco", Error: "no route to host", Failures: 2},
			{ID: 4, Name: "Mercusys", Error: "timeout", Failures: 2},
			{ID: 5, Name: "OPNsense", Error: "timeout", Failures: 2},
		},
		Moved: map[int64]Moved{
			3: {NodeID: "dev:sw", From: "192.168.1.96", To: "192.168.1.110"},
			5: {NodeID: "dev:gone", From: "192.168.1.1", To: "192.168.1.2"},
		},
	}))
	off := map[string]Insight{}
	for _, a := range got["device_offline"] {
		off[a.NodeID] = a
	}
	sw := off["dev:sw"].Params
	if sw["moved_from"] != "192.168.1.96" || sw["moved_to"] != "192.168.1.110" || sw["integration_id"] != int64(3) || sw["error"] != "no route to host" {
		t.Fatalf("moved switch: %+v", sw)
	}
	if ap := off["dev:ap"].Params; ap["moved_to"] != nil || ap["integration_id"] != nil {
		t.Fatalf("an access point that did not move: %+v", ap)
	}
	f := got["integration_failed"]
	if len(f) != 1 || f[0].Params["moved_from"] != "192.168.1.1" || f[0].Params["moved_to"] != "192.168.1.2" {
		t.Fatalf("integration: %+v", f)
	}
}

// TestOfflineOncePerHost: when an integration fails, everything it reported
// goes offline at once. Only the device at the top says so; the networks and
// containers below it (same integration, also offline) stay quiet.
func TestOfflineOncePerHost(t *testing.T) {
	dev := func(id, parent string, integration int64) topology.Node {
		return topology.Node{ID: id, Kind: topology.KindDevice, Label: id, ParentID: parent, IntegrationID: integration, Device: &model.Device{}}
	}
	topo := topology.Topology{Nodes: []topology.Node{
		dev("dev:router", "", 1),
		dev("dev:vps", "dev:router", 2),
		dev("dev:vps:net:app", "dev:vps", 2),
		dev("dev:vps:app", "dev:vps:net:app", 2),
		dev("dev:switch", "dev:router", 3), // its own integration, under a healthy one
	}}
	topo.Nodes[0].Online = true
	got := byRule(Evaluate(Input{Topology: topo, Integrations: []Integration{
		{ID: 1, OK: true},
		{ID: 2, Error: "unreachable", Failures: 3},
		{ID: 3, Error: "timeout", Failures: 3},
	}}))
	var ids []string
	for _, a := range got["device_offline"] {
		ids = append(ids, a.NodeID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"dev:switch", "dev:vps"}) {
		t.Fatalf("offline alerts for %v, want [dev:switch dev:vps]", ids)
	}
}

// TestOfflineChildAlreadyOpen: a host merged with another source stayed online
// while its containers already alerted; when the host goes offline too, their
// open alerts must stay (no "Resolved" while still down), and the host opens
// its own.
func TestOfflineChildAlreadyOpen(t *testing.T) {
	dev := func(id, parent string) topology.Node {
		return topology.Node{ID: id, Kind: topology.KindDevice, Label: id, ParentID: parent, IntegrationID: 2, Device: &model.Device{}}
	}
	topo := topology.Topology{Nodes: []topology.Node{
		dev("dev:vps", ""),
		dev("dev:vps:net:app", "dev:vps"),
		dev("dev:vps:app", "dev:vps:net:app"),
		dev("dev:vps:db", "dev:vps:net:app"), // went down with the host
	}}
	got := byRule(Evaluate(Input{
		Topology:     topo,
		Integrations: []Integration{{ID: 2, Error: "unreachable", Failures: 3}},
		Open:         map[string]bool{"device_offline|dev:vps:net:app": true, "device_offline|dev:vps:app": true},
	}))
	var ids []string
	for _, a := range got["device_offline"] {
		ids = append(ids, a.NodeID)
	}
	slices.Sort(ids)
	if want := []string{"dev:vps", "dev:vps:app", "dev:vps:net:app"}; !slices.Equal(ids, want) {
		t.Fatalf("offline alerts for %v, want %v", ids, want)
	}
}

// TestStoppedGuestRaisesNoOfflineAlert: a VM its hypervisor reports stopped
// was shut down on purpose; neither it nor what hangs below it, offline with
// it (an integration inside the VM that fails now, its container networks and
// containers), alerts. A guest that is offline without being stopped still
// does.
func TestStoppedGuestRaisesNoOfflineAlert(t *testing.T) {
	dev := func(id string, integration int64) topology.Node {
		return topology.Node{ID: id, Kind: topology.KindDevice, Label: id, IntegrationID: integration, Device: &model.Device{}}
	}
	topo := topology.Topology{
		Nodes: []topology.Node{
			dev("dev:pve", 1),
			dev("dev:games", 2),     // the Docker integration inside the VM leads its report
			dev("dev:games:net", 2), // linked, not parented, as managed devices are
			dev("dev:games:app", 2),
			dev("dev:lost", 1), // offline without being stopped
		},
		Edges: []topology.Edge{
			{ID: "e1", Source: "dev:pve", Target: "dev:games"},
			{ID: "e2", Source: "dev:games", Target: "dev:games:net"},
			{ID: "e3", Source: "dev:games:net", Target: "dev:games:app"},
			{ID: "e4", Source: "dev:pve", Target: "dev:lost"},
		},
	}
	topo.Nodes[0].Online = true
	topo.Nodes[1].Stopped = true
	got := byRule(Evaluate(Input{Topology: topo, Integrations: []Integration{
		{ID: 1, OK: true},
		{ID: 2, Name: "Docker", Error: "unreachable", Failures: 3},
	}}))
	var ids []string
	for _, a := range got["device_offline"] {
		ids = append(ids, a.NodeID)
	}
	if !slices.Equal(ids, []string{"dev:lost"}) {
		t.Fatalf("offline alerts for %v, want [dev:lost]", ids)
	}
	if f := got["integration_failed"]; len(f) != 0 {
		t.Fatalf("integration failed: %+v", f)
	}
}
