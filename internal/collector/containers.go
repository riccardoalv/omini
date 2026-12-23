package collector

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/riccardoalv/omini/internal/appicons"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

// attachContainers makes a container that publishes ports on its host the
// app the network scan found there: one node per self-hosted app. An app on
// host H, port P carries the container (or Swarm service) that publishes P on
// H, or on one of the addresses its ports also answer on (a Swarm routing
// mesh); the container is then no node of its own. A container whose ports
// show no app becomes an app of its own under its host, named and drawn
// after its image. A container with an address of its own (macvlan, ipvlan)
// stays a device: its apps come from scanning it. A container that stays a
// device (that one, or one that publishes nothing) is drawn after its image
// when nothing else named its product. Matching is by host and port only: no
// runtime is known here. The container's other links (the virtual networks it
// is on) go to its app.
func attachContainers(topo *topology.Topology) []string {
	byID := make(map[string]*topology.Node, len(topo.Nodes))
	for i := range topo.Nodes {
		byID[topo.Nodes[i].ID] = &topo.Nodes[i]
	}
	type at struct {
		ip   string
		port int
	}
	onHost := map[string]map[int]*topology.Node{} // host node → port → app
	onIP := map[at][]*topology.Node{}
	for i := range topo.Nodes {
		a := &topo.Nodes[i]
		if a.Kind != topology.KindApp {
			continue
		}
		port, err := strconv.Atoi(a.Port)
		if err != nil {
			continue
		}
		if onHost[a.ParentID] == nil {
			onHost[a.ParentID] = map[int]*topology.Node{}
		}
		onHost[a.ParentID][port] = a
		if a.IP != "" {
			onIP[at{a.IP, port}] = append(onIP[at{a.IP, port}], a)
		}
	}
	gone := map[string]bool{}
	var added []topology.Node
	var edges []topology.Edge
	for i := range topo.Nodes {
		c := &topo.Nodes[i]
		if !publishedContainer(*c) {
			productFromImage(c)
			continue
		}
		host := containerHost(topo, byID, c)
		if host == nil {
			continue
		}
		ct := c.Device.Container
		var first *topology.Node // the app that takes the container's other links
		for _, p := range ct.Ports {
			if !webProtocol(p) {
				continue
			}
			var apps []*topology.Node
			if a := onHost[host.ID][int(p.Port)]; a != nil {
				apps = append(apps, a)
			}
			for _, ip := range ct.Addresses {
				apps = append(apps, onIP[at{ip, int(p.Port)}]...)
			}
			for _, a := range apps {
				if a.Container == nil {
					a.Container = ct
					byImage(a, ct)
				}
				if first == nil {
					first = a
				}
			}
		}
		gone[c.ID] = true
		if first != nil {
			edges = append(edges, otherLinks(topo, c.ID, host.ID, first.ID)...)
			continue
		}
		app := containerApp(c, host)
		if byID[app.ID] != nil || slices.ContainsFunc(added, func(n topology.Node) bool { return n.ID == app.ID }) {
			continue // the same service reported by two managers
		}
		added = append(added, app)
		edges = append(edges, topology.Edge{
			ID: "e:" + host.ID + "|" + app.ID, Source: host.ID, Target: app.ID,
			SourcePort: app.Port, Kind: topology.EdgeInferred,
		})
		edges = append(edges, otherLinks(topo, c.ID, host.ID, app.ID)...)
	}
	if len(gone) == 0 {
		return nil
	}
	topo.Nodes = slices.DeleteFunc(topo.Nodes, func(n topology.Node) bool { return gone[n.ID] })
	topo.Edges = slices.DeleteFunc(topo.Edges, func(e topology.Edge) bool { return gone[e.Source] || gone[e.Target] })
	topo.Nodes = append(topo.Nodes, added...)
	topo.Edges = appendNew(topo.Edges, edges)
	ids := make([]string, 0, len(gone))
	for id := range gone {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// productFromImage gives a container device without a product the app its
// image is (a pod of cert-manager, CoreDNS, Loki), so it is drawn with that
// app's icon as the container apps are.
func productFromImage(n *topology.Node) {
	if n.Kind == topology.KindApp || n.Product != "" || n.Device == nil || n.Device.Container == nil {
		return
	}
	if app, ok := appicons.FromImage(model.Deref(n.Device.Container.Image)); ok {
		n.Product = app
	}
}

// appendNew adds the edges not there yet: two containers can stand for one
// app (its port published on two of the host's addresses) on one network.
func appendNew(have, add []topology.Edge) []topology.Edge {
	seen := make(map[string]bool, len(have)+len(add))
	for _, e := range have {
		seen[e.ID] = true
	}
	for _, e := range add {
		if !seen[e.ID] {
			seen[e.ID] = true
			have = append(have, e)
		}
	}
	return have
}

// otherLinks are the links of container c besides the one to its host, moved
// to the app that stands for it: the virtual networks it is on.
func otherLinks(topo *topology.Topology, c, host, app string) []topology.Edge {
	var out []topology.Edge
	for _, e := range topo.Edges {
		var other, port, own string
		switch c {
		case e.Target:
			other, port, own = e.Source, e.SourcePort, e.TargetPort
		case e.Source:
			other, port, own = e.Target, e.TargetPort, e.SourcePort
		default:
			continue
		}
		if other == host || other == app {
			continue
		}
		out = append(out, topology.Edge{
			ID: "e:" + other + "|" + app, Source: other, Target: app, SourcePort: port, TargetPort: own, Kind: e.Kind,
		})
	}
	return out
}

// publishedContainer: a container that publishes ports on its host without an
// address of its own, so it is shown as an app, never as a device.
func publishedContainer(n topology.Node) bool {
	return n.Kind != topology.KindApp && n.Device != nil && n.Device.Container != nil &&
		len(n.Device.Container.Ports) > 0 && !ownAddress(n.Device)
}

// forgetContainers removes from the inventory the containers an older Omini
// recorded as devices before they were shown as apps.
func (c *Collector) forgetContainers(ctx context.Context, gone []string, inventory []store.InventoryEntry) {
	known := make(map[string]bool, len(inventory))
	for _, e := range inventory {
		known[e.ID] = true
	}
	var ids []string
	for _, id := range gone {
		if known[id] {
			ids = append(ids, id)
		}
	}
	// The same container under an older key: a Swarm task's name
	// ("<service>.1.<task id>") before containers were named after their service.
	for _, e := range inventory {
		for _, id := range gone {
			if strings.HasPrefix(e.ID, id+".") {
				ids = append(ids, e.ID)
				break
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	if err := c.store.DeleteInventory(ctx, ids); err != nil {
		slog.Warn("could not forget containers shown as apps", "err", err)
	}
}

// ownAddress: the container is reachable at an address of its own.
func ownAddress(d *model.Device) bool {
	return len(d.MACs) > 0 || len(d.IPs) > 0 || model.Deref(d.Host) != ""
}

// webProtocol: a port a web app can be on (TCP, or not said).
func webProtocol(p model.ContainerPort) bool {
	return p.Protocol == nil || *p.Protocol == model.ContainerPortProtocolTcp
}

// containerHost is the node the container hangs from (its neighbor of
// protocol "other"): the other end of its link, the one at the neighbor's
// address when it has several.
func containerHost(topo *topology.Topology, byID map[string]*topology.Node, c *topology.Node) *topology.Node {
	want := map[string]bool{}
	for _, nb := range c.Device.Neighbors {
		if model.Deref(nb.Protocol) == model.NeighborProtocolOther && nb.RemoteIP != nil {
			want[*nb.RemoteIP] = true
		}
	}
	var first *topology.Node
	for _, e := range topo.Edges {
		other := ""
		switch c.ID {
		case e.Source:
			other = e.Target
		case e.Target:
			other = e.Source
		default:
			continue
		}
		n := byID[other]
		if n == nil || n.Kind == topology.KindApp || virtualNetwork(n) {
			continue
		}
		if want[n.IP] {
			return n
		}
		if first == nil {
			first = n
		}
	}
	return first
}

// virtualNetwork: the node is a virtual network inside a host (a container
// network), never the host a container publishes its ports on.
func virtualNetwork(n *topology.Node) bool {
	return n.Device != nil && n.Device.VirtualNetwork != nil
}

// containerApp is the app node of a container no app was found for: on its
// first port the scan found a web page on, else an open one, else its first
// TCP port; its icon is its image's when the catalog knows it.
func containerApp(c *topology.Node, host *topology.Node) topology.Node {
	ct := c.Device.Container
	ports := slices.Clone(ct.Ports)
	slices.SortStableFunc(ports, func(a, b model.ContainerPort) int {
		return cmp.Compare(portRank(host, a), portRank(host, b))
	})
	p := ports[0]
	app, _ := appicons.FromImage(model.Deref(ct.Image))
	var web []topology.WebApp
	if webProtocol(p) {
		w := topology.WebApp{Port: int(p.Port), App: app}
		// Only a page the scan saw: a published port is not always a web
		// interface (syslog, MQTT...), and a link that leads nowhere is worse
		// than none.
		if i := slices.IndexFunc(host.Web, func(w topology.WebApp) bool { return w.Port == int(p.Port) }); i >= 0 {
			w.URL, w.Title = host.Web[i].URL, host.Web[i].Title
		}
		if w.URL != "" {
			web = []topology.WebApp{w}
		}
	}
	label := containerLabel(ct, c.Label)
	if app != "" {
		label = appicons.DisplayName(app, "")
	}
	port := strconv.Itoa(int(p.Port))
	return topology.Node{
		ID: "app:" + host.ID + ":" + port, Kind: topology.KindApp, Label: label,
		Role: "app", Type: "app", Online: host.Online && containerUp(ct), ParentID: host.ID, Port: port,
		IP: host.IP, Product: app, Web: web, Container: ct,
	}
}

// byImage names an app the scan found after the image its container runs
// when only its usual port named it: Gatus on 3001 is not Uptime Kuma. A
// page whose title names the app keeps that name (an nginx image in front of
// an app's page is not the app).
func byImage(a *topology.Node, ct *model.Container) {
	app, ok := appicons.FromImage(model.Deref(ct.Image))
	if !ok || app == a.Product {
		return
	}
	title := ""
	for i := range a.Web {
		if fromTitle, ok := appicons.Match(a.Web[i].Title); ok && fromTitle == a.Product {
			return
		}
		if strconv.Itoa(a.Web[i].Port) == a.Port {
			a.Web[i].App, title = app, a.Web[i].Title
		}
	}
	a.Product, a.Label = app, appicons.DisplayName(app, title)
}

// portRank orders a container's ports for its app: a web page found by the
// scan, an open port, another TCP port, then the rest.
func portRank(host *topology.Node, p model.ContainerPort) int {
	switch {
	case !webProtocol(p):
		return 3
	case slices.ContainsFunc(host.Web, func(w topology.WebApp) bool { return w.Port == int(p.Port) }):
		return 0
	case slices.Contains(host.OpenPorts, int(p.Port)):
		return 1
	}
	return 2
}

// containerLabel names a container app without a catalog icon: its name
// without its stack ("homelab_speedtest" → "speedtest").
func containerLabel(ct *model.Container, fallback string) string {
	name := cmp.Or(model.Deref(ct.Name), fallback)
	if stack := model.Deref(ct.Stack); stack != "" {
		name = cmp.Or(strings.TrimPrefix(name, stack+"_"), name)
	}
	return name
}

// containerUp: the container runs (a service: at least one replica).
func containerUp(ct *model.Container) bool {
	if ct.Running != nil {
		return *ct.Running > 0
	}
	s := model.Deref(ct.State)
	return s == "" || s == "running"
}
