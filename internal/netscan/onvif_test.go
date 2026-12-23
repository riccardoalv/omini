package netscan

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/netip"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
)

// TestONVIFProbeMessage: a WS-Discovery Probe for ONVIF video transmitters,
// as cameras expect it (SOAP 1.2, WS-Addressing 2004/08, discovery 2005/04).
func TestONVIFProbeMessage(t *testing.T) {
	id := newUUID()
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Fatalf("message id %q is not a random UUID", id)
	}
	if newUUID() == id {
		t.Error("every probe gets its own message id")
	}
	var env struct {
		XMLName xml.Name
		Header  struct {
			MessageID string `xml:"http://schemas.xmlsoap.org/ws/2004/08/addressing MessageID"`
			To        string `xml:"http://schemas.xmlsoap.org/ws/2004/08/addressing To"`
			Action    string `xml:"http://schemas.xmlsoap.org/ws/2004/08/addressing Action"`
		} `xml:"http://www.w3.org/2003/05/soap-envelope Header"`
		Types string `xml:"Body>Probe>Types"`
	}
	msg := onvifProbe(id)
	if err := xml.Unmarshal(msg, &env); err != nil {
		t.Fatalf("probe is not XML: %v\n%s", err, msg)
	}
	if env.XMLName.Space != "http://www.w3.org/2003/05/soap-envelope" || env.XMLName.Local != "Envelope" {
		t.Errorf("root = %+v", env.XMLName)
	}
	if env.Header.MessageID != "uuid:"+id || env.Header.To != "urn:schemas-xmlsoap-org:ws:2005:04:discovery" ||
		env.Header.Action != "http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe" {
		t.Errorf("header = %+v", env.Header)
	}
	// The prefix of the type must be bound to the ONVIF network namespace.
	if env.Types != "dn:NetworkVideoTransmitter" || !strings.Contains(string(msg), `xmlns:dn="http://www.onvif.org/ver10/network/wsdl"`) {
		t.Errorf("types = %q", env.Types)
	}
	if len(msg) > 1400 {
		t.Errorf("probe is %d bytes: keep it in one unfragmented datagram", len(msg))
	}
}

// TestParseProbeMatches reads a camera's answer (an anonymized Hikvision
// ProbeMatches): its service addresses and its scopes, URL-decoded.
func TestParseProbeMatches(t *testing.T) {
	b, err := os.ReadFile("testdata/onvif-probematch-hikvision.xml")
	if err != nil {
		t.Fatal(err)
	}
	got, ok := parseProbeMatches(b)
	if !ok {
		t.Fatal("ProbeMatches not read")
	}
	want := model.Onvif{
		Xaddrs:      []string{"http://192.168.1.64/onvif/device_service", "http://[fe80::1234:56ff:fe78:9abc]/onvif/device_service"},
		Name:        model.Ptr("HIKVISION Front Door"),
		Hardware:    model.Ptr("DS-2CD2143G2-I"),
		Location:    model.Ptr("city/hangzhou"),
		DeviceTypes: []string{"video_encoder", "ptz"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %s\nwant %s", dump(got), dump(want))
	}
}

func TestParseProbeMatchesScopes(t *testing.T) {
	reply := func(scopes, xaddrs string) []byte {
		return []byte(`<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery">` +
			`<e:Body><d:ProbeMatches><d:ProbeMatch><d:Scopes>` + scopes + `</d:Scopes><d:XAddrs>` + xaddrs +
			`</d:XAddrs></d:ProbeMatch></d:ProbeMatches></e:Body></e:Envelope>`)
	}
	// Dahua style: brand as name, a manufacturer scope, upper-case kinds, two locations.
	got, ok := parseProbeMatches(reply(
		"onvif://www.onvif.org/Name/Dahua onvif://www.onvif.org/mfr/Dahua%20Technology "+
			"ONVIF://www.onvif.org/HARDWARE/NVR4108HS-4KS2 onvif://www.onvif.org/location/country/china "+
			"onvif://www.onvif.org/location/city/hangzhou onvif://www.onvif.org/type/Network_Video_Recorder "+
			"http://example.com/other/scope onvif://www.onvif.org/name/ignored-second-name",
		"http://192.168.1.108/onvif/device_service ftp://192.168.1.108/x not-a-url"))
	if !ok {
		t.Fatal("not read")
	}
	if model.Deref(got.Name) != "Dahua" || model.Deref(got.Manufacturer) != "Dahua Technology" ||
		model.Deref(got.Hardware) != "NVR4108HS-4KS2" || model.Deref(got.Location) != "country/china, city/hangzhou" ||
		!reflect.DeepEqual(got.DeviceTypes, []string{"Network_Video_Recorder"}) ||
		!reflect.DeepEqual(got.Xaddrs, []string{"http://192.168.1.108/onvif/device_service"}) {
		t.Errorf("got %s", dump(got))
	}
	// Invalid percent-encoding is kept as sent.
	if got, _ := parseProbeMatches(reply("onvif://www.onvif.org/name/100%", "")); model.Deref(got.Name) != "100%" {
		t.Errorf("name = %q", model.Deref(got.Name))
	}
}

// TestParseProbeMatchesRejects: what is not a camera's answer gives nothing,
// and what a device sends is capped.
func TestParseProbeMatchesRejects(t *testing.T) {
	fixture, err := os.ReadFile("testdata/onvif-probematch-hikvision.xml")
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{
		"empty":     nil,
		"garbage":   []byte("\x00\x01HTTP/1.1 200 OK\r\n\r\n"),
		"our probe": onvifProbe(newUUID()), // the probe looped back to us
		"truncated": fixture[:len(fixture)/2],
		"no match":  []byte(`<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope"><e:Body><ProbeMatches/></e:Body></e:Envelope>`),
		"empty match": []byte(`<e:Envelope xmlns:e="http://www.w3.org/2003/05/soap-envelope"><e:Body><ProbeMatches>` +
			`<ProbeMatch><Scopes>onvif://www.onvif.org/Profile/Streaming</Scopes></ProbeMatch></ProbeMatches></e:Body></e:Envelope>`),
		"oversized": append(append([]byte(nil), fixture...), []byte("<!--"+strings.Repeat("x", onvifMaxReply)+"-->")...),
	} {
		if got, ok := parseProbeMatches(b); ok {
			t.Errorf("%s: read as %s", name, dump(got))
		}
	}

	var scopes []string
	for i := range 100 {
		scopes = append(scopes, "onvif://www.onvif.org/type/t"+strings.Repeat("x", i%50)+string(rune('a'+i%26)))
	}
	scopes = append(scopes, "onvif://www.onvif.org/name/never-read-past-the-cap") // scope 102
	long := "onvif://www.onvif.org/hardware/" + strings.Repeat("é", 500)
	xaddrs := strings.Repeat("http://10.0.0.1/onvif ", 3)
	for i := range 20 {
		xaddrs += fmt.Sprintf("http://10.0.0.%d/onvif ", i+2)
	}
	b := []byte(`<Envelope><Body><ProbeMatches><ProbeMatch><Scopes>` + long + " " + strings.Join(scopes, " ") +
		`</Scopes><XAddrs>` + xaddrs + `</XAddrs></ProbeMatch></ProbeMatches></Body></Envelope>`)
	got, ok := parseProbeMatches(b)
	if !ok {
		t.Fatal("capped reply not read")
	}
	if len(got.DeviceTypes) != onvifMaxTypes || len(got.Xaddrs) != onvifMaxXAddrs || got.Name != nil {
		t.Errorf("%d types, %d addresses, name %v", len(got.DeviceTypes), len(got.Xaddrs), got.Name)
	}
	if h := model.Deref(got.Hardware); len(h) > onvifMaxString || !strings.HasPrefix(h, "éé") || strings.ContainsRune(h, '�') {
		t.Errorf("hardware of %d bytes: %q", len(h), h)
	}
}

func TestMergeONVIF(t *testing.T) {
	a := model.Onvif{Xaddrs: []string{"http://a/onvif"}, Name: model.Ptr("Reolink")}
	b := model.Onvif{Xaddrs: []string{"http://a/onvif", "http://b/onvif"}, Name: model.Ptr("other"), Hardware: model.Ptr("RLC-510A")}
	got := mergeONVIF(a, b)
	if len(got.Xaddrs) != 2 || model.Deref(got.Name) != "Reolink" || model.Deref(got.Hardware) != "RLC-510A" {
		t.Errorf("merged %s", dump(got))
	}
}

// TestCollectAddsONVIFEvidence: a camera that answered the probe is reported
// with its answer, found by ONVIF, its hardware scope as the model.
func TestCollectAddsONVIFEvidence(t *testing.T) {
	cam := netip.MustParseAddr("127.0.0.2")
	s := &Integration{
		ARPPath: "testdata/arp", RoutePath: "testdata/route", Ports: []int{}, SettleTime: time.Millisecond,
		NoPing: true, NoWebTitles: true, SNMPTimeout: 100 * time.Millisecond,
		Locals: func() []localNet { return nil },
		ssdp: func(context.Context, time.Duration, func(netip.Addr) bool) map[netip.Addr]announce {
			return nil
		},
		onvif: func(context.Context, time.Duration) map[netip.Addr]model.Onvif {
			return map[netip.Addr]model.Onvif{
				cam:                             {Hardware: model.Ptr("DS-2CD2143G2-I"), Name: model.Ptr("HIKVISION")},
				netip.MustParseAddr("10.9.9.9"): {Name: model.Ptr("out of scope")},
			}
		},
	}
	devices, err := s.Collect(context.Background(), integration.Config{
		"subnets": "127.0.0.0/30", "mdns": false, "snmp": false, "dns": false, "netbios": false,
		"dhcp": false, "dhcp_check": false, "dns_check": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	var host *model.Host
	for _, d := range devices {
		for i := range d.Hosts {
			if d.Hosts[i].IP == cam.String() {
				host = &d.Hosts[i]
			}
			if d.Hosts[i].IP == "10.9.9.9" {
				t.Error("an answer from outside the scanned networks is ignored")
			}
		}
	}
	if host == nil || host.Onvif == nil || model.Deref(host.Onvif.Name) != "HIKVISION" ||
		model.Deref(host.Model) != "DS-2CD2143G2-I" || !strings.Contains(strings.Join(host.Sources, ","), "onvif") {
		t.Fatalf("camera host = %s", dump(host))
	}
}

func dump(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
