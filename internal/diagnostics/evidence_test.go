package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/topology"
)

// TestBundleHidesCertificateAndONVIFNames: a web interface's certificate is
// made for the owner's names and domain (and may be issued by the owner's
// own authority), and a camera's ONVIF name and location are the owner's:
// all become placeholders, in the evidence too; the camera's model stays.
func TestBundleHidesCertificateAndONVIFNames(t *testing.T) {
	cert := &model.TlsCertificate{
		SubjectCn: model.Ptr("nas.ferreira-family.net"),
		DnsNames:  []string{"nas.ferreira-family.net", "*.ferreira-family.net", "photos.ferreira-family.net"},
		IssuerCn:  model.Ptr("Ferreira Home Root CA"), IssuerOrg: model.Ptr("Ferreira Household"),
	}
	cam := &model.Onvif{
		Xaddrs: []string{"http://192.168.1.64/onvif/device_service", "http://cam-garagem.ferreira-family.net/onvif/device_service"},
		Name:   model.Ptr("Garagem Ferreira"), Hardware: model.Ptr("DS-2CD2143G2-I"), Location: model.Ptr("city/Curitiba Batel"),
		DeviceTypes: []string{"video_encoder"},
	}
	gw := model.Device{Key: "gw:192.168.1.1", Hosts: []model.Host{{
		IP: "192.168.1.10", Web: []model.WebService{{Port: 5001, URL: "https://192.168.1.10:5001/", Cert: cert}}, Onvif: cam,
	}}}
	topo := topology.Topology{Nodes: []topology.Node{
		{ID: "gw:192.168.1.1", Kind: topology.KindDevice, IP: "192.168.1.1", Device: &gw},
		{
			ID: "ip:192.168.1.10", Kind: topology.KindClient, IP: "192.168.1.10", Type: "nas",
			Web:     []topology.WebApp{{Port: 5001, URL: "https://192.168.1.10:5001/", Cert: cert}},
			Reasons: []string{"cert:Ferreira Household", "cert:photos.ferreira-family.net"},
		},
		{
			ID: "ip:192.168.1.64", Kind: topology.KindClient, IP: "192.168.1.64", Type: "camera", Model: "DS-2CD2143G2-I",
			Onvif: cam, Reasons: []string{"onvif:Garagem Ferreira", "onvif:DS-2CD2143G2-I"},
		},
	}}
	out, err := Bundle(Input{Topology: topo})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	s := string(raw)
	for _, secret := range []string{"ferreira", "Ferreira", "photos", "Garagem", "Curitiba", "Batel", "cam-garagem"} {
		if strings.Contains(s, secret) {
			t.Errorf("bundle still holds %q:\n%s", secret, s)
		}
	}
	for _, kept := range []string{
		`"DS-2CD2143G2-I"`, `"onvif:DS-2CD2143G2-I"`, `"video_encoder"`, `"http://192.168.1.64/onvif/device_service"`,
		`"cert:name-`, `"onvif:name-`, `"subject_cn":"name-`, `"issuer_org":"name-`, `"https://192.168.1.10:5001/"`,
	} {
		if !strings.Contains(s, kept) {
			t.Errorf("bundle lost %s:\n%s", kept, s)
		}
	}
}
