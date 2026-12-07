package topology_test

import (
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// A router keeps neighbor entries long after the host left: a stale entry
// (not confirmed lately) or a failed one is no proof the host is there. A
// stale entry counts only with a second source: a bound DHCP lease, a MAC
// table, an access point's list or the network scan.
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
