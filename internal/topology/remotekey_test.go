package topology

import (
	"testing"

	"github.com/riccardoalv/omini/internal/model"
)

// linkTo is a neighbor of protocol "other" to one of the integration's own
// devices, by its key.
func linkTo(local, name, key string) model.Neighbor {
	return model.Neighbor{
		LocalPort: local, Protocol: model.Ptr(model.NeighborProtocolOther),
		RemoteName: model.Ptr(name), RemoteKey: model.Ptr(key), RemotePlatform: model.Ptr("Docker"),
	}
}

// Two Docker hosts each have a network named "bridge": a container hangs from
// its own host's, found by key, never by the shared name; another integration's
// device with the same key is not it.
func TestNeighborFoundByItsKey(t *testing.T) {
	host := func(ip string) model.Device {
		return model.Device{Key: "docker:" + ip, Name: "docker-" + ip, Host: model.Ptr(ip)}
	}
	network := func(ip string) model.Device {
		nb := linkTo("docker0", "docker-"+ip, "docker:"+ip)
		nb.RemoteIP = model.Ptr(ip)
		return model.Device{
			Key: "docker:" + ip + ":net:bridge", Name: "bridge", Neighbors: []model.Neighbor{nb},
			VirtualNetwork: &model.VirtualNetwork{Driver: model.Ptr("bridge")},
		}
	}
	container := func(ip, name string) model.Device {
		return model.Device{
			Key: "docker:" + ip + ":" + name, Name: name,
			Neighbors: []model.Neighbor{linkTo("bridge", "bridge", "docker:"+ip+":net:bridge")},
		}
	}
	a, b := "192.0.2.5", "192.0.2.6"
	topo := Build([]Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{
			host(a), network(a), container(a, "app"),
			host(b), network(b), container(b, "db"),
		}},
		// Another integration: same key, not the same device.
		{IntegrationID: 2, Online: true, Devices: []model.Device{
			{Key: "docker:" + b + ":net:bridge", Name: "bridge", Host: model.Ptr("192.0.2.99")},
		}},
	})
	links := map[string]bool{} // either way: with no router, the map has no center to orient them
	for _, e := range topo.Edges {
		links[e.Source+">"+e.Target], links[e.Target+">"+e.Source] = true, true
	}
	for _, want := range []string{
		"dev:1:docker:192.0.2.5>dev:1:docker:192.0.2.5:net:bridge",
		"dev:1:docker:192.0.2.5:net:bridge>dev:1:docker:192.0.2.5:app",
		"dev:1:docker:192.0.2.6>dev:1:docker:192.0.2.6:net:bridge",
		"dev:1:docker:192.0.2.6:net:bridge>dev:1:docker:192.0.2.6:db",
	} {
		if !links[want] {
			t.Errorf("missing link %s; have %v", want, links)
		}
	}
	for _, wrong := range []string{
		"dev:1:docker:192.0.2.5:net:bridge>dev:1:docker:192.0.2.6:db",
		"dev:2:docker:192.0.2.6:net:bridge>dev:1:docker:192.0.2.6:db",
	} {
		if links[wrong] {
			t.Errorf("container hung from another network: %s", wrong)
		}
	}
}

// A host the map cannot place (an agent without an address) is still above
// its networks, however many containers a network links.
func TestHostStaysAboveItsNetworks(t *testing.T) {
	host := model.Device{Key: "docker:edge-7", Name: "office"}
	net := model.Device{
		Key: "docker:edge-7:net:acme_back", Name: "acme_back",
		Neighbors:      []model.Neighbor{linkTo("acme_back", "office", "docker:edge-7")},
		VirtualNetwork: &model.VirtualNetwork{Driver: model.Ptr("bridge")},
	}
	devices := []model.Device{host, net}
	for _, name := range []string{"app", "db", "cache"} {
		devices = append(devices, model.Device{
			Key: "docker:edge-7:" + name, Name: name, Container: &model.Container{Name: model.Ptr(name)},
			Neighbors: []model.Neighbor{linkTo("acme_back", "acme_back", "docker:edge-7:net:acme_back")},
		})
	}
	topo := Build([]Source{{IntegrationID: 1, Online: true, Devices: devices}})
	for _, e := range topo.Edges {
		if e.Target == "dev:1:docker:edge-7" {
			t.Fatalf("the host hangs below %s", e.Source)
		}
	}
}

// A container's or a network's name is no one else's: another integration's
// neighbor named like it is not linked to it.
func TestInsideDevicesLendNoName(t *testing.T) {
	topo := Build([]Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{{
			Key: "docker:192.0.2.5:pihole", Name: "pihole", Container: &model.Container{Name: model.Ptr("pihole")},
		}}},
		{IntegrationID: 2, Online: true, Devices: []model.Device{{
			Key: "aa:bb:cc:00:00:01", Name: "sw1",
			Neighbors: []model.Neighbor{{LocalPort: "port3", Protocol: model.Ptr(model.NeighborProtocolLldp), RemoteName: model.Ptr("pihole")}},
		}}},
	})
	for _, e := range topo.Edges {
		if e.Source == "dev:1:docker:192.0.2.5:pihole" || e.Target == "dev:1:docker:192.0.2.5:pihole" {
			t.Fatalf("the switch's neighbor was taken for the container: %+v", e)
		}
	}
}

// A Docker host read on 127.0.0.1 (a socket proxy on the machine Omini runs
// on) is that machine: it takes the address of Omini's machine the network
// sees, and its MAC, so it is one node with the client seen there.
func TestDeviceReachedOnLoopbackIsOminisMachine(t *testing.T) {
	const mac = "aa:bb:cc:00:01:00"
	router := model.Device{
		Key: "aa:bb:cc:00:00:01", Name: "gw", Role: model.Ptr(model.DeviceRoleRouter), Host: model.Ptr("192.168.1.1"),
		Arp: []model.ArpEntry{{IP: "192.168.1.100", MAC: mac, Interface: model.Ptr("lan")}},
	}
	host := model.Device{Key: "docker:127.0.0.1", Name: "server1", Host: model.Ptr("127.0.0.1")}
	net := model.Device{
		Key: "docker:127.0.0.1:net:acme_back", Name: "acme_back",
		Neighbors:      []model.Neighbor{linkTo("acme_back", "server1", "docker:127.0.0.1")},
		VirtualNetwork: &model.VirtualNetwork{Driver: model.Ptr("bridge")},
	}
	sources := []Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{router}},
		{IntegrationID: 8, Online: true, Devices: []model.Device{host, net}},
	}
	// Omini's machine: a Docker bridge address first, the LAN one after.
	topo := BuildWith(sources, Options{Self: []string{"172.17.0.1", "192.168.1.100"}, SelfName: "Server1.lan"})
	var hostNode *Node
	for i, n := range topo.Nodes {
		if n.MAC == mac {
			if hostNode != nil {
				t.Fatalf("two nodes for one machine: %s and %s", hostNode.ID, n.ID)
			}
			hostNode = &topo.Nodes[i]
		}
	}
	if hostNode == nil || hostNode.ID != "dev:8:docker:127.0.0.1" || hostNode.IP != "192.168.1.100" {
		t.Fatalf("the Docker host is the machine at 192.168.1.100: %+v", hostNode)
	}
	if model.Deref(sources[1].Devices[0].Host) != "127.0.0.1" {
		t.Fatal("the collected data stays as it came")
	}
	linked := false
	for _, e := range topo.Edges {
		linked = linked || (e.Source == hostNode.ID && e.Target == "dev:8:docker:127.0.0.1:net:acme_back")
	}
	if !linked {
		t.Fatalf("its network hangs under it: %+v", topo.Edges)
	}
	// Omini not on the network it scans (its own container network): no
	// address of its machine is seen, the host keeps its loopback address.
	topo = BuildWith(sources, Options{Self: []string{"172.18.0.5"}, SelfName: "server1"})
	for _, n := range topo.Nodes {
		if n.ID == "dev:8:docker:127.0.0.1" && n.IP != "127.0.0.1" {
			t.Fatalf("no address of Omini's machine seen, yet it took %s", n.IP)
		}
	}
}

// A device at a loopback address that is not named like Omini's machine (a
// tunnel or a shim on 127.0.0.1 to another machine) is not that machine: it
// keeps its own node, and two of them are not one machine either.
func TestLoopbackDeviceNamedOtherwiseStaysApart(t *testing.T) {
	const mac = "aa:bb:cc:00:01:00"
	router := model.Device{
		Key: "aa:bb:cc:00:00:01", Name: "gw", Role: model.Ptr(model.DeviceRoleRouter), Host: model.Ptr("192.168.1.1"),
		Arp: []model.ArpEntry{{IP: "192.168.1.100", MAC: mac, Interface: model.Ptr("lan")}},
	}
	sources := []Source{
		{IntegrationID: 1, Online: true, Devices: []model.Device{router}},
		{IntegrationID: 8, Online: true, Devices: []model.Device{{Key: "docker:127.0.0.1", Name: "vps1", Host: model.Ptr("127.0.0.1")}}},
		{IntegrationID: 9, Online: true, Devices: []model.Device{{Key: "docker:127.0.0.1", Name: "vps2", Host: model.Ptr("127.0.0.1")}}},
	}
	for _, name := range []string{"server1", ""} { // another name, or none known
		topo := BuildWith(sources, Options{Self: []string{"192.168.1.100"}, SelfName: name})
		for _, id := range []string{"dev:8:docker:127.0.0.1", "dev:9:docker:127.0.0.1"} {
			n := nodeByID(topo, id)
			if n == nil {
				t.Fatalf("self %q: %s merged away", name, id)
			}
			if n.IP != "127.0.0.1" || n.MAC != "" {
				t.Fatalf("self %q: %s took Omini's machine: %+v", name, id, n)
			}
		}
	}
}

func nodeByID(topo Topology, id string) *Node {
	for i := range topo.Nodes {
		if topo.Nodes[i].ID == id {
			return &topo.Nodes[i]
		}
	}
	return nil
}
