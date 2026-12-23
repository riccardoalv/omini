package topology_test

import (
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// A name from a Kubernetes cluster's DNS (AdGuard Home in a pod answering
// the reverse lookup) never names a node: the next name, or the address.
func TestClusterNamesNeverNameANode(t *testing.T) {
	scan := model.Device{
		Key: "net:192.168.1.0/24", Name: "Network 192.168.1.0/24", Role: model.Ptr(model.DeviceRoleUnknown),
		Hosts: []model.Host{
			{
				IP: "192.168.1.30", MAC: model.Ptr(model.MACAddress("aa:00:00:00:00:30")),
				Hostnames: []string{"192-168-1-30.adguard.homelab.svc.cluster.local", "nas.lan"},
			},
			{
				IP: "192.168.1.31", MAC: model.Ptr(model.MACAddress("aa:00:00:00:00:31")),
				Hostnames: []string{"10-42-0-7.media.pod.k8s.home"},
			},
		},
	}
	nodes := map[string]topology.Node{}
	for _, n := range topology.Build([]topology.Source{{IntegrationID: 1, Online: true, Devices: []model.Device{scan}}}).Nodes {
		nodes[n.ID] = n
	}
	if n := nodes["mac:aa:00:00:00:00:30"]; n.Hostname != "nas.lan" || n.Label != "nas" {
		t.Errorf("hostname %q label %q, want nas", n.Hostname, n.Label)
	}
	if n := nodes["mac:aa:00:00:00:00:31"]; n.Hostname != "" || n.Label != "192.168.1.31" {
		t.Errorf("hostname %q label %q, want the address", n.Hostname, n.Label)
	}
}
