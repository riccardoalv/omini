package collector

import (
	"strings"
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

func tcp(port, target uint16) model.ContainerPort {
	p := model.ContainerPortProtocolTcp
	return model.ContainerPort{Port: port, Protocol: &p, TargetPort: &target}
}

func udp(port uint16) model.ContainerPort {
	p := model.ContainerPortProtocolUdp
	return model.ContainerPort{Port: port, Protocol: &p}
}

// containerNode is a container device as the topology has it: no address of
// its own, linked to its host by a neighbor of protocol "other".
func containerNode(host, hostIP, name, image, stack string, ports ...model.ContainerPort) (topology.Node, topology.Edge) {
	other := model.NeighborProtocolOther
	id := "dev:docker:" + hostIP + ":" + name
	running, replicas := uint64(1), uint64(1)
	state := "running"
	ct := &model.Container{Name: &name, Image: &image, State: &state, Ports: ports, Running: &running, Replicas: &replicas}
	if stack != "" {
		ct.Stack = &stack
	}
	n := topology.Node{
		ID: id, Kind: topology.KindDevice, Label: name, Online: true,
		Device: &model.Device{
			Key: "docker:" + hostIP + ":" + name, Name: name, Container: ct,
			Neighbors: []model.Neighbor{{LocalPort: "ingress", Protocol: &other, RemoteIP: &hostIP, RemotePlatform: new("Docker")}},
		},
	}
	return n, topology.Edge{ID: "e:" + host + "|" + id, Source: host, Target: id, Kind: topology.EdgeLLDP}
}

// master is the maintainer's Swarm manager: a Proxmox VM whose scan found apps.
func master() topology.Node {
	return classified(topology.Node{
		ID: "dev:bc:24:11:8d:d7:e5", Kind: topology.KindDevice, Label: "master", Online: true, IP: "192.168.1.42",
		Vendor: "Proxmox Server Solutions", OpenPorts: []int{22, 80, 81, 443, 3001, 8096, 9000},
		Web: []topology.WebApp{
			{Port: 81, URL: "http://192.168.1.42:81/", Title: "Login"},
			{Port: 3001, URL: "http://192.168.1.42:3001/", Title: "Uptime Kuma"},
			{Port: 8096, URL: "http://192.168.1.42:8096/", Title: "Jellyfin"},
			{Port: 9000, URL: "http://192.168.1.42:9000/", Title: "Portainer"},
		},
	})
}

func byID(topo topology.Topology) map[string]topology.Node {
	m := map[string]topology.Node{}
	for _, n := range topo.Nodes {
		m[n.ID] = n
	}
	return m
}

func TestAppCarriesTheContainerThatPublishesItsPort(t *testing.T) {
	host := master()
	jf, e1 := containerNode(host.ID, host.IP, "homelab_jellyfin", "lscr.io/linuxserver/jellyfin:latest", "homelab", tcp(8096, 8096))
	pt, e2 := containerNode(host.ID, host.IP, "homelab_portainer", "portainer/portainer-ce:2.21", "homelab", tcp(9000, 9000), tcp(8000, 8000))
	topo := topology.Topology{Nodes: []topology.Node{host, jf, pt}, Edges: []topology.Edge{e1, e2}}
	expandApps(&topo)
	attachContainers(&topo)

	nodes := byID(topo)
	if _, ok := nodes[jf.ID]; ok {
		t.Fatal("a container whose app the scan found is no node of its own")
	}
	if _, ok := nodes[pt.ID]; ok {
		t.Fatal("Portainer's container is its app")
	}
	for _, e := range topo.Edges {
		if e.Source == jf.ID || e.Target == jf.ID || e.Source == pt.ID || e.Target == pt.ID {
			t.Fatalf("edge to a container left: %+v", e)
		}
	}
	app := nodes["app:"+host.ID+":8096"]
	if app.Product != "jellyfin" || app.Container == nil || model.Deref(app.Container.Name) != "homelab_jellyfin" ||
		model.Deref(app.Container.Stack) != "homelab" {
		t.Fatalf("Jellyfin app = %+v (container %+v)", app, app.Container)
	}
	if c := nodes["app:"+host.ID+":9000"].Container; c == nil || model.Deref(c.Name) != "homelab_portainer" {
		t.Fatalf("Portainer app container = %+v", c)
	}
	if c := nodes["app:"+host.ID+":3001"].Container; c != nil {
		t.Fatalf("Uptime Kuma runs in no container Docker reports, got %+v", c)
	}
	apps := 0
	for _, n := range topo.Nodes {
		if n.Kind == topology.KindApp {
			apps++
		}
	}
	if apps != 3 { // Uptime Kuma, Jellyfin, Portainer: nothing duplicated
		t.Fatalf("want 3 apps, got %d: %+v", apps, topo.Nodes)
	}
}

func TestTheContainerImageNamesAnAppItsPortGuessed(t *testing.T) {
	// The maintainer's k3s: Gatus on 3001, a page with no useful title, so the
	// port alone said Uptime Kuma.
	host := master()
	host.Web = []topology.WebApp{
		{Port: 3001, URL: "http://192.168.1.42:3001/", Title: ""},
		{Port: 9000, URL: "http://192.168.1.42:9000/", Title: "Portainer"},
	}
	gatus, e1 := containerNode(host.ID, host.IP, "gatus", "ghcr.io/twin/gatus:latest", "homelab", tcp(3001, 8080))
	// An nginx image in front of Portainer's page: the title wins.
	proxy, e2 := containerNode(host.ID, host.IP, "front", "nginx:1.27", "homelab", tcp(9000, 80))
	topo := topology.Topology{Nodes: []topology.Node{host, gatus, proxy}, Edges: []topology.Edge{e1, e2}}
	expandApps(&topo)
	attachContainers(&topo)

	nodes := byID(topo)
	if a := nodes["app:"+host.ID+":3001"]; a.Product != "gatus" || a.Label != "Gatus" || a.Web[0].App != "gatus" {
		t.Fatalf("app on 3001 = %q %q %+v, want Gatus", a.Product, a.Label, a.Web)
	}
	if a := nodes["app:"+host.ID+":9000"]; a.Product != "portainer" {
		t.Fatalf("app on 9000 = %q, want Portainer (its page says so)", a.Product)
	}
}

func TestContainerWithoutAppBecomesAnAppOfItsImage(t *testing.T) {
	host := master()
	npm, e1 := containerNode(host.ID, host.IP, "homelab_nginx-proxy-manager", "jc21/nginx-proxy-manager:latest", "homelab",
		tcp(80, 80), tcp(443, 443), tcp(81, 81))
	st, e2 := containerNode(host.ID, host.IP, "homelab_speedtest", "registry.local/team/speedy:1", "homelab", tcp(3000, 3000))
	alloy, e3 := containerNode(host.ID, host.IP, "homelab_alloy", "grafana/alloy:latest", "homelab", udp(1514))
	topo := topology.Topology{Nodes: []topology.Node{host, npm, st, alloy}, Edges: []topology.Edge{e1, e2, e3}}
	expandApps(&topo)
	attachContainers(&topo)
	nodes := byID(topo)

	// The scan found a page on 81 it could not name: that is the app's page.
	a := nodes["app:"+host.ID+":81"]
	if a.Kind != topology.KindApp || a.Product != "nginx-proxy-manager" || a.Label != "Nginx Proxy Manager" ||
		a.ParentID != host.ID || len(a.Web) != 1 || a.Web[0].URL != "http://192.168.1.42:81/" || a.Container == nil || !a.Online {
		t.Fatalf("NPM app = %+v", a)
	}
	for _, p := range []string{"80", "443"} {
		if _, ok := nodes["app:"+host.ID+":"+p]; ok {
			t.Fatalf("a container is one app, got one on %s too", p)
		}
	}
	// An image the catalog does not know: named after its service; no web link,
	// since the scan saw no page on its port.
	s := nodes["app:"+host.ID+":3000"]
	if s.Product != "" || s.Label != "speedtest" || len(s.Web) != 0 {
		t.Fatalf("speedtest app = %+v", s)
	}
	// UDP only: an app without a web link.
	al := nodes["app:"+host.ID+":1514"]
	if al.Product != "alloy" || len(al.Web) != 0 || al.Container == nil {
		t.Fatalf("alloy app = %+v", al)
	}
	edges := 0
	for _, e := range topo.Edges {
		if e.Source == host.ID && (e.Target == a.ID || e.Target == s.ID || e.Target == al.ID) {
			edges++
		}
	}
	if edges != 3 {
		t.Fatalf("each container app hangs from its host, got %d edges: %+v", edges, topo.Edges)
	}
	for _, id := range []string{npm.ID, st.ID, alloy.ID} {
		if _, ok := nodes[id]; ok {
			t.Fatalf("%s should be an app, not a device", id)
		}
	}
}

func TestSwarmServiceFoundOnAnotherNodeOfTheMesh(t *testing.T) {
	manager := master()
	worker := classified(topology.Node{
		ID: "dev:bc:24:11:00:00:02", Kind: topology.KindDevice, Label: "worker", Online: true, IP: "192.168.1.43",
		OpenPorts: []int{8096}, Web: []topology.WebApp{{Port: 8096, URL: "http://192.168.1.43:8096/", Title: "Jellyfin"}},
	})
	manager.Web, manager.OpenPorts = nil, nil // the manager's scan found nothing
	jf, e1 := containerNode(manager.ID, manager.IP, "homelab_jellyfin", "jellyfin/jellyfin", "homelab", tcp(8096, 8096))
	jf.Device.Container.Addresses = []string{"192.168.1.43"}
	topo := topology.Topology{Nodes: []topology.Node{manager, worker, jf}, Edges: []topology.Edge{e1}}
	expandApps(&topo)
	attachContainers(&topo)
	nodes := byID(topo)
	if c := nodes["app:"+worker.ID+":8096"].Container; c == nil || model.Deref(c.Name) != "homelab_jellyfin" {
		t.Fatalf("the worker's Jellyfin is served by the service, got %+v", c)
	}
	if _, ok := nodes["app:"+manager.ID+":8096"]; ok {
		t.Fatal("found on the mesh: no second app on the manager")
	}
	if _, ok := nodes[jf.ID]; ok {
		t.Fatal("the service is its app")
	}
}

func TestContainerWithItsOwnAddressStaysADevice(t *testing.T) {
	host := master()
	pihole, e1 := containerNode(host.ID, host.IP, "pihole", "pihole/pihole", "", tcp(80, 80))
	pihole.Device.MACs = []model.MACAddress{"02:42:c0:a8:01:50"}
	pihole.Device.IPs = []string{"192.168.1.80"}
	plain, e2 := containerNode(host.ID, host.IP, "worker", "busybox", "")
	topo := topology.Topology{Nodes: []topology.Node{host, pihole, plain}, Edges: []topology.Edge{e1, e2}}
	attachContainers(&topo)
	nodes := byID(topo)
	if n, ok := nodes[pihole.ID]; !ok || n.Kind != topology.KindDevice {
		t.Fatal("a macvlan container stays a device")
	}
	if _, ok := nodes[plain.ID]; !ok {
		t.Fatal("a container without published ports is left alone")
	}
	if len(topo.Nodes) != 3 {
		t.Fatalf("nothing added, got %+v", topo.Nodes)
	}
}

func TestAContainerThatStaysADeviceIsDrawnAfterItsImage(t *testing.T) {
	host := master()
	// Pods that publish nothing on their node: containers under it.
	cm, e1 := containerNode(host.ID, host.IP, "cert-manager", "quay.io/jetstack/cert-manager-controller:v1.16.2", "cert-manager")
	dns, e2 := containerNode(host.ID, host.IP, "coredns", "rancher/mirrored-coredns-coredns:1.12.0", "kube-system")
	plain, e3 := containerNode(host.ID, host.IP, "worker", "busybox", "")
	// A macvlan container the classifier already named keeps its product.
	pihole, e4 := containerNode(host.ID, host.IP, "dns", "pihole/pihole", "", tcp(80, 80))
	pihole.Device.IPs = []string{"192.168.1.80"}
	pihole.Product = "adguard-home"
	topo := topology.Topology{Nodes: []topology.Node{host, cm, dns, plain, pihole}, Edges: []topology.Edge{e1, e2, e3, e4}}
	attachContainers(&topo)

	nodes := byID(topo)
	for id, want := range map[string]string{cm.ID: "cert-manager", dns.ID: "coredns", plain.ID: "", pihole.ID: "adguard-home"} {
		n, ok := nodes[id]
		if !ok || n.Kind != topology.KindDevice {
			t.Fatalf("%s stays a device, got %+v", id, n)
		}
		if n.Product != want {
			t.Errorf("%s: product %q, want %q", id, n.Product, want)
		}
	}
	if len(topo.Nodes) != 5 {
		t.Fatalf("nothing added, got %+v", topo.Nodes)
	}
}

func TestStoppedServiceAppIsOffline(t *testing.T) {
	host := master()
	c, e := containerNode(host.ID, host.IP, "homelab_tool", "registry.local/tool", "homelab", tcp(7000, 7000))
	zero := uint64(0)
	c.Device.Container.Running = &zero
	topo := topology.Topology{Nodes: []topology.Node{host, c}, Edges: []topology.Edge{e}}
	attachContainers(&topo)
	if a := byID(topo)["app:"+host.ID+":7000"]; a.Online || a.Kind != topology.KindApp {
		t.Fatalf("a service with no replica running is an offline app, got %+v", a)
	}
}

// virtualNet is a container network node on a host: a device that is a
// virtual network, linked to its host.
func virtualNet(host, name string) (topology.Node, topology.Edge) {
	id := "dev:docker:net:" + name
	driver := "bridge"
	n := topology.Node{
		ID: id, Kind: topology.KindDevice, Label: name, Online: true,
		Device: &model.Device{Key: "docker:net:" + name, Name: name, VirtualNetwork: &model.VirtualNetwork{Driver: &driver}},
	}
	return n, topology.Edge{ID: "e:" + host + "|" + id, Source: host, Target: id, Kind: topology.EdgeLLDP}
}

// onNet links a container to a virtual network, the way its neighbor does
// (the container's end is named after the network).
func onNet(net, c string) topology.Edge {
	name := strings.TrimPrefix(net, "dev:docker:net:")
	return topology.Edge{ID: "e:" + net + "|" + c, Source: net, Target: c, SourcePort: "br-acme", TargetPort: name, Kind: topology.EdgeLLDP}
}

func TestContainerAppKeepsItsNetworks(t *testing.T) {
	host := master()
	front, ef := virtualNet(host.ID, "acme_front")
	back, eb := virtualNet(host.ID, "acme_back")
	// Jellyfin: the scan found its app. Speedy: no app found, an app of its own.
	jf, e1 := containerNode(host.ID, host.IP, "acme_jellyfin", "lscr.io/linuxserver/jellyfin:latest", "acme", tcp(8096, 8096))
	st, e2 := containerNode(host.ID, host.IP, "acme_speedy", "registry.local/team/speedy:1", "acme", tcp(3000, 3000))
	st.Device.Neighbors[0].RemoteIP = nil // a host known by name only: its first link that is no network
	topo := topology.Topology{
		Nodes: []topology.Node{host, front, back, jf, st},
		// The network links first: the host is still the one its ports are on.
		Edges: []topology.Edge{onNet(front.ID, jf.ID), onNet(back.ID, jf.ID), onNet(back.ID, st.ID), ef, eb, e1, e2},
	}
	expandApps(&topo)
	attachContainers(&topo)
	nodes := byID(topo)

	jfApp, stApp := nodes["app:"+host.ID+":8096"], nodes["app:"+host.ID+":3000"]
	if jfApp.Container == nil || stApp.Container == nil || stApp.ParentID != host.ID {
		t.Fatalf("apps = %+v / %+v", jfApp, stApp)
	}
	links := map[string]bool{}
	for _, e := range topo.Edges {
		if e.Source == jf.ID || e.Target == jf.ID || e.Source == st.ID || e.Target == st.ID {
			t.Fatalf("edge to a container left: %+v", e)
		}
		if e.Source == back.ID && e.Target == jfApp.ID && (e.SourcePort != "br-acme" || e.TargetPort != "acme_back") {
			t.Fatalf("a moved link keeps its ports: %+v", e)
		}
		links[e.Source+">"+e.Target] = true
	}
	for _, want := range []string{
		front.ID + ">" + jfApp.ID, back.ID + ">" + jfApp.ID, // one app, two networks
		back.ID + ">" + stApp.ID, host.ID + ">" + stApp.ID,
	} {
		if !links[want] {
			t.Fatalf("missing link %s in %+v", want, topo.Edges)
		}
	}
	if _, ok := nodes["app:"+front.ID+":8096"]; ok {
		t.Fatal("a network is not the host the container publishes on")
	}
}

func TestVirtualNetworkAndContainerTypes(t *testing.T) {
	net, _ := virtualNet("dev:host", "immich_default")
	classifyNode(&net)
	if net.Type != "virtual_network" || net.Product != "" {
		t.Fatalf("a network named after an app is still a network: type %q product %q", net.Type, net.Product)
	}
	host := master()
	c, _ := containerNode(host.ID, host.IP, "acme-grafana-1", "grafana/grafana:11", "acme")
	c.Role = "server"
	classifyNode(&c)
	if c.Type != "container" || c.Product != "grafana" {
		t.Fatalf("a container without an address of its own: type %q product %q", c.Type, c.Product)
	}
	ip := "192.168.1.60"
	mv, _ := containerNode(host.ID, host.IP, "acme-pihole", "pihole/pihole", "acme")
	mv.Role, mv.Device.IPs = "server", []string{ip}
	classifyNode(&mv)
	if mv.Type != "server" {
		t.Fatalf("a container with an address of its own stays what it is, got %q", mv.Type)
	}
}

func TestTwoContainersOfOneAppOnOneNetworkMakeOneLink(t *testing.T) {
	host := master()
	back, eb := virtualNet(host.ID, "acme_back")
	a, e1 := containerNode(host.ID, host.IP, "acme-web-1", "nginx:1", "acme", tcp(8096, 80))
	b, e2 := containerNode(host.ID, host.IP, "acme-web-2", "nginx:1", "acme", tcp(8096, 80))
	topo := topology.Topology{
		Nodes: []topology.Node{host, back, a, b},
		Edges: []topology.Edge{eb, e1, e2, onNet(back.ID, a.ID), onNet(back.ID, b.ID)},
	}
	expandApps(&topo)
	attachContainers(&topo)
	ids := map[string]int{}
	for _, e := range topo.Edges {
		ids[e.ID]++
		if ids[e.ID] > 1 {
			t.Fatalf("edge %s twice", e.ID)
		}
	}
	if ids["e:"+back.ID+"|app:"+host.ID+":8096"] != 1 {
		t.Fatalf("the app hangs from its network once: %v", ids)
	}
}
