package topology_test

import (
	"slices"
	"testing"

	"github.com/riccardoalv/omini/internal/classify"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// TestScanEvidenceReachesTheNode: a camera's ONVIF answer and a web
// interface's certificate go with the host into its node, and from there
// to the classifier.
func TestScanEvidenceReachesTheNode(t *testing.T) {
	cert := &model.TlsCertificate{
		SubjectCn: model.Ptr("nvr.silva.home"), DnsNames: []string{"nvr.silva.home", "nvr"},
		IssuerCn: model.Ptr("nvr.silva.home"), IssuerOrg: model.Ptr("Hikvision"),
	}
	scan := model.Device{
		Key: "net:10.10.30.0/24", Name: "Network 10.10.30.0/24", Role: model.Ptr(model.DeviceRoleUnknown),
		Hosts: []model.Host{{
			IP: "10.10.30.5", OpenPorts: []uint16{443, 554},
			Web:   []model.WebService{{Port: 443, URL: "https://10.10.30.5/", Cert: cert}},
			Onvif: &model.Onvif{Name: model.Ptr("HIKVISION"), Hardware: model.Ptr("DS-7608NI-K2"), DeviceTypes: []string{"video_encoder"}},
		}},
	}
	topo := topology.Build([]topology.Source{{IntegrationID: 2, Online: true, Devices: []model.Device{scan}}})
	for i := range topo.Nodes {
		n := &topo.Nodes[i]
		if n.IP != "10.10.30.5" {
			continue
		}
		if n.Onvif == nil || len(n.Web) != 1 || n.Web[0].Cert != cert {
			t.Fatalf("node = %+v", n)
		}
		var in classify.Input
		n.Evidence(&in, nil)
		if !slices.Equal(in.CertNames, []string{"nvr.silva.home", "nvr"}) || !slices.Equal(in.CertIssuers, []string{"Hikvision", "nvr.silva.home"}) ||
			in.ONVIF == nil || in.ONVIF.Hardware != "DS-7608NI-K2" {
			t.Errorf("classifier input = %+v (onvif %+v)", in, in.ONVIF)
		}
		var skipped classify.Input
		n.Evidence(&skipped, map[int]bool{443: true})
		if len(skipped.CertNames)+len(skipped.CertIssuers) != 0 {
			t.Errorf("the certificate of a skipped port is used: %+v", skipped)
		}
		return
	}
	t.Fatal("no node for the scanned host")
}
