package topology_test

import (
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// A router keeps neighbor entries long after the host left: a stale entry
// (not confirmed lately) or a failed one is no proof the host is there. A
// stale entry counts only with a second source: a DHCP lease without an
// expiry (static), a MAC table, an access point's list or the network scan.
func TestStaleNeighborEntriesAreNotPresence(t *testing.T) {
	state := func(s model.ArpEntryState) *model.ArpEntryState { return &s }
	arp := func(ip, mac string, s *model.ArpEntryState) model.ArpEntry {
		return model.ArpEntry{IP: ip, MAC: model.MACAddress(mac), Interface: model.Ptr("bridge"), State: s}
	}
	router := model.Device{
		Key: "00:0d:b9:00:00:01", Name: "router", Role: model.Ptr(model.DeviceRoleRouter),
		MACs: []model.MACAddress{"00:0d:b9:00:00:01"},
		Arp: []model.ArpEntry{
			arp("192.168.1.10", "aa:00:00:00:00:10", state(model.ArpEntryStateStale)),      // gone
			arp("192.168.1.11", "aa:00:00:00:00:11", state(model.ArpEntryStateStale)),      // + lease
			arp("192.168.1.12", "aa:00:00:00:00:12", state(model.ArpEntryStateReachable)),  // here
			arp("192.168.1.13", "aa:00:00:00:00:13", state(model.ArpEntryStateFailed)),     // gone
			arp("192.168.1.14", "aa:00:00:00:00:14", nil),                                  // unknown: as before
			arp("192.168.1.15", "aa:00:00:00:00:15", state(model.ArpEntryStateStale)),      // + scan
			arp("192.168.1.16", "aa:00:00:00:00:16", state(model.ArpEntryStateDelay)),      // here
			arp("192.168.1.17", "aa:00:00:00:00:17", state(model.ArpEntryStateIncomplete)), // gone
		},
		Ndp: []model.ArpEntry{
			arp("fe80::10", "aa:00:00:00:00:10", state(model.ArpEntryStateStale)), // still gone
			arp("fe80::18", "aa:00:00:00:00:18", state(model.ArpEntryStateStale)), // gone
		},
		DhcpLeases: []model.DhcpLease{{IP: "192.168.1.11", MAC: "aa:00:00:00:00:11"}},
	}
	scan := model.Device{
		Key: "scan", Name: "scan",
		Hosts: []model.Host{{IP: "192.168.1.15", MAC: model.Ptr(model.MACAddress("aa:00:00:00:00:15"))}},
	}
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{router}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{scan}},
	})
	on := map[string]bool{}
	for _, n := range topo.Nodes {
		if n.Kind == topology.KindClient {
			on[n.MAC] = true
		}
	}
	for mac, want := range map[string]bool{
		"aa:00:00:00:00:10": false,
		"aa:00:00:00:00:11": true,
		"aa:00:00:00:00:12": true,
		"aa:00:00:00:00:13": false,
		"aa:00:00:00:00:14": true,
		"aa:00:00:00:00:15": true,
		"aa:00:00:00:00:16": true,
		"aa:00:00:00:00:17": false,
		"aa:00:00:00:00:18": false,
	} {
		if on[mac] != want {
			t.Errorf("%s on the map = %v, want %v", mac, on[mac], want)
		}
	}
}

// A DHCP lease is a second source only while it is bound: one that expired
// before the round is a host that left, like its stale neighbor entry.
func TestStaleNeighborEntryCountsOnlyWithALeaseNotExpired(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	stale := model.ArpEntryStateStale
	router := model.Device{
		Key: "00:0d:b9:00:00:01", Name: "router", Role: model.Ptr(model.DeviceRoleRouter),
		MACs: []model.MACAddress{"00:0d:b9:00:00:01"},
		Arp: []model.ArpEntry{
			{IP: "192.168.1.20", MAC: "aa:00:00:00:00:20", State: &stale},
			{IP: "192.168.1.21", MAC: "aa:00:00:00:00:21", State: &stale},
			{IP: "192.168.1.22", MAC: "aa:00:00:00:00:22", State: &stale},
		},
		Ndp: []model.ArpEntry{
			{IP: "2001:db8::23", MAC: "aa:00:00:00:00:23", State: &stale},
		},
		DhcpLeases: []model.DhcpLease{
			{IP: "192.168.1.20", MAC: "aa:00:00:00:00:20", ExpiresAt: model.Ptr(now.Add(-time.Minute))}, // expired
			{IP: "192.168.1.21", MAC: "aa:00:00:00:00:21", ExpiresAt: model.Ptr(now.Add(time.Hour))},    // bound
			{IP: "192.168.1.22", MAC: "aa:00:00:00:00:22"},                                              // static
			{IP: "2001:db8::23", MAC: "aa:00:00:00:00:23", ExpiresAt: model.Ptr(now.Add(time.Hour))},    // DHCPv6, bound
		},
	}
	topo := topology.BuildWith([]topology.Source{{IntegrationID: 1, Online: true, Devices: []model.Device{router}}},
		topology.Options{Now: now})
	on := map[string]bool{}
	for _, n := range topo.Nodes {
		if n.Kind == topology.KindClient {
			on[n.MAC] = true
		}
	}
	for mac, want := range map[string]bool{
		"aa:00:00:00:00:20": false,
		"aa:00:00:00:00:21": true,
		"aa:00:00:00:00:22": true,
		"aa:00:00:00:00:23": true,
	} {
		if on[mac] != want {
			t.Errorf("%s on the map = %v, want %v", mac, on[mac], want)
		}
	}
}

// Two routers know the same host: one only from a stale entry, the other
// confirmed it. The confirmed entry wins whichever router comes first, so the
// host is present, with the address the confirming router sees.
func TestConfirmedNeighborEntryReplacesAStaleOne(t *testing.T) {
	stale, reachable := model.ArpEntryStateStale, model.ArpEntryStateReachable
	const host = "aa:00:00:00:00:30"
	a := model.Device{
		Key: "00:0d:b9:00:00:01", Name: "a", Role: model.Ptr(model.DeviceRoleRouter),
		MACs: []model.MACAddress{"00:0d:b9:00:00:01"},
		Arp:  []model.ArpEntry{{IP: "192.168.1.30", MAC: host, State: &stale}},
	}
	b := model.Device{
		Key: "00:0d:b9:00:00:02", Name: "b", Role: model.Ptr(model.DeviceRoleRouter),
		MACs: []model.MACAddress{"00:0d:b9:00:00:02"},
		Arp:  []model.ArpEntry{{IP: "192.168.2.30", MAC: host, State: &reachable}},
	}
	for name, devs := range map[string][]model.Device{"stale first": {a, b}, "confirmed first": {b, a}} {
		topo := topology.Build([]topology.Source{
			{IntegrationID: 1, Online: true, Devices: devs[:1]},
			{IntegrationID: 2, Online: true, Devices: devs[1:]},
		})
		var found *topology.Node
		for i, n := range topo.Nodes {
			if n.MAC == host {
				found = &topo.Nodes[i]
			}
		}
		if found == nil {
			t.Errorf("%s: the host is not on the map", name)
			continue
		}
		if found.IP != "192.168.2.30" {
			t.Errorf("%s: the host's address = %q, want the confirmed entry's", name, found.IP)
		}
	}
}

// A failed or incomplete entry maps no address to a MAC: a device reported
// without a MAC does not take the one such an entry has for its address.
func TestUnresolvedNeighborEntryGivesNoMAC(t *testing.T) {
	failed := model.ArpEntryStateFailed
	fw := model.Device{
		Key: "58:9c:fc:00:00:01", Name: "fw", Host: model.Ptr("192.168.1.1"),
		MACs: []model.MACAddress{"58:9c:fc:00:00:01"}, Role: model.Ptr(model.DeviceRoleFirewall),
		Arp: []model.ArpEntry{{IP: "192.168.1.50", MAC: "22:28:4d:00:00:50", State: &failed}},
	}
	pve := model.Device{Key: "proxmox:pve", Name: "pve", Host: model.Ptr("192.168.1.50"), Role: model.Ptr(model.DeviceRoleServer)}
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{fw}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{pve}},
	})
	for _, n := range topo.Nodes {
		if n.MAC == "22:28:4d:00:00:50" {
			t.Errorf("%s took the MAC of a failed entry", n.ID)
		}
	}
}
