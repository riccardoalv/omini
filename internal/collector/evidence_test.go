package collector

import (
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// TestNodesAreClassifiedByONVIFAndCertificates: the scan's new evidence
// reaches the classifier through the node.
func TestNodesAreClassifiedByONVIFAndCertificates(t *testing.T) {
	cam := classified(topology.Node{
		ID: "cam", Kind: topology.KindClient, OpenPorts: []int{80},
		Onvif: &model.Onvif{Name: model.Ptr("Reolink"), Hardware: model.Ptr("RLC-510A")},
	})
	if cam.Type != "camera" || cam.Brand != "reolink" {
		t.Errorf("ONVIF host: type %q, brand %q (%v)", cam.Type, cam.Brand, cam.Reasons)
	}
	nas := classified(topology.Node{
		ID: "nas", Kind: topology.KindClient, OpenPorts: []int{5001},
		Web: []topology.WebApp{{Port: 5001, URL: "https://192.168.1.10:5001/", Cert: &model.TlsCertificate{
			SubjectCn: model.Ptr("nas.silva.home"), IssuerOrg: model.Ptr("Synology Inc."),
		}}},
	})
	if nas.Type != "nas" || nas.Product != "synology" {
		t.Errorf("Synology certificate: type %q, product %q (%v)", nas.Type, nas.Product, nas.Reasons)
	}
}

// TestAppCertificateDoesNotNameTheHost: a VM running an app keeps the app's
// certificate with the app, not as evidence of what the VM is.
func TestAppCertificateDoesNotNameTheHost(t *testing.T) {
	vm := classified(topology.Node{
		ID: "vm", Kind: topology.KindClient, Vendor: "Proxmox Server Solutions", OpenPorts: []int{22, 8096},
		Banners: []string{"SSH-2.0-OpenSSH_10.2p1 Ubuntu-2ubuntu3.6"},
		Titles:  []string{"Jellyfin"},
		Web: []topology.WebApp{{Port: 8096, URL: "https://192.168.1.42:8096/", Title: "Jellyfin", Cert: &model.TlsCertificate{
			IssuerOrg: model.Ptr("Jellyfin"),
		}}},
	})
	topo := topology.Topology{Nodes: []topology.Node{vm}}
	expandApps(&topo)
	if host := topo.Nodes[0]; host.Product != "" || host.OS != "ubuntu" {
		t.Fatalf("host: product %q, os %q (%v)", host.Product, host.OS, host.Reasons)
	}
}
