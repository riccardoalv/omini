// Package insights finds what is wrong (or worth knowing) on the network: each
// rule is a pure function of the topology. The collector stores the result as
// alerts, opened when an insight appears and resolved when it is gone.
package insights

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// Severities, most urgent first.
const (
	Critical = "critical"
	Warning  = "warning"
	Info     = "info"
)

// Thresholds of the rules. Those in Thresholds are the defaults the user
// may change (Input.Thresholds); the others are fixed.
const (
	DiskWarnPct     = 80.0
	DiskCritPct     = 90.0
	CPUTempWarnC    = 70.0
	CPUTempCritC    = 85.0
	CPUWarnPct      = 80.0
	CPUCritPct      = 95.0
	MemWarnPct      = 90.0
	WeakSignalDBM   = -75
	SaturatedRatio  = 0.8
	SlowUplinkMbps  = 1000
	NewDeviceWindow = 24 * time.Hour
	// CPUHighFor is how long the CPU must stay above CPUWarnPct to alert: a
	// reading is one instant, and a router reloading a service peaks for
	// seconds.
	CPUHighFor = 5 * time.Minute
)

// Insight is one finding. Key identifies it across runs (rule + subject), so
// it is opened once and resolved when the rule stops finding it. Params carry
// the values the UI needs to describe it (texts are translated there).
type Insight struct {
	Key      string         `json:"key"`
	Rule     string         `json:"rule"`
	Severity string         `json:"severity"`
	NodeID   string         `json:"node_id,omitempty"`
	Params   map[string]any `json:"params"`
	// Involves are other nodes the insight is about besides NodeID: the
	// device whose port a link alert names (the link's upstream end). Muting
	// any of them silences it. Not stored.
	Involves []string `json:"-"`
}

// Integration is the outcome of an integration's last collection.
type Integration struct {
	ID    int64
	Name  string
	OK    bool
	Error string
	// Failures is how many rounds in a row it failed: one failed round (a
	// device busy for a moment) is no alert yet.
	Failures int
}

// FailedRounds is how many rounds in a row an integration fails before its
// devices are reported offline (they show offline on the map at once).
const FailedRounds = 2

// failing reports whether an integration failed long enough to be told.
func (it Integration) failing() bool { return !it.OK && it.Failures >= FailedRounds }

// NewDevice is a device seen for the first time recently.
type NewDevice struct {
	NodeID    string
	FirstSeen time.Time
}

// Input is everything the rules look at.
type Input struct {
	Topology     topology.Topology
	Integrations []Integration
	NewDevices   []NewDevice
	Now          time.Time
	History      History
	// Detectors are what each known integration can read; Configured the
	// integration types already set up.
	Detectors  []Detector
	Configured map[string]bool
	// DiscoveryLimited: what the network scan cannot do where Omini runs.
	DiscoveryLimited []string
	// ConfigChanged: devices whose configuration changed without Omini
	// recently (a new backup version Omini did not cause), and when.
	ConfigChanged map[string]time.Time
	// Vlans is the network's VLAN catalog, by id (nil before it exists).
	Vlans map[uint16]string
	// Core are the built-in integrations (network scan, nmap...): a device only
	// they report is not read by an integration of its own yet.
	Core map[int64]bool
	// Flows: what the traffic flows showed (nil without the flow collector).
	Flows *Flows
	// SlowDNS: how many checks in a row each DNS server answered slowly.
	SlowDNS map[string]int
	// Omini is the node of the machine Omini runs on ("" when not found).
	Omini string
	// Moved: failing integrations whose device answers at another address
	// now (DHCP gave it another one), by integration id.
	Moved map[int64]Moved
	// Thresholds the user set (nil: DefaultThresholds).
	Thresholds *Thresholds
	// Open are the keys of the alerts already open before this evaluation.
	Open map[string]bool
	// Muted are the nodes the user muted (only those muted now): their
	// alerts are not raised (see Silenced).
	Muted map[string]bool
}

// Moved is a device its integration cannot reach at the configured address
// while the network (a router's ARP or DHCP leases) sees it at another one.
type Moved struct {
	NodeID string
	From   string // the address in the integration's settings
	To     string // where the device answers now
}

// Events are rules about something that happened (a restart, a device that
// joined), not a problem that goes on: their alert ends after a while, and
// that end is no news (it is never notified as resolved).
var Events = map[string]bool{"device_rebooted": true, "new_device": true, "new_devices_burst": true}

// Rule is one check.
type Rule func(in Input, idx index) []Insight

// Rules are every check, in no particular order.
var Rules = map[string]Rule{
	"device_offline":     deviceOffline,
	"integration_failed": integrationFailed,
	"wan_status":         wanStatus,
	"duplicate_ip":       duplicateIP,
	"update_pending":     updatePending,
	"disk_full":          diskFull,
	"hot_cpu":            hotCPU,
	"high_cpu":           highCPU,
	"high_memory":        highMemory,
	"slow_uplink":        slowUplink,
	"interface_errors":   interfaceErrors,
	"weak_wifi":          weakWifi,
	"saturated_link":     saturatedLink,
	"unmanaged_switch":   unmanagedSwitch,
	"unknown_neighbor":   unknownNeighbor,
	"new_device":         newDevice,
}

type index struct {
	byID map[string]*topology.Node
}

func (x index) label(id string) string {
	if n := x.byID[id]; n != nil {
		return n.Label
	}
	return id
}

// Evaluate runs every rule, leaving out the alert types the user turned off
// (Thresholds.DisabledRules) and the alerts of muted devices (Input.Muted).
// The result is sorted by severity, then key.
func Evaluate(in Input) []Insight {
	out, _ := EvaluateSplit(in)
	return out
}

// EvaluateSplit runs every rule and splits what they found: the insights to
// raise, sorted by severity then key, and those silenced (a type turned off,
// a muted device; see Silenced), which are neither raised nor notified.
func EvaluateSplit(in Input) (raised, silenced []Insight) {
	idx := newIndex(in.Topology)
	raised = []Insight{}
	for _, r := range Rules {
		for _, f := range r(in, idx) {
			if in.silenced(f, idx) {
				silenced = append(silenced, f)
			} else {
				raised = append(raised, f)
			}
		}
	}
	rank := map[string]int{Critical: 0, Warning: 1, Info: 2}
	slices.SortFunc(raised, func(a, b Insight) int {
		return cmp.Or(cmp.Compare(rank[a.Severity], rank[b.Severity]), strings.Compare(a.Key, b.Key))
	})
	return raised, silenced
}

func newIndex(topo topology.Topology) index {
	idx := index{byID: map[string]*topology.Node{}}
	for i := range topo.Nodes {
		idx.byID[topo.Nodes[i].ID] = &topo.Nodes[i]
	}
	return idx
}

// Silenced reports whether an alert of this rule about this node is not to
// be raised nor notified: its type is turned off, or the node is muted (an
// app is muted with the device it runs on).
func (in Input) Silenced(rule, nodeID string) bool {
	return in.silencedAbout(rule, []string{nodeID}, newIndex(in.Topology))
}

func (in Input) silenced(f Insight, idx index) bool {
	return in.silencedAbout(f.Rule, append([]string{f.NodeID}, f.Involves...), idx)
}

func (in Input) silencedAbout(rule string, nodes []string, idx index) bool {
	if in.thresholds().Disabled(rule) {
		return true
	}
	if len(in.Muted) == 0 {
		return false
	}
	for _, id := range nodes {
		if id == "" {
			continue
		}
		if in.Muted[id] {
			return true
		}
		// A web app on a device is part of it.
		if n := idx.byID[id]; n != nil && n.Kind == topology.KindApp && in.Muted[n.ParentID] {
			return true
		}
	}
	return false
}

func node(rule, severity string, n *topology.Node, subject string, params map[string]any) Insight {
	key := rule + "|" + n.ID
	if subject != "" {
		key += "|" + subject
	}
	if params == nil {
		params = map[string]any{}
	}
	params["node"] = n.Label
	return Insight{Key: key, Rule: rule, Severity: severity, NodeID: n.ID, Params: params}
}

// devices are the managed devices (with collected data) of the map.
func devices(in Input) []*topology.Node {
	var out []*topology.Node
	for i := range in.Topology.Nodes {
		if n := &in.Topology.Nodes[i]; n.Kind == topology.KindDevice && n.Device != nil {
			out = append(out, n)
		}
	}
	return out
}

func deviceOffline(in Input, idx index) []Insight {
	errs := map[int64]string{}
	waiting := map[int64]bool{} // failed, but not for long enough yet
	for _, it := range in.Integrations {
		if it.failing() {
			errs[it.ID] = it.Error
		} else if !it.OK {
			waiting[it.ID] = true
		}
	}
	moved := map[string]int64{}
	for id, m := range in.Moved {
		moved[m.NodeID] = id
	}
	// Where each device hangs: managed devices carry only their link (upstream
	// first), not a parent.
	up := map[string]string{}
	for _, e := range in.Topology.Edges {
		if _, ok := up[e.Target]; !ok && e.Kind != topology.EdgeVPN {
			up[e.Target] = e.Source
		}
	}
	var out []Insight
	for _, n := range devices(in) {
		// A guest its hypervisor reports stopped was switched off on purpose
		// (the user shut it down): offline on the map, but nothing went wrong;
		// nor did anything below it (an integration inside the guest, its
		// containers).
		if n.Online || waiting[n.IntegrationID] || inStoppedGuest(n, idx, up) {
			continue
		}
		// Below an offline parent of the same integration the parent speaks for
		// it, unless its own alert is already open (it went down first, while
		// the parent stayed online through another source): resolving that one
		// would tell it is back while it is still down.
		if underOfflineParent(n, idx) && !in.Open["device_offline|"+n.ID] {
			continue
		}
		p := map[string]any{}
		if e := errs[n.IntegrationID]; e != "" {
			p["error"] = e
		}
		if id, ok := moved[n.ID]; ok {
			movedParams(p, id, in.Moved[id])
		}
		out = append(out, node("device_offline", Critical, n, "", p))
	}
	return out
}

// underOfflineParent: the device hangs below an offline device of the same
// integration (a container network or container below its host). When the
// integration fails they all go offline together; the top one says so.
func underOfflineParent(n *topology.Node, idx index) bool {
	p := idx.byID[n.ParentID]
	return p != nil && p.Kind == topology.KindDevice && p.Device != nil &&
		!p.Online && p.IntegrationID == n.IntegrationID
}

// inStoppedGuest: the device is a guest reported stopped, or hangs below one
// through offline devices (a container network and containers in a VM that
// is shut down).
func inStoppedGuest(n *topology.Node, idx index, up map[string]string) bool {
	for range 32 { // deep enough for any real nesting, and no endless loop
		if n == nil || n.Kind != topology.KindDevice || n.Online {
			return false
		}
		if n.Stopped {
			return true
		}
		n = idx.byID[cmp.Or(n.ParentID, up[n.ID])]
	}
	return false
}

// movedParams tell where a device its integration cannot reach answers now,
// and which integration to give that address (the alert's button).
func movedParams(p map[string]any, integration int64, m Moved) {
	p["moved_from"], p["moved_to"], p["integration_id"] = m.From, m.To, integration
}

// integrationFailed reports integrations that fail and have no device on the
// map (else the device is reported offline, with the error).
func integrationFailed(in Input, _ index) []Insight {
	shown := map[int64]bool{}
	for _, n := range devices(in) {
		shown[n.IntegrationID] = true
	}
	var out []Insight
	for _, it := range in.Integrations {
		if !it.failing() || shown[it.ID] {
			continue
		}
		p := map[string]any{"integration": it.Name, "integration_id": it.ID, "error": it.Error}
		if m, ok := in.Moved[it.ID]; ok {
			movedParams(p, it.ID, m)
		}
		out = append(out, Insight{
			Key: fmt.Sprintf("integration_failed|%d", it.ID), Rule: "integration_failed", Severity: Critical,
			Params: p,
		})
	}
	return out
}

// wanStatus reports internet uplinks whose gateway is down (critical) or
// degraded (warning). A gateway not tied by name to one of its router's WAN
// interfaces (no WAN node carries it) is told on the router itself.
func wanStatus(in Input, _ index) []Insight {
	var out []Insight
	gateway := func(n *topology.Node, g model.Gateway) {
		p := map[string]any{"gateway": g.Name}
		if g.LossPct != nil {
			p["loss_pct"] = *g.LossPct
		}
		if g.RttMs != nil {
			p["rtt_ms"] = *g.RttMs
		}
		switch g.Status {
		case model.GatewayStatusDown:
			out = append(out, node("wan_down", Critical, n, g.Name, p))
		case model.GatewayStatusDegraded:
			out = append(out, node("wan_degraded", Warning, n, g.Name, p))
		}
	}
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if n.Kind != topology.KindWAN || n.WAN == nil {
			continue
		}
		for _, g := range n.WAN.Gateways {
			gateway(n, g)
		}
	}
	for _, n := range devices(in) {
		wan, told := map[string]bool{}, map[string]bool{}
		var gateways []model.Gateway
		for _, r := range n.Reports {
			if r.Device == nil {
				continue
			}
			for _, i := range r.Device.Interfaces {
				if model.Deref(i.Wan) {
					wan[i.Name] = true
				}
			}
			gateways = append(gateways, r.Device.Gateways...)
		}
		if len(n.Reports) == 0 {
			for _, i := range n.Device.Interfaces {
				if model.Deref(i.Wan) {
					wan[i.Name] = true
				}
			}
			gateways = n.Device.Gateways
		}
		for _, g := range gateways {
			if wan[model.Deref(g.Interface)] || told[g.Name] {
				continue // a WAN node's (or a nested router's, behind another one)
			}
			told[g.Name] = true
			gateway(n, g)
		}
	}
	return out
}

func duplicateIP(in Input, idx index) []Insight {
	byIP := map[string][]*topology.Node{}
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if !n.Online || n.MAC == "" || (n.Kind != topology.KindClient && n.Kind != topology.KindDevice) {
			continue
		}
		if n.IP != "" {
			byIP[n.IP] = append(byIP[n.IP], n)
		}
		// A client's global IPv6 addresses too (NDP, DHCPv6): never link-local
		// ones (fe80::1 is on many machines), nor a device's own interface
		// addresses (a router pair shares its virtual ones).
		if n.Kind == topology.KindClient {
			for _, ip := range topology.GlobalIPv6(n.IPs6) {
				if ip != n.IP {
					byIP[ip] = append(byIP[ip], n)
				}
			}
		}
	}
	var out []Insight
	for ip, nodes := range byIP {
		macs := map[string]bool{}
		for _, n := range nodes {
			macs[strings.ToLower(n.MAC)] = true
		}
		if len(macs) < 2 {
			continue
		}
		slices.SortFunc(nodes, func(a, b *topology.Node) int { return strings.Compare(a.ID, b.ID) })
		names := make([]string, 0, len(nodes))
		for _, n := range nodes {
			names = append(names, idx.label(n.ID)+" ("+n.MAC+")")
		}
		out = append(out, Insight{
			Key: "duplicate_ip|" + ip, Rule: "duplicate_ip", Severity: Warning, NodeID: nodes[0].ID,
			Params: map[string]any{"ip": ip, "devices": strings.Join(names, ", ")},
		})
	}
	return out
}

func updatePending(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		f := n.Device.Firmware
		if f == nil || f.UpdateAvailable == nil || !*f.UpdateAvailable {
			continue
		}
		p := map[string]any{}
		if f.Current != nil {
			p["current"] = *f.Current
		}
		if f.Latest != nil {
			p["latest"] = *f.Latest
		}
		if f.Updates != nil {
			p["updates"] = *f.Updates
		}
		if f.NeedsReboot != nil && *f.NeedsReboot {
			p["reboot"] = true
		}
		out = append(out, node("update_pending", Warning, n, "", p))
	}
	return out
}

func diskFull(in Input, _ index) []Insight {
	th := in.thresholds()
	var out []Insight
	for _, n := range devices(in) {
		for _, s := range n.Device.Storage {
			if s.TotalBytes == nil || s.UsedBytes == nil || *s.TotalBytes == 0 {
				continue
			}
			pct := float64(*s.UsedBytes) * 100 / float64(*s.TotalBytes)
			sev := ""
			switch {
			case pct >= th.DiskCritPct:
				sev = Critical
			case pct >= th.DiskWarnPct:
				sev = Warning
			default:
				continue
			}
			out = append(out, node("disk_full", sev, n, s.Mount, map[string]any{"mount": s.Mount, "pct": round1(pct)}))
		}
	}
	return out
}

func hotCPU(in Input, _ index) []Insight {
	th := in.thresholds()
	var out []Insight
	for _, n := range devices(in) {
		hottest, sensor := -1.0, ""
		for _, t := range n.Device.Temperatures {
			if t.Kind != nil && *t.Kind == model.TemperatureKindCPU && t.Celsius > hottest {
				hottest, sensor = t.Celsius, t.Sensor
			}
		}
		sev := ""
		switch {
		case hottest >= th.CPUTempCritC:
			sev = Critical
		case hottest >= th.CPUTempWarnC:
			sev = Warning
		default:
			continue
		}
		out = append(out, node("hot_cpu", sev, n, "", map[string]any{"celsius": round1(hottest), "sensor": sensor}))
	}
	return out
}

func highCPU(in Input, _ index) []Insight {
	th := in.thresholds()
	var out []Insight
	for _, n := range devices(in) {
		since, ok := in.History.HighCPU[n.ID]
		if c := n.Device.CPUPct; n.Online && c != nil && *c > th.CPUWarnPct && ok && in.Now.Sub(since) >= CPUHighFor {
			sev := Warning
			if *c >= th.CPUCritPct {
				sev = Critical
			}
			out = append(out, node("high_cpu", sev, n, "", map[string]any{"pct": round1(*c)}))
		}
	}
	return out
}

func highMemory(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		if m := n.Device.MemPct; n.Online && m != nil && *m >= MemWarnPct {
			out = append(out, node("high_memory", Warning, n, "", map[string]any{"pct": round1(*m)}))
		}
	}
	return out
}

// infrastructure reports whether a node carries other devices' traffic.
func infrastructure(n *topology.Node) bool {
	switch n.Kind {
	case topology.KindSegment:
		return true
	case topology.KindUnmanaged:
		// An LLDP neighbor nobody manages: network gear unless it says it is
		// something else (an IP phone announces itself by LLDP too).
		switch n.Type {
		case "", "unknown", "switch", "router", "firewall", "ap":
			return !strings.Contains(strings.ToLower(n.Model), "phone")
		}
		return false
	case topology.KindDevice:
		return n.Role == "switch" || n.Role == "ap" || n.Role == "router" || n.Role == "firewall"
	}
	return false
}

// slowUplink reports links between network devices (switches, APs, routers)
// that run below the slow uplink threshold (1 Gbps by default).
func slowUplink(in Input, idx index) []Insight {
	limit := uint64(max(in.thresholds().SlowUplinkMbps, 0))
	var out []Insight
	for _, e := range in.Topology.Edges {
		src, dst := idx.byID[e.Source], idx.byID[e.Target]
		if src == nil || dst == nil || e.SpeedMbps == 0 || e.SpeedMbps >= limit || e.Kind == topology.EdgeWifi {
			continue
		}
		if !infrastructure(src) || !infrastructure(dst) || dst.Kind == topology.KindSegment {
			continue
		}
		f := node("slow_uplink", Warning, dst, e.Source+"|"+e.SourcePort, map[string]any{
			"speed_mbps": e.SpeedMbps, "from": src.Label, "port": cmp.Or(e.SourcePort, e.TargetPort), "limit_mbps": limit,
		})
		f.Involves = []string{src.ID} // the port is the upstream device's
		out = append(out, f)
	}
	return out
}

// interfaceErrors reports ports whose errors grew faster than their limit
// during the last round: a wired port's or a radio's (a busy radio always
// counts some frames it could not decode).
func interfaceErrors(in Input, _ index) []Insight {
	th := in.thresholds()
	var out []Insight
	for _, n := range devices(in) {
		radio := radios(n.Device)
		for name, r := range n.Traffic {
			limit := th.WiredErrorsPerMin
			if radio[name] {
				limit = th.WifiErrorsPerMin
			}
			rate := errorsPerMin(r)
			if r.RxErrors+r.TxErrors == 0 || limit <= 0 || rate < limit {
				continue
			}
			out = append(out, node("interface_errors", Warning, n, name, map[string]any{
				"iface": name, "rx_errors": r.RxErrors, "tx_errors": r.TxErrors,
				"per_min": round1(rate), "limit": limit, "radio": radio[name],
			}))
		}
	}
	return out
}

// minErrorWindowS is the shortest time errors are spread over (half the
// shortest round), a guard against a tiny interval: the collector already
// counts them over at least half a round, so a refresh seconds after a
// round does not turn one stray error into dozens a minute.
const minErrorWindowS = 7.5

// errorsPerMin is the error rate over the time r counted its errors (a
// round, as long as it is). Without that length (a rate measured
// elsewhere), the count is taken as one minute's.
func errorsPerMin(r topology.Rate) float64 {
	secs := r.IntervalS
	if secs <= 0 {
		secs = 60
	}
	return float64(r.RxErrors+r.TxErrors) * 60 / max(secs, minErrorWindowS)
}

// radios are a device's Wi-Fi interfaces, by name.
func radios(d *model.Device) map[string]bool {
	out := map[string]bool{}
	for _, i := range d.Interfaces {
		if i.Type != nil && *i.Type == model.InterfaceTypeWireless {
			out[i.Name] = true
		}
	}
	return out
}

func weakWifi(in Input, idx index) []Insight {
	weak := int64(in.thresholds().WeakSignalDBM)
	var out []Insight
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if !n.Online || n.SignalDBM == nil || *n.SignalDBM >= weak {
			continue
		}
		out = append(out, node("weak_wifi", Warning, n, "", map[string]any{
			"signal_dbm": *n.SignalDBM, "ap": idx.label(n.ParentID), "ssid": n.SSID,
		}))
	}
	return out
}

// physical reports whether an interface is a real port (its speed bounds the traffic).
func physical(i model.Interface) bool {
	return i.Type == nil || *i.Type == model.InterfaceTypeEthernet
}

func saturatedLink(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		for _, i := range n.Device.Interfaces {
			r, ok := n.Traffic[i.Name]
			if !ok || !physical(i) || i.SpeedMbps == nil || *i.SpeedMbps == 0 || (i.Up != nil && !*i.Up) {
				continue
			}
			speed := float64(*i.SpeedMbps) * 1e6
			used := max(float64(r.RxBps), float64(r.TxBps)) / speed
			if used <= SaturatedRatio {
				continue
			}
			out = append(out, node("saturated_link", Warning, n, i.Name, map[string]any{
				"iface": i.Name, "pct": round1(used * 100), "speed_mbps": *i.SpeedMbps,
				"rx_bps": r.RxBps, "tx_bps": r.TxBps,
			}))
		}
	}
	return out
}

// unmanagedSwitch: several devices behind one port with nothing integrated
// there (a segment), or the switch identified among them and drawn in the
// segment's place.
func unmanagedSwitch(in Input, idx index) []Insight {
	var out []Insight
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if n.Kind != topology.KindSegment && !segmentSwitch(n) {
			continue
		}
		out = append(out, node("unmanaged_switch", Info, n, "", map[string]any{
			"parent": idx.label(n.ParentID), "port": n.Port, "macs": n.MACCount,
		}))
	}
	return out
}

// segmentSwitch: an unmanaged node that took a segment's place (it carries
// the count of MACs behind the port); no discovery protocol announced it.
func segmentSwitch(n *topology.Node) bool {
	return n.Kind == topology.KindUnmanaged && n.MACCount > 0
}

func unknownNeighbor(in Input, idx index) []Insight {
	var out []Insight
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if n.Kind != topology.KindUnmanaged || segmentSwitch(n) {
			continue // only what LLDP, CDP or MNDP announced
		}
		// Who announced it: the device at the other end of its LLDP link.
		parent, port := n.ParentID, n.Port
		for _, e := range in.Topology.Edges {
			if parent != "" {
				break
			}
			switch {
			case e.Target == n.ID && e.Kind == topology.EdgeLLDP:
				parent, port = e.Source, e.SourcePort
			case e.Source == n.ID && e.Kind == topology.EdgeLLDP:
				parent, port = e.Target, e.TargetPort
			}
		}
		out = append(out, node("unknown_neighbor", Info, n, "", map[string]any{
			"parent": idx.label(parent), "port": port, "model": n.Model,
		}))
	}
	return out
}

func newDevice(in Input, idx index) []Insight {
	var out []Insight
	for _, d := range in.NewDevices {
		if in.Now.Sub(d.FirstSeen) > NewDeviceWindow {
			continue
		}
		p := map[string]any{"first_seen": d.FirstSeen.UTC().Format(time.RFC3339)}
		n := idx.byID[d.NodeID]
		if n == nil {
			n = &topology.Node{ID: d.NodeID, Label: d.NodeID}
		}
		if n.MAC != "" {
			p["mac"] = n.MAC
		}
		if n.IP != "" {
			p["ip"] = n.IP
		}
		if n.Vendor != "" {
			p["vendor"] = n.Vendor
		}
		out = append(out, node("new_device", Info, n, "", p))
	}
	return out
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
