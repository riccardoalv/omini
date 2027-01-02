package topology_test

import (
	"sort"
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// Issue #124. A managed switch's port goes to an unmanaged switch, which
// forwards LLDP frames untouched. One machine behind it speaks LLDP (a
// Hyper-V host), so the managed switch lists it as its neighbor on that port;
// a NAS and a printer behind it are only in the port's MAC table. An
// integration declares the unmanaged switch: its uplink and what is cabled
// to it.
const (
	msMAC      = model.MACAddress("e0:46:ee:00:00:01") // MS510TXPP, read over SNMP
	hostMAC    = model.MACAddress("00:15:5d:00:00:10") // HOMEONE, Hyper-V host
	nasMAC     = model.MACAddress("00:11:32:00:00:20") // NAS
	printerMAC = model.MACAddress("00:bb:c1:00:00:30") // printer
	uplink     = "mg6"
)

func managedSwitch() model.Device {
	return model.Device{
		Key: string(msMAC), Name: "MS510TXPP", Role: model.Ptr(model.DeviceRoleSwitch), MACs: []model.MACAddress{msMAC},
		Neighbors: []model.Neighbor{lldp(uplink, hostMAC, "HOMEONE", "Windows Server")},
		Fdb: []model.FdbEntry{
			{MAC: hostMAC, Port: uplink}, {MAC: nasMAC, Port: uplink}, {MAC: printerMAC, Port: uplink},
		},
	}
}

// The Hyper-V host, from its own integration.
func hyperVHost() model.Device {
	return model.Device{
		Key: string(hostMAC), Name: "HOMEONE", Role: model.Ptr(model.DeviceRoleServer), MACs: []model.MACAddress{hostMAC},
		Host: model.Ptr("192.168.1.10"),
	}
}

// The unmanaged switch declared by an integration: its uplink (the managed
// switch's mg6) and what is cabled to it.
func declaredUnmanagedSwitch() model.Device {
	other := model.Ptr(model.NeighborProtocolOther)
	m := msMAC
	h := hostMAC
	return model.Device{
		Key: "xs505m", Name: "Netgear XS505M", Role: model.Ptr(model.DeviceRoleSwitch),
		Neighbors: []model.Neighbor{
			{Protocol: other, LocalPort: "xmg9", RemoteMAC: &m, RemotePort: model.Ptr(uplink)},
			{Protocol: other, LocalPort: "xmg1", RemoteMAC: &h},
		},
	}
}

// links lists the map's links as "a@port-b@port", each end sorted.
func links(t topology.Topology) []string {
	var out []string
	for _, e := range t.Edges {
		a, b := e.Source+"@"+e.SourcePort, e.Target+"@"+e.TargetPort
		if b < a {
			a, b = b, a
		}
		out = append(out, a+" - "+b)
	}
	sort.Strings(out)
	return out
}

// infraLinks lists the devices and segments a node is linked to.
func infraLinks(t topology.Topology, id string) []string {
	kinds := map[string]topology.NodeKind{}
	for _, n := range t.Nodes {
		kinds[n.ID] = n.Kind
	}
	var out []string
	for _, e := range t.Edges {
		other := ""
		switch id {
		case e.Source:
			other = e.Target
		case e.Target:
			other = e.Source
		}
		if k := kinds[other]; k == topology.KindDevice || k == topology.KindSegment || k == topology.KindUnmanaged {
			out = append(out, other)
		}
	}
	sort.Strings(out)
	return out
}

// With the unmanaged switch declared, the host hangs from it, and the
// managed switch's port has one link: the one to the unmanaged switch. The
// LLDP neighbor seen through it is not a second cable.
func TestDeclaredSwitchInBetweenTakesTheLLDPNeighbor(t *testing.T) {
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{managedSwitch()}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{hyperVHost()}},
		{IntegrationID: 3, Online: true, Devices: []model.Device{declaredUnmanagedSwitch()}},
	})
	ms, host, xs := "dev:"+string(msMAC), "dev:"+string(hostMAC), "dev:3:xs505m"
	all := links(topo)
	onUplink := 0
	for _, e := range topo.Edges {
		if (e.Source == ms && e.SourcePort == uplink) || (e.Target == ms && e.TargetPort == uplink) {
			onUplink++
			if e.Source != xs && e.Target != xs {
				t.Errorf("%s has a link that skips the unmanaged switch: %s - %s", uplink, e.Source, e.Target)
			}
		}
	}
	if onUplink != 1 {
		t.Errorf("%s has %d links, want 1 (to the unmanaged switch): %v", uplink, onUplink, all)
	}
	if up := infraLinks(topo, host); len(up) != 1 || up[0] != xs {
		t.Errorf("the host is cabled to %v, want only the unmanaged switch: %v", up, all)
	}
}

// The machines seen only in the port's MAC table hang from the declared
// switch too, not from the Hyper-V host.
func TestDeclaredSwitchInBetweenTakesThePortsClients(t *testing.T) {
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{managedSwitch()}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{hyperVHost()}},
		{IntegrationID: 3, Online: true, Devices: []model.Device{declaredUnmanagedSwitch()}},
	})
	for _, m := range []model.MACAddress{nasMAC, printerMAC} {
		for _, n := range topo.Nodes {
			if n.ID == "mac:"+string(m) && n.ParentID != "dev:3:xs505m" {
				t.Errorf("%s hangs from %q, want the unmanaged switch", m, n.ParentID)
			}
		}
	}
}

// Nothing declared in between: the LLDP neighbor is cabled to the port, as
// before.
func TestLLDPNeighborStaysWithoutADeclaredSwitch(t *testing.T) {
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{managedSwitch()}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{hyperVHost()}},
	})
	if up := infraLinks(topo, "dev:"+string(hostMAC)); len(up) != 1 || up[0] != "dev:"+string(msMAC) {
		t.Fatalf("the host is cabled to %v, want the managed switch: %v", up, links(topo))
	}
}

// A device declared on the same port that does not name the LLDP neighbor
// takes nothing from it: both stay on the port.
func TestDeclaredDeviceThatDoesNotNameTheNeighbor(t *testing.T) {
	other := declaredUnmanagedSwitch()
	other.Neighbors = other.Neighbors[:1] // only its uplink
	topo := topology.Build([]topology.Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{managedSwitch()}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{hyperVHost()}},
		{IntegrationID: 3, Online: true, Devices: []model.Device{other}},
	})
	if up := infraLinks(topo, "dev:"+string(hostMAC)); len(up) != 1 || up[0] != "dev:"+string(msMAC) {
		t.Fatalf("the host is cabled to %v, want the managed switch: %v", up, links(topo))
	}
}
