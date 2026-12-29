package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/logbuf"

	"github.com/riccardoalv/omini/internal/insights"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

func TestBundleHidesWhatIdentifiesTheNetwork(t *testing.T) {
	topo := map[string]any{
		"nodes": []any{
			map[string]any{
				"id": "dev:00:11:32:aa:bb:cc", "label": "Ricardo's NAS", "hostname": "ricardo-nas",
				"ip": "192.168.1.10", "mac": "00:11:32:aa:bb:cc", "ssid": "Casa Silva",
				"device": map[string]any{
					"key": "SN12345", "serial": "SN12345", "firmware": "1.0.2.15",
					"interfaces": []any{map[string]any{"name": "igc0", "description": "uplink to Ricardo's office", "ipv6": []any{"2804:14c:1234::10", "fe80::211:32ff:feaa:bbcc"}}},
					"vlans":      []any{map[string]any{"id": 20, "name": "IoT"}},
					"password":   "hunter2",
				},
			},
			map[string]any{"id": "dev:3:SN12345", "parent_id": "mac:da:a1:19:00:00:01", "port_labels": map[string]any{"ether2": "Ricardo's desk"}},
			map[string]any{"id": "mac:04:5d:4b:00:00:09", "reasons": []any{"vendor:Sony", "hostname:living-room-tv"}},
			map[string]any{"id": "ip:192.168.1.1", "web": []any{map[string]any{"port": 443, "url": "https://silva-router.lan/", "title": "Silva Router"}, map[string]any{"port": 80, "url": "http://192.168.1.1/"}}},
			map[string]any{"id": "wan", "wan": map[string]any{"ip": "177.45.10.2", "gateway": "177.45.10.1"}},
		},
	}
	out, err := Bundle(Input{
		Version: "1.4.0", Topology: topo,
		Integrations: []Integration{{ID: 3, Type: "opnsense", Enabled: true, Plugin: "0.5.3", Status: map[string]any{"error": "dial tcp 177.45.10.1:443: timeout"}}},
		Alerts:       []Alert{{Rule: "device_offline", Severity: "critical", NodeID: "dev:00:11:32:aa:bb:cc", Params: map[string]any{"name": "Ricardo's NAS"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	s := string(raw)
	for _, secret := range []string{"Ricardo", "ricardo", "Casa Silva", "SN12345", "hunter2", "aa:bb:cc", "177.45.10", "2804:14c", "feaa:bbcc", "da:a1:19", "living-room", "Silva"} {
		if strings.Contains(s, secret) {
			t.Errorf("bundle still holds %q:\n%s", secret, s)
		}
	}
	for _, kept := range []string{
		`"192.168.1.10"`, `"00:11:32:00:00:01"`, `"igc0"`, `"IoT"`, `"1.0.2.15"`, `"opnsense"`, `"0.5.3"`,
		`"device_offline"`, `"203.0.113.`, `"2001:db8:1::`, `"fe80::`, `"mac:02:00:00:`, `"ether2"`, `"1.4.0"`, `"vendor:Sony"`, `"hostname:name-`, `"https://name-`, `"http://192.168.1.1/"`,
	} {
		if !strings.Contains(s, kept) {
			t.Errorf("bundle lost %s:\n%s", kept, s)
		}
	}
}

func TestPlaceholdersAreStable(t *testing.T) {
	a := NewAnonymizer()
	if a.MAC("00:11:32:AA:BB:CC") != a.MAC("00-11-32-aa-bb-cc") {
		t.Error("one MAC got two placeholders")
	}
	first := a.Name("silva-nas")
	if a.Name("Silva-NAS") != first || a.Name("ana-tv") == first || a.Name("Router") != "Router" {
		t.Error("names are not stable, collide, or a generic name was replaced")
	}
	if got := a.Text("dev:00:11:32:aa:bb:cc down, gateway 8.8.8.8 and 8.8.8.8"); got != "dev:00:11:32:00:00:01 down, gateway 203.0.113.2 and 203.0.113.2" {
		t.Errorf("text = %q", got)
	}
	if got := a.Text("at 10:30:00 on 2026-10-13"); got != "at 10:30:00 on 2026-10-13" {
		t.Errorf("a time was taken for an address: %q", got)
	}
}

// TestAlertParamsFromTheRules runs the real rules and checks that none of the
// names they put in an alert's parameters (the device, its parent, the
// access point, the gateway, a sensor, a mount point...) reaches the bundle.
func TestAlertParamsFromTheRules(t *testing.T) {
	now := time.Unix(1_790_000_000, 0).UTC()
	fw := topology.Node{
		ID: "dev:fw", Kind: topology.KindDevice, Role: "firewall", Label: "Silva Firewall", Online: true, IntegrationID: 2,
		Device: &model.Device{
			CPUPct:       model.Ptr(97.0),
			Storage:      []model.Storage{{Mount: "/mnt/ricardo-photos", TotalBytes: model.Ptr(uint64(100)), UsedBytes: model.Ptr(uint64(95))}},
			Temperatures: []model.Temperature{{Sensor: "Silva board sensor", Celsius: 90, Kind: model.Ptr(model.TemperatureKindCPU)}},
			Paused:       []model.PausedDevice{{MAC: "aa:00:00:00:00:01", Rule: model.Ptr("Block Ricardo's kids")}},
		},
	}
	topo := topology.Topology{
		Nodes: []topology.Node{
			fw,
			{ID: "dev:ap", Kind: topology.KindDevice, Role: "ap", Label: "Silva Office AP", Online: true, Device: &model.Device{}},
			{ID: "wan:dev:fw|pppoe0", Kind: topology.KindWAN, Label: "WAN", WAN: &topology.WANLink{
				Interface: "pppoe0", Gateways: []model.Gateway{{Name: "Silva ISP gateway", Status: model.GatewayStatusDown}},
			}},
			{ID: "mac:01", Kind: topology.KindClient, Label: "Ricardo's Phone", Online: true, IP: "192.168.1.10", MAC: "aa:00:00:00:00:01", ParentID: "dev:ap", SignalDBM: model.Ptr(int64(-85)), SSID: "Casa Silva"},
			{ID: "mac:02", Kind: topology.KindClient, Label: "Ricardo's TV", Online: true, IP: "192.168.1.10", MAC: "aa:00:00:00:00:02"},
			{ID: "seg:ap|Port 5", Kind: topology.KindSegment, Label: "Unmanaged", ParentID: "dev:ap", Port: "Port 5", MACCount: 4},
		},
		Edges: []topology.Edge{{ID: "e1", Source: "dev:fw", Target: "dev:ap", SourcePort: "igc1", SpeedMbps: 100, Kind: topology.EdgeLLDP}},
	}
	got := insights.Evaluate(insights.Input{
		Topology: topo, Now: now,
		Integrations: []insights.Integration{{ID: 2, OK: true}, {ID: 9, Name: "Silva Controller", Error: "timeout", Failures: 3}},
	})
	rules := map[string]bool{}
	var alerts []Alert
	for _, i := range got {
		rules[i.Rule] = true
		alerts = append(alerts, Alert{Rule: i.Rule, Severity: i.Severity, NodeID: i.NodeID, Params: i.Params})
	}
	for _, r := range []string{"weak_wifi", "slow_uplink", "unmanaged_switch", "wan_down", "duplicate_ip", "integration_failed", "disk_full", "hot_cpu"} {
		if !rules[r] {
			t.Fatalf("the rules did not raise %s: %v", r, rules)
		}
	}
	out, err := Bundle(Input{Alerts: alerts, Topology: map[string]any{"nodes": []any{fw}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	s := string(raw)
	for _, secret := range []string{"Silva", "Ricardo", "ricardo"} {
		if strings.Contains(s, secret) {
			t.Errorf("bundle still holds %q:\n%s", secret, s)
		}
	}
	for _, kept := range []string{`"igc1"`, `"Port 5"`, `"192.168.1.10"`, `"weak_wifi"`} {
		if !strings.Contains(s, kept) {
			t.Errorf("bundle lost %s:\n%s", kept, s)
		}
	}
}

func TestBundleLeavesDeviceNotesOut(t *testing.T) {
	topo := map[string]any{"nodes": []any{map[string]any{"id": "dev:00:11:32:aa:bb:cc", "note": "admin password is hunter2"}}}
	out, err := Bundle(Input{Version: "1.6.1", Topology: topo})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "hunter2") || strings.Contains(string(raw), `"note"`) {
		t.Fatalf("a device's note never reaches the bundle: %s", raw)
	}
}

func TestBundleLeavesPeopleOut(t *testing.T) {
	topo := map[string]any{
		"nodes":  []any{map[string]any{"id": "dev:00:11:32:aa:bb:cc", "owner_id": 3, "owner": "Ana Lima"}},
		"people": []any{map[string]any{"id": 3, "name": "Ana Lima"}},
		"person": map[string]any{"id": 3, "name": "Ana Lima"},
	}
	out, err := Bundle(Input{Version: "1.6.1", Topology: topo})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "Ana") || strings.Contains(string(raw), `"people"`) || strings.Contains(string(raw), `"person"`) {
		t.Fatalf("people's names never reach the bundle: %s", raw)
	}
	if !strings.Contains(string(raw), `"owner_id":3`) {
		t.Fatalf("the owner's id (no name) stays: %s", raw)
	}
}

// A node's IPv6 addresses (ips6) and where they came from (NDP, DHCPv6
// leases, AAAA records, IPv6 gateways) become placeholders, the same one
// for an address however it is written.
func TestBundleHidesIPv6Addresses(t *testing.T) {
	topo := topology.Topology{Nodes: []topology.Node{{
		ID: "mac:00:11:32:aa:bb:cc", Kind: topology.KindClient, MAC: "00:11:32:aa:bb:cc",
		IPs6: []string{"2804:14c:1234::10", "fd12:3456::10", "fe80::211:32ff:feaa:bbcc"},
	}, {
		ID: "dev:58:9c:fc:00:00:01", Kind: topology.KindDevice, Device: &model.Device{
			Key: "58:9c:fc:00:00:01", Name: "fw",
			Ndp:        []model.ArpEntry{{IP: "2804:014c:1234:0000:0000:0000:0000:0010", MAC: "00:11:32:aa:bb:cc", Interface: model.Ptr("igc1")}},
			DhcpLeases: []model.DhcpLease{{IP: "2804:14c:1234::77", MAC: "00:11:32:aa:bb:cc"}},
			DnsRecords: []model.DnsRecord{{Name: "nas.lan", IP: "2804:14c:1234::10"}},
			Gateways:   []model.Gateway{{Name: "WAN_GWv6", Address: model.Ptr("fe80::1:2%pppoe0"), Status: model.GatewayStatusUp}},
		},
	}}}
	out, err := Bundle(Input{Version: "1.4.0", Topology: topo})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	s := string(raw)
	for _, secret := range []string{"2804", "fd12:3456", "feaa:bbcc", "fe80::1:2", "aa:bb:cc"} {
		if strings.Contains(s, secret) {
			t.Errorf("bundle still holds %q:\n%s", secret, s)
		}
	}
	for _, kept := range []string{`"ips6"`, `"ndp"`, `"2001:db8:1::`, `"fd00:0:1::`, `"fe80::`, `"igc1"`} {
		if !strings.Contains(s, kept) {
			t.Errorf("bundle lost %s:\n%s", kept, s)
		}
	}
	// The NDP entry, written in full, and the node's compact address are one.
	var b struct {
		Topology struct {
			Nodes []struct {
				IPs6   []string `json:"ips6"`
				Device *struct {
					Ndp []struct {
						IP string `json:"ip"`
					} `json:"ndp"`
				} `json:"device"`
			} `json:"nodes"`
		} `json:"topology"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	var ips6, ndp string
	for _, n := range b.Topology.Nodes {
		if len(n.IPs6) > 0 {
			ips6 = n.IPs6[0]
		}
		if n.Device != nil && len(n.Device.Ndp) > 0 {
			ndp = n.Device.Ndp[0].IP
		}
	}
	if ips6 == "" || ips6 != ndp {
		t.Errorf("placeholders differ: ips6 %q, ndp %q", ips6, ndp)
	}
}

// issue63 is a home network with each leak of issue #63 (synthetic values):
// the IPv6 prefix in its network form, an SSID inside Wi-Fi port labels,
// host names found by the scan (a person's name, the owner's domain, names
// that embed a MAC), interfaces named after the owner's servers and a
// private container image.
func issue63() Input {
	wifi := "Casa Ferreira · 2.4 GHz"
	topo := map[string]any{
		"nodes": []any{
			map[string]any{
				"id": "dev:00:0c:42:10:20:30", "kind": "device", "role": "router", "label": "Ferreira Gateway",
				"vendor": "MikroTik", "model": "hAP ax3", "mac": "00:0c:42:10:20:30",
				"traffic":   map[string]any{"wg-hetzner": map[string]any{"rx_bps": 10}, "ether1": map[string]any{"rx_bps": 20}},
				"protected": map[string]any{wifi: map[string]any{"reason": "uplink"}, "ether1": map[string]any{"reason": "uplink"}},
				"device": map[string]any{
					"key": "HG7Z1234AB", "serial": "HG7Z1234AB", "os_version": "7.16.1",
					"ips": []any{"2a02:1234:5678:9abc::", "fd5e:aaaa:bbbb::1"},
					"interfaces": []any{
						map[string]any{"name": "ether1", "ips": []any{"2a02:1234:5678:9abc::/64", "2a02:1234:5678:9abc::1"}},
						map[string]any{"name": "wg-hetzner", "ips": []any{"fd5e:aaaa:bbbb::/64"}},
						map[string]any{"name": "wlx48a6b8112233"},
						map[string]any{"name": "sfp-sfpplus1"},
						map[string]any{"name": "bridge"},
						map[string]any{"name": "br-lan"},
						map[string]any{"name": "wlan0"},
						map[string]any{"name": "docker0"},
						map[string]any{"name": "eth0"},
						map[string]any{"name": "vlan10"},
						map[string]any{"name": "enp3s0"},
						map[string]any{"name": "ens18"},
						map[string]any{"name": "lo"},
						map[string]any{"name": "wg0"},
					},
					"wifi_networks":    []any{map[string]any{"ssid": "Casa Ferreira", "band": "2.4ghz"}},
					"wireless_clients": []any{map[string]any{"mac": "48:a6:b8:11:22:33", "interface": wifi, "signal_dbm": -60}},
					"ndp":              []any{map[string]any{"ip": "2a02:1234:5678:9abc:4aa6:b8ff:fe11:2233", "mac": "48:a6:b8:11:22:33", "interface": "bridge"}},
					"hosts": []any{
						map[string]any{"ip": "192.168.88.20", "mac": "48:a6:b8:11:22:33", "hostnames": []any{"Sonos-48A6B8112233.local"}},
						map[string]any{"ip": "192.168.88.21", "mac": "dc:a6:32:44:55:66", "hostnames": []any{"dca6324455660000.local"}},
						map[string]any{"ip": "192.168.88.22", "mac": "00:d9:d1:ab:9c:4e", "hostnames": []any{"PS5-AB9C4E"}},
						map[string]any{"ip": "192.168.88.23", "mac": "a4:83:e7:01:02:03", "hostnames": []any{"Joaos-MacBook-Pro.local", "JOAOS-MBP"}},
						map[string]any{"ip": "192.168.88.24", "hostnames": []any{"nas.ferreira-home.net"}},
					},
				},
			},
			map[string]any{
				"id": "mac:48:a6:b8:11:22:33", "kind": "client", "label": "Sonos-48a6b8112233", "vendor": "Sonos",
				"parent_id": "dev:00:0c:42:10:20:30", "port": wifi, "ssid": "Casa Ferreira", "band": "2.4ghz",
				"ips6": []any{"2a02:1234:5678:9abc:4aa6:b8ff:fe11:2233", "fe80::4aa6:b8ff:fe11:2233"},
			},
			map[string]any{
				"id": "mac:00:d9:d1:ab:9c:4e", "kind": "client", "label": "PS5 de Joao", "vendor": "Sony",
				"reasons": []any{"hostname:PS5-AB9C4E", "vendor:Sony"}, "banners": []any{"mDNS ps5-ab9c4e"},
			},
			map[string]any{
				"id": "dev:4:budgetapp_api", "kind": "container", "role": "container", "label": "budgetapp_api",
				"device":    map[string]any{"key": "budgetapp_api", "name": "budgetapp_api", "os_version": "git.joaonet.dev:5000/budgetapp-api:1.4"},
				"container": map[string]any{"name": "budgetapp_api", "image": "git.joaonet.dev:5000/budgetapp-api:1.4", "stack": "budgetapp", "state": "running"},
			},
			map[string]any{
				"id": "dev:4:grafana", "kind": "container", "label": "grafana",
				"container": map[string]any{"name": "grafana", "image": "grafana/grafana:11.0", "stack": "budgetapp"},
			},
			map[string]any{"id": "dev:4:web", "kind": "container", "label": "web", "container": map[string]any{"name": "web", "image": "nginx:1.27"}},
		},
		"edges": []any{
			map[string]any{"id": "e1", "source": "dev:00:0c:42:10:20:30", "target": "mac:48:a6:b8:11:22:33", "source_port": wifi, "kind": "wifi"},
			map[string]any{"id": "e2", "source": "dev:00:0c:42:10:20:30", "target": "dev:4:budgetapp_api", "source_port": "wg-hetzner", "kind": "vpn"},
		},
	}
	return Input{
		Version: "1.11.1", Topology: topo,
		Integrations: []Integration{{ID: 4, Type: "docker", Enabled: true, Status: map[string]any{"error": "dial tcp nas.ferreira-home.net:2376: i/o timeout"}}},
		Alerts: []Alert{
			{Rule: "weak_wifi", Severity: "warning", NodeID: "mac:48:a6:b8:11:22:33", Params: map[string]any{"ssid": "Casa Ferreira", "port": wifi}},
			{Rule: "port_down", Severity: "warning", NodeID: "dev:00:0c:42:10:20:30", Params: map[string]any{"iface": "wg-hetzner"}},
		},
	}
}

// strs calls f with every string of v: values and map keys.
func strs(v any, f func(string)) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			f(k)
			strs(x, f)
		}
	case []any:
		for _, x := range t {
			strs(x, f)
		}
	case string:
		f(t)
	}
}

func bundle63(t *testing.T) map[string]any {
	t.Helper()
	out, err := Bundle(issue63())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	var b map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestBundleHidesEveryValueOfIssue63 walks the whole file: no original
// value survives anywhere, also inside other strings and map keys, in any
// case, and a MAC also as 12 hex digits or its last 6.
func TestBundleHidesEveryValueOfIssue63(t *testing.T) {
	b := bundle63(t)
	secrets := []string{
		"Ferreira", "Joao", "hetzner", "joaonet", "budgetapp", "HG7Z1234AB",
		"2a02:1234", "2a02:", "fd5e", "aaaa:bbbb", "fe11:2233",
		"48a6b8112233", "11:22:33", "112233", "dca632445566", "44:55:66", "ab9c4e", "ab:9c:4e", "01:02:03", "10:20:30",
	}
	strs(b, func(s string) {
		for _, secret := range secrets {
			if strings.Contains(strings.ToLower(s), strings.ToLower(secret)) {
				t.Errorf("%q still holds %q", s, secret)
			}
		}
	})
	raw, _ := json.Marshal(b)
	for _, kept := range []string{
		`"ether1"`, `"sfp-sfpplus1"`, `"bridge"`, `"br-lan"`, `"wlan0"`, `"docker0"`, `"eth0"`, `"vlan10"`, `"enp3s0"`,
		`"ens18"`, `"lo"`, `"wg0"`, `"nginx:1.27"`, `"grafana/grafana:11.0"`, `"grafana"`, ` · 2.4 GHz"`, `"MikroTik"`,
		`"hAP ax3"`, `"Sonos"`, `"vendor:Sony"`, `"48:a6:b8:`, `"00:0c:42:`, `"7.16.1"`, `"192.168.88.20"`, `"router"`,
		`"container"`, `"running"`, `"iface-1"`, `"stack-1"`, `"image-1:1.4"`, `"2001:db8:1:9abc::/64"`, `"fd00:0:1::/64"`,
	} {
		if !strings.Contains(string(raw), kept) {
			t.Errorf("bundle lost %s:\n%s", kept, raw)
		}
	}
}

// TestBundleReplacesAValueTheSameWayEverywhere: an SSID, an interface, an
// image, a MAC inside a name and an IPv6 network get one placeholder each,
// whatever field or string they are in, so the file still lines up.
func TestBundleReplacesAValueTheSameWayEverywhere(t *testing.T) {
	b := bundle63(t)
	topo := b["topology"].(map[string]any)
	nodes := topo["nodes"].([]any)
	node := func(prefix string) map[string]any {
		for _, n := range nodes {
			if m := n.(map[string]any); strings.HasPrefix(m["id"].(string), prefix) {
				return m
			}
		}
		t.Fatalf("no node %s", prefix)
		return nil
	}
	router, sonos := node("dev:00:0c:42:"), node("mac:48:a6:b8:")
	dev := router["device"].(map[string]any)

	ssid := sonos["ssid"].(string)
	wifi := ssid + " · 2.4 GHz"
	if !strings.HasPrefix(ssid, "name-") {
		t.Fatalf("ssid = %q", ssid)
	}
	edges := topo["edges"].([]any)
	got := map[string]string{
		"wifi_networks[].ssid":         dev["wifi_networks"].([]any)[0].(map[string]any)["ssid"].(string),
		"nodes[].port":                 sonos["port"].(string) + "|" + ssid,
		"wireless_clients[].interface": dev["wireless_clients"].([]any)[0].(map[string]any)["interface"].(string) + "|" + ssid,
		"edges[].source_port":          edges[0].(map[string]any)["source_port"].(string) + "|" + ssid,
		"alerts[].params.ssid":         b["alerts"].([]any)[0].(map[string]any)["params"].(map[string]any)["ssid"].(string),
		"alerts[].params.port":         b["alerts"].([]any)[0].(map[string]any)["params"].(map[string]any)["port"].(string) + "|" + ssid,
	}
	for where, v := range got {
		if v != ssid && v != wifi+"|"+ssid {
			t.Errorf("%s = %q, want the SSID's placeholder %q", where, v, ssid)
		}
	}
	if _, ok := router["protected"].(map[string]any)[wifi]; !ok {
		t.Errorf("protected keys = %v, want %q", router["protected"], wifi)
	}

	// The WireGuard interface: one placeholder in the interface list, the
	// traffic keys, an edge and an alert.
	var wg string
	for _, i := range dev["interfaces"].([]any) {
		if n := i.(map[string]any)["name"].(string); strings.HasPrefix(n, "iface-") {
			wg = n
		}
	}
	if _, ok := router["traffic"].(map[string]any)[wg]; wg == "" || !ok {
		t.Errorf("traffic keys %v lack the interface %q", router["traffic"], wg)
	}
	if e := edges[1].(map[string]any)["source_port"]; e != wg {
		t.Errorf("edge port = %v, want %q", e, wg)
	}
	if p := b["alerts"].([]any)[1].(map[string]any)["params"].(map[string]any)["iface"]; p != wg {
		t.Errorf("alert iface = %v, want %q", p, wg)
	}

	// A MAC inside an interface name becomes the MAC's placeholder.
	mac := strings.ReplaceAll(sonos["id"].(string)[len("mac:"):], ":", "")
	found := false
	for _, i := range dev["interfaces"].([]any) {
		found = found || i.(map[string]any)["name"] == "wlx"+mac
	}
	if !found {
		t.Errorf("no interface wlx%s in %v", mac, dev["interfaces"])
	}

	// The image: the same placeholder in the container and its os_version.
	ctr := node("dev:4:")
	img := ctr["container"].(map[string]any)["image"]
	if osv := ctr["device"].(map[string]any)["os_version"]; img != osv || img != "image-1:1.4" {
		t.Errorf("image %v, os_version %v", img, osv)
	}

	// The IPv6 network and its hosts keep their prefix in common.
	var net string
	for _, i := range dev["interfaces"].([]any) {
		if ips, ok := i.(map[string]any)["ips"].([]any); ok && i.(map[string]any)["name"] == "ether1" {
			net = ips[0].(string)
		}
	}
	prefix := strings.TrimSuffix(net, "::/64")
	if dev["ips"].([]any)[0] != prefix+"::" {
		t.Errorf("network %q and its address %v differ", net, dev["ips"])
	}
	host := sonos["ips6"].([]any)[0].(string)
	if !strings.HasPrefix(host, prefix+":") || dev["ndp"].([]any)[0].(map[string]any)["ip"] != host {
		t.Errorf("host %q is not in network %q, or its NDP entry differs", host, net)
	}
}

func TestMACInsideNames(t *testing.T) {
	a := NewAnonymizer()
	p := strings.ReplaceAll(a.MAC("00:d9:d1:ab:9c:4e"), ":", "")
	for in, want := range map[string]string{
		"PS5-AB9C4E":           "PS5-" + p[6:],
		"Sonos-00D9D1AB9C4E":   "Sonos-" + p,
		"00d9d1ab9c4e0000.lan": p + "0000.lan",
		"build ab9c4e12":       "build ab9c4e12", // a longer hex word is something else
	} {
		if got := a.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestBundleAnonymizesTheLog: the log lines get the same placeholders as the
// map, and DEBUG lines (a plugin's whole stderr) are left out.
func TestBundleAnonymizesTheLog(t *testing.T) {
	topo := map[string]any{"nodes": []any{map[string]any{
		"id": "dev:00:11:32:aa:bb:cc", "label": "Ricardo's NAS", "mac": "00:11:32:aa:bb:cc", "ip": "192.168.1.10",
	}}}
	out, err := Bundle(Input{Topology: topo, Log: []logbuf.Entry{
		{Level: "DEBUG", Component: "plugins", Message: "plugin log", Attrs: []logbuf.Attr{{Key: "stderr", Value: "site Casa Silva"}}},
		{Level: "WARN", Component: "collector", Message: "integration collection failed", Attrs: []logbuf.Attr{
			{Key: "integration", Value: "omada"},
			{Key: "err", Value: "Ricardo's NAS at 00:11:32:aa:bb:cc (177.45.10.2) did not answer"},
			{Key: "req.name", Value: "Ricardo's NAS"},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out["log"])
	s := string(raw)
	for _, gone := range []string{"Casa Silva", "Ricardo", "aa:bb:cc", "177.45.10", "DEBUG"} {
		if strings.Contains(s, gone) {
			t.Errorf("log still holds %q: %s", gone, s)
		}
	}
	for _, kept := range []string{`"integration collection failed"`, `"collector"`, `"omada"`, `00:11:32:00:00:01`, `"WARN"`} {
		if !strings.Contains(s, kept) {
			t.Errorf("log lost %s: %s", kept, s)
		}
	}
}
