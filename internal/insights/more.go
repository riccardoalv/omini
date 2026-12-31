package insights

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/riccardoalv/omini/internal/fixip"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// Thresholds of the rules below.
const (
	FastEthernetMbps = 100              // a wired link at this speed or less
	FlapsPerHour     = 3                // up/down changes of a port in an hour
	RebootWindow     = time.Hour        // how long a restart stays an alert
	PoolFullPct      = 90.0             // DHCP pool or firewall states in use
	SFPLowRxDBM      = -20.0            // without the module's own threshold
	BurstDevices     = 5                // new devices...
	BurstWindow      = 10 * time.Minute // ...first seen within this time
)

// Detector says which devices an integration knows how to read: by the
// product, brand or OS identification found. Type is the integration type.
type Detector struct {
	Type     string
	Name     string
	Products []string
	Brands   []string
	OS       []string
}

// More inputs of the rules: what the collector remembers between rounds.
type History struct {
	// Flaps counts the up/down changes of each port in the last hour ("node|iface").
	Flaps map[string]int
	// Reboots is when each device restarted (its uptime went back), recently.
	Reboots map[string]time.Time
	// RootChanges: the spanning tree root a device sees changed, recently.
	RootChanges map[string]RootChange
	// VPNConnected: when each VPN peer ("node|peer") was last seen connected.
	VPNConnected map[string]time.Time
	// HighCPU: since when each device's CPU has been above CPUWarnPct, without
	// a reading below in between.
	HighCPU map[string]time.Time
	// Loops: how many rounds in a row each candidate of a client learned on
	// two edge ports of a switch was seen (keys of ClientLoops).
	Loops map[string]int
}

// RootChange is a spanning tree root that changed: a new switch won the
// election, or the old root (or the way to it) went down.
type RootChange struct {
	From, To string
	At       time.Time
}

// SFPHotC is the module temperature that is too hot when the module reports
// no alarm threshold of its own.
const SFPHotC = 70.0

func init() {
	Rules["fast_ethernet"] = fastEthernet
	Rules["integration_available"] = integrationAvailable
	Rules["link_flapping"] = linkFlapping
	Rules["half_duplex"] = halfDuplex
	Rules["device_rebooted"] = deviceRebooted
	Rules["sfp_low_rx"] = sfpLowRx
	Rules["dhcp_pool_full"] = dhcpPoolFull
	Rules["firewall_states_full"] = firewallStatesFull
	Rules["insecure_service"] = insecureService
	Rules["new_devices_burst"] = newDevicesBurst
	Rules["discovery_limited"] = discoveryLimited
	Rules["infra_dynamic_ip"] = infraDynamicIP
	Rules["sfp_hot"] = sfpHot
	Rules["lag_member_down"] = lagMemberDown
	Rules["stp_root_changed"] = stpRootChanged
	Rules["config_changed"] = configChanged
}

// fastEthernet: a wired link to a device that runs at 100 Mbps or less (a
// Fast Ethernet port, a cable with a broken pair, a forced speed). Links
// between network devices are slow_uplink's.
// fastEthernetKinds are devices made with a 100 Mbps port (cameras, UPS
// cards, air conditioners, badge readers and other smart home gear, desk
// phones...): at that speed they are fine, not a bad cable (maintainer's rule).
var fastEthernetKinds = []string{
	"camera", "ups", "air_conditioner", "smart_home", "appliance", "solar_inverter", "ip_phone",
	"smart_light", "smart_plug", "smart_switch", "sensor", "thermostat",
}

func fastEthernet(in Input, idx index) []Insight {
	var out []Insight
	for _, e := range in.Topology.Edges {
		src, dst := idx.byID[e.Source], idx.byID[e.Target]
		if src == nil || dst == nil || !dst.Online || e.Kind == topology.EdgeWifi ||
			e.SpeedMbps == 0 || e.SpeedMbps > FastEthernetMbps {
			continue
		}
		if infrastructure(src) && infrastructure(dst) {
			continue
		}
		if slices.Contains(fastEthernetKinds, dst.Type) {
			continue // made with a 100 Mbps port: nothing to fix
		}
		f := node("fast_ethernet", Warning, dst, e.Source+"|"+e.SourcePort, map[string]any{
			"speed_mbps": e.SpeedMbps, "from": src.Label, "port": e.SourcePort,
		})
		f.Involves = []string{src.ID} // the port is the upstream device's
		out = append(out, f)
	}
	return out
}

// integrationAvailable: a device Omini identified (by product, brand or OS)
// that an integration could read in full, while no integration of that type
// is set up.
func integrationAvailable(in Input, _ index) []Insight {
	var out []Insight
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if !n.Online || n.Kind == topology.KindApp {
			continue
		}
		if n.Device != nil && n.IntegrationID != 0 && !in.Core[n.IntegrationID] {
			continue // already read by an integration of its own
		}
		for _, d := range in.Detectors {
			if in.Configured[d.Type] {
				continue
			}
			if slices.Contains(d.Products, n.Product) && n.Product != "" ||
				slices.Contains(d.Brands, n.Brand) && n.Brand != "" ||
				slices.Contains(d.OS, n.OS) && n.OS != "" {
				out = append(out, node("integration_available", Warning, n, d.Type, map[string]any{
					"integration": d.Name, "type": d.Type,
				}))
				break
			}
		}
	}
	return out
}

func linkFlapping(in Input, idx index) []Insight {
	var out []Insight
	for key, n := range in.History.Flaps {
		if n < FlapsPerHour {
			continue
		}
		id, iface, _ := strings.Cut(key, "|")
		if d := idx.byID[id]; d != nil {
			out = append(out, node("link_flapping", Warning, d, iface, map[string]any{"iface": iface, "changes": n}))
		}
	}
	return out
}

func halfDuplex(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		for _, i := range n.Device.Interfaces {
			if model.Deref(i.Duplex) == model.InterfaceDuplexHalf && (i.Up == nil || *i.Up) {
				out = append(out, node("half_duplex", Warning, n, i.Name, map[string]any{"iface": i.Name}))
			}
		}
	}
	return out
}

func deviceRebooted(in Input, idx index) []Insight {
	var out []Insight
	for id, at := range in.History.Reboots {
		d := idx.byID[id]
		if d == nil || in.Now.Sub(at) > RebootWindow {
			continue
		}
		out = append(out, node("device_rebooted", Warning, d, "", map[string]any{
			"at": at.UTC().Format(time.RFC3339),
		}))
	}
	return out
}

func sfpLowRx(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		for _, i := range n.Device.Interfaces {
			t := i.Transceiver
			if t == nil || t.RxPowerDBM == nil || (i.Up != nil && !*i.Up) {
				continue
			}
			limit := SFPLowRxDBM
			if t.RxPowerLowDBM != nil {
				limit = *t.RxPowerLowDBM
			}
			if *t.RxPowerDBM < limit {
				out = append(out, node("sfp_low_rx", Warning, n, i.Name, map[string]any{
					"iface": i.Name, "rx_dbm": round1(*t.RxPowerDBM), "limit_dbm": round1(limit),
				}))
			}
		}
	}
	return out
}

func dhcpPoolFull(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		pools := n.Device.DhcpPools
		if len(pools) == 0 {
			pools = rangePools(n)
		}
		for _, p := range pools {
			if p.Total == nil || *p.Total == 0 || p.Used == nil {
				continue
			}
			if pct := float64(*p.Used) / float64(*p.Total) * 100; pct >= PoolFullPct {
				out = append(out, node("dhcp_pool_full", Warning, n, p.Network, map[string]any{
					"network": p.Network, "pct": round1(pct), "used": *p.Used, "total": *p.Total,
				}))
			}
		}
	}
	return out
}

// rangePools: the usage of a router's DHCP ranges when it reports its
// networks' ranges (from, to) but no pools: its leases and reservations
// inside each range, against the addresses in it.
func rangePools(n *topology.Node) []model.DhcpPool {
	var leases, reserved []string
	var nets []model.Network
	for _, r := range n.Reports {
		if r.Device == nil {
			continue
		}
		for _, l := range r.Device.DhcpLeases {
			leases = append(leases, l.IP)
		}
		for _, x := range r.Device.DhcpReservations {
			reserved = append(reserved, x.IP)
		}
		nets = append(nets, r.Device.Networks...)
	}
	if len(n.Reports) == 0 {
		for _, l := range n.Device.DhcpLeases {
			leases = append(leases, l.IP)
		}
		for _, x := range n.Device.DhcpReservations {
			reserved = append(reserved, x.IP)
		}
		nets = n.Device.Networks
	}
	var out []model.DhcpPool
	seenNet := map[string]bool{}
	for _, nw := range nets {
		d := nw.Dhcp
		if d == nil || !d.Enabled {
			continue
		}
		from, err1 := netip.ParseAddr(model.Deref(d.From))
		to, err2 := netip.ParseAddr(model.Deref(d.To))
		if err1 != nil || err2 != nil || !from.Is4() || !to.Is4() || to.Less(from) {
			continue
		}
		name := cmp.Or(model.Deref(nw.Name), model.Deref(nw.Interface), model.Deref(nw.Gateway), from.String()+"-"+to.String())
		if seenNet[name] {
			continue
		}
		seenNet[name] = true
		f, t := from.As4(), to.As4()
		total := uint64(binary.BigEndian.Uint32(t[:])-binary.BigEndian.Uint32(f[:])) + 1
		used := map[netip.Addr]bool{}
		for _, s := range append(append([]string(nil), leases...), reserved...) {
			if a, err := netip.ParseAddr(s); err == nil && !a.Less(from) && !to.Less(a) {
				used[a] = true
			}
		}
		out = append(out, model.DhcpPool{Network: name, Total: model.Ptr(total), Used: model.Ptr(uint64(len(used)))})
	}
	return out
}

func firewallStatesFull(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		s := n.Device.FirewallStates
		if s == nil || s.Limit == nil || *s.Limit == 0 || s.Current == nil {
			continue
		}
		if pct := float64(*s.Current) / float64(*s.Limit) * 100; pct >= PoolFullPct {
			out = append(out, node("firewall_states_full", Warning, n, "", map[string]any{
				"pct": round1(pct), "current": *s.Current, "limit": *s.Limit,
			}))
		}
	}
	return out
}

// riskyService is a service that sends passwords in clear text or lets
// anyone in by default (decided 2026-12-23). Its key picks the tip in the UI
// and in messages; its kind the detail: "cleartext" (passwords travel
// unencrypted), "noauth" (no password by default) or "weak" (remote
// management whose password is often bypassed).
type riskyService struct {
	port            int
	key, name, kind string
	severity        string
}

// riskyServices are the ports insecure_service alerts on. SMB, MQTT, RDP and
// SQL databases are left out: usual in a homelab, and they ask for a password.
var riskyServices = []riskyService{
	{21, "ftp", "FTP", "cleartext", Warning},
	{23, "telnet", "Telnet", "cleartext", Warning},
	{623, "ipmi", "IPMI", "weak", Warning},
	// The Docker API without TLS is root on the host to anyone who reaches it.
	{2375, "docker", "Docker API", "noauth", Critical},
	{5900, "vnc", "VNC", "cleartext", Warning},
	{5901, "vnc", "VNC", "cleartext", Warning},
	// An open port does not prove the data is open (Redis's protected mode,
	// Elasticsearch 8 and MongoDB's own defaults may still refuse): a warning.
	{6379, "redis", "Redis", "noauth", Warning},
	{7547, "tr069", "TR-069", "weak", Warning},
	{9200, "elasticsearch", "Elasticsearch", "noauth", Warning},
	{11211, "memcached", "Memcached", "noauth", Warning},
	{27017, "mongodb", "MongoDB", "noauth", Warning},
}

// RiskyPorts are the ports of riskyServices (the network scan probes them).
func RiskyPorts() []int {
	out := make([]int, len(riskyServices))
	for i, s := range riskyServices {
		out[i] = s.port
	}
	return out
}

// insecureService: a service open on a device that sends passwords in clear
// text or asks for none by default (one alert per port), or a network
// device's admin page served only over plain HTTP.
func insecureService(in Input, _ index) []Insight {
	var out []Insight
	for i := range in.Topology.Nodes {
		n := &in.Topology.Nodes[i]
		if !n.Online {
			continue
		}
		for _, s := range riskyServices {
			if slices.Contains(n.OpenPorts, s.port) {
				out = append(out, node("insecure_service", s.severity, n, fmt.Sprint(s.port), map[string]any{
					"service": s.name, "port": s.port, "key": s.key, "kind": s.kind,
				}))
			}
		}
		if !infrastructure(n) || len(n.Web) == 0 {
			continue
		}
		https := slices.ContainsFunc(n.Web, func(w topology.WebApp) bool { return strings.HasPrefix(w.URL, "https://") }) ||
			slices.Contains(n.OpenPorts, 443) || slices.Contains(n.OpenPorts, 8443) // HTTPS there, even if its page was not read
		if !https {
			out = append(out, node("insecure_service", Warning, n, "http", map[string]any{
				"service": "HTTP", "port": n.Web[0].Port, "key": "http", "kind": "cleartext",
			}))
		}
	}
	return out
}

// newDevicesBurst: several devices never seen before in a few minutes (a
// visitor, a new appliance — or someone who should not be there).
func newDevicesBurst(in Input, idx index) []Insight {
	var recent []NewDevice
	for _, d := range in.NewDevices {
		if in.Now.Sub(d.FirstSeen) <= BurstWindow {
			recent = append(recent, d)
		}
	}
	if len(recent) < BurstDevices {
		return nil
	}
	var names []string
	for _, d := range recent {
		names = append(names, idx.label(d.NodeID))
	}
	slices.Sort(names)
	return []Insight{{
		Key: "new_devices_burst", Rule: "new_devices_burst", Severity: Warning,
		Params: map[string]any{"count": len(recent), "minutes": int(BurstWindow / time.Minute), "devices": strings.Join(names, ", ")},
	}}
}

// discoveryLimited: the network scan cannot do everything where Omini runs
// (a Docker bridge network, no multicast, no ping): fewer devices, fewer names.
func discoveryLimited(in Input, _ index) []Insight {
	if len(in.DiscoveryLimited) == 0 {
		return nil
	}
	return []Insight{{
		Key: "discovery_limited", Rule: "discovery_limited", Severity: Warning,
		Params: map[string]any{"limits": strings.Join(in.DiscoveryLimited, ",")},
	}}
}

// infraDynamicIP: a switch, access point, server, NAS... still gets its
// address by DHCP, without a reservation, on a router Omini can fix it on.
func infraDynamicIP(in Input, _ index) []Insight {
	byID := map[string]*topology.Node{}
	for i := range in.Topology.Nodes {
		byID[in.Topology.Nodes[i].ID] = &in.Topology.Nodes[i]
	}
	var out []Insight
	for _, c := range fixip.Candidates(in.Topology, in.Omini) {
		if n := byID[c.NodeID]; c.Infra && c.Router != "" && n != nil {
			out = append(out, node("infra_dynamic_ip", Info, n, "", map[string]any{"ip": c.IP}))
		}
	}
	return out
}

// sfpHot: a module above its own high temperature alarm, or SFPHotC.
func sfpHot(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		for _, i := range n.Device.Interfaces {
			t := i.Transceiver
			if t == nil || t.TemperatureC == nil {
				continue
			}
			limit := SFPHotC
			if t.TemperatureHighC != nil {
				limit = *t.TemperatureHighC
			}
			if *t.TemperatureC >= limit {
				out = append(out, node("sfp_hot", Warning, n, i.Name, map[string]any{
					"iface": i.Name, "temp_c": round1(*t.TemperatureC), "limit_c": round1(limit),
				}))
			}
		}
	}
	return out
}

// lagMemberDown: a port of a LAG is down while the LAG is up (it runs on
// fewer links than it should).
func lagMemberDown(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		up := map[string]bool{}
		for _, i := range n.Device.Interfaces {
			if i.Up != nil {
				up[i.Name] = *i.Up
			}
		}
		for _, i := range n.Device.Interfaces {
			lag := model.Deref(i.Lag)
			if lag == "" || i.Up == nil || *i.Up || !up[lag] || (i.Enabled != nil && !*i.Enabled) {
				continue
			}
			out = append(out, node("lag_member_down", Warning, n, i.Name, map[string]any{"iface": i.Name, "lag": lag}))
		}
	}
	return out
}

// stpRootChanged: the spanning tree root a device sees changed recently.
func stpRootChanged(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		if m, ok := in.History.RootChanges[n.ID]; ok {
			out = append(out, node("stp_root_changed", Warning, n, "", map[string]any{
				"from": m.From, "to": m.To, "at": m.At.UTC().Format(time.RFC3339),
			}))
		}
	}
	return out
}

// configChanged: a device's configuration changed without Omini (its new
// backup differs and Omini made no change on it in between).
func configChanged(in Input, _ index) []Insight {
	var out []Insight
	for _, n := range devices(in) {
		if at, ok := in.ConfigChanged[n.ID]; ok {
			out = append(out, node("config_changed", Info, n, "", map[string]any{"at": at.UTC().Format(time.RFC3339)}))
		}
	}
	return out
}
