package topology

import (
	"slices"

	"github.com/riccardoalv/omini/internal/model"
)

// cable is a switch port a guest's own card is plugged into.
type cable struct {
	port  portKey
	iface string // the guest's interface with that card's MAC
}

// passedThrough finds the cables of a virtual machine's cards that its
// hypervisor does not list among the VM's NICs (asVM is the hypervisor's
// report of it, the one with the link to its host): a card passed through
// to the guest (PCI passthrough), cabled to a switch port of its own. Such a
// MAC learned alone on a port where none of the host's MACs is learned is
// that cable: the guest hangs there, not below its host. A virtio NIC the
// hypervisor lists, even alone on a port, is on the host's bridge: never one.
func (b *builder) passedThrough(id string, asVM *model.Device, host string) []cable {
	listed := map[model.MACAddress]bool{}
	for _, m := range deviceMACs(asVM) {
		listed[m] = true
	}
	hostPorts := map[portKey]bool{}
	if h := b.nodes[host]; h != nil && h.Device != nil {
		for _, m := range deviceMACs(h.Device) {
			for _, p := range b.fdbPorts[m] {
				hostPorts[p] = true
			}
		}
	}
	ifaces := map[model.MACAddress]string{}
	var macs []model.MACAddress
	for _, d := range b.sources[id] {
		for _, i := range d.Interfaces {
			if i.MAC != nil && ifaces[*i.MAC] == "" {
				ifaces[*i.MAC] = i.Name
			}
		}
		for _, m := range deviceMACs(d) {
			if !listed[m] && !slices.Contains(macs, m) {
				macs = append(macs, m)
			}
		}
	}
	slices.Sort(macs)
	var out []cable
	for _, m := range macs {
		for _, p := range b.fdbPorts[m] {
			_, uplink := b.uplinks[p]
			if p.node == id || p.node == host || hostPorts[p] || !b.cabled(m, p, uplink) {
				continue
			}
			out = append(out, cable{port: p, iface: ifaces[m]})
		}
	}
	return out
}

// bridgeMACs gives a hypervisor the MAC of a bridge it does not report (the
// Proxmox API gives no MAC of the host's cards). A bridge with one physical
// port and no address of the host's carries only its guests' traffic and its
// own (a Linux bridge sends with its port's MAC). On a switch port where its
// guests' NICs are learned and nothing else but one MAC nobody reports, that
// MAC is the bridge's: the host's, not a client of its own. Two unknown MACs
// there (gear between the switch and the host), or candidates that disagree,
// and nothing is inferred.
func (b *builder) bridgeMACs(managed []string) {
	type bridgeRef struct{ host, name string }
	guests := map[bridgeRef][]model.MACAddress{}
	for _, id := range managed {
		for _, d := range b.sources[id] {
			for i := range d.Neighbors {
				nb := &d.Neighbors[i]
				if model.Deref(nb.Protocol) != model.NeighborProtocolOther || model.Deref(nb.RemotePort) == "" {
					continue
				}
				host := b.lookup(b.reportedBy[d], nb)
				if host == "" || host == id || b.nodes[host].Kind != KindDevice {
					continue
				}
				if m := ifaceMAC(d, nb.LocalPort); m != "" {
					ref := bridgeRef{host, *nb.RemotePort}
					guests[ref] = append(guests[ref], m)
				}
			}
		}
	}
	onPort := map[portKey][]model.MACAddress{}
	for m, ports := range b.fdbPorts {
		for _, p := range ports {
			onPort[p] = append(onPort[p], m)
		}
	}
	found := map[model.MACAddress][]bridgeRef{}
	for ref, macs := range guests {
		if !b.silentBridge(ref.host, ref.name) {
			continue
		}
		mine := map[model.MACAddress]bool{}
		var ports []portKey
		for _, g := range macs {
			mine[g] = true
			ports = append(ports, b.fdbPorts[g]...)
		}
		var cand model.MACAddress
		agree := true
		for _, p := range ports {
			var unknown []model.MACAddress
			conclusive := true
			for _, m := range onPort[p] {
				if mine[m] {
					continue
				}
				if _, known := b.byMAC[m]; known || m.IsGroup() || m.IsRandomized() || m.IsVirtualRouter() {
					conclusive = false // the port carries more than this bridge
					break
				}
				unknown = append(unknown, m)
			}
			if !conclusive || len(unknown) != 1 {
				continue
			}
			if cand != "" && cand != unknown[0] {
				agree = false
			}
			cand = unknown[0]
		}
		if cand == "" || !agree {
			continue
		}
		// Learned only where the bridge's guests are: nowhere on its own.
		if !allIn(b.fdbPorts[cand], ports) {
			continue
		}
		found[cand] = append(found[cand], ref)
	}
	for m, refs := range found {
		if len(refs) != 1 {
			continue // the one MAC of two bridges: neither is sure
		}
		n := b.nodes[refs[0].host]
		d := *n.Device // a copy: the collected data stays as it came
		d.MACs = append(slices.Clone(d.MACs), m)
		n.Device = &d
		b.byMAC[m] = n.ID
	}
}

// silentBridge: the host's bridge has one physical port and neither has a
// MAC or an address (nor has a VLAN on it): the host does not talk there, so
// nothing else (ARP, a lease) can tell its MAC.
func (b *builder) silentBridge(host, name string) bool {
	var ifaces []model.Interface
	for _, d := range b.sources[host] {
		ifaces = append(ifaces, d.Interfaces...)
	}
	byName := map[string]model.Interface{}
	for _, i := range ifaces {
		byName[i.Name] = i
		if model.Deref(i.Parent) == name && len(i.IPs) > 0 {
			return false
		}
	}
	br, ok := byName[name]
	if !ok || model.Deref(br.Type) != model.InterfaceTypeBridge || br.MAC != nil || len(br.IPs) > 0 || len(br.Members) != 1 {
		return false
	}
	port, ok := byName[br.Members[0]]
	return ok && model.Deref(port.Type) == model.InterfaceTypeEthernet && port.MAC == nil && len(port.IPs) == 0
}

// ifaceMAC is the MAC of a device's interface, else the device's only MAC.
func ifaceMAC(d *model.Device, name string) model.MACAddress {
	for _, i := range d.Interfaces {
		if i.Name == name && i.MAC != nil {
			return *i.MAC
		}
	}
	if macs := deviceMACs(d); len(macs) == 1 {
		return macs[0]
	}
	return ""
}

func allIn(ports, in []portKey) bool {
	for _, p := range ports {
		if !slices.Contains(in, p) {
			return false
		}
	}
	return true
}
