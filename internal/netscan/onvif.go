package netscan

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/riccardoalv/omini/internal/model"
)

// ONVIF cameras and video recorders answer WS-Discovery (SOAP over UDP
// multicast) with what they are: their service addresses and scopes that
// carry their name, model and location.
var onvifGroup = netip.MustParseAddrPort("239.255.255.250:3702")

// Limits of what is kept from one reply: a device chooses what it sends.
const (
	onvifMaxReply  = 16 << 10 // larger datagrams are not WS-Discovery replies
	onvifMaxScopes = 64
	onvifMaxXAddrs = 8
	onvifMaxTypes  = 8
	onvifMaxString = 128
)

// onvifProbe is a WS-Discovery Probe for ONVIF video devices (cameras and
// the recorders that act as one).
func onvifProbe(messageID string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope"` +
		` xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing"` +
		` xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery"` +
		` xmlns:dn="http://www.onvif.org/ver10/network/wsdl">` +
		`<s:Header>` +
		`<a:MessageID>uuid:` + messageID + `</a:MessageID>` +
		`<a:To s:mustUnderstand="1">urn:schemas-xmlsoap-org:ws:2005:04:discovery</a:To>` +
		`<a:Action s:mustUnderstand="1">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</a:Action>` +
		`</s:Header>` +
		`<s:Body><d:Probe><d:Types>dn:NetworkVideoTransmitter</d:Types></d:Probe></s:Body>` +
		`</s:Envelope>`)
}

// newUUID returns a random (version 4) UUID for the probe's MessageID.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// browseONVIF sends a WS-Discovery probe and collects the ONVIF devices that
// answer within wait, by the address that answered.
func browseONVIF(ctx context.Context, wait time.Duration) map[netip.Addr]model.Onvif {
	out := map[netip.Addr]model.Onvif{}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return out
	}
	defer conn.Close()
	probe := onvifProbe(newUUID())
	for i := 0; i < 2; i++ { // twice: UDP may drop the first one (same MessageID: one probe)
		_, _ = conn.WriteToUDPAddrPort(probe, onvifGroup)
	}
	var mu sync.Mutex
	collect(ctx, conn, wait, func(src netip.Addr, b []byte) {
		if o, ok := parseProbeMatches(b); ok {
			mu.Lock()
			out[src] = mergeONVIF(out[src], o)
			mu.Unlock()
		}
	})
	return out
}

type probeEnvelope struct {
	Matches []struct {
		Types  string `xml:"Types"`
		Scopes string `xml:"Scopes"`
		XAddrs string `xml:"XAddrs"`
	} `xml:"Body>ProbeMatches>ProbeMatch"`
}

// parseProbeMatches reads a WS-Discovery ProbeMatches reply. It reports false
// for anything else (another probe, a Hello, garbage, an oversized datagram).
func parseProbeMatches(b []byte) (model.Onvif, bool) {
	if len(b) > onvifMaxReply {
		return model.Onvif{}, false
	}
	var env probeEnvelope
	if err := xml.Unmarshal(b, &env); err != nil || len(env.Matches) == 0 {
		return model.Onvif{}, false
	}
	var o model.Onvif
	for _, m := range env.Matches {
		for _, x := range strings.Fields(m.XAddrs) {
			if u, err := url.Parse(x); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
				len(o.Xaddrs) < onvifMaxXAddrs {
				o.Xaddrs = appendUnique(o.Xaddrs, clip(x, 2*onvifMaxString))
			}
		}
		scopes := strings.Fields(m.Scopes)
		if len(scopes) > onvifMaxScopes {
			scopes = scopes[:onvifMaxScopes]
		}
		for _, sc := range scopes {
			readScope(&o, sc)
		}
	}
	return o, len(o.Xaddrs) > 0 || o.Name != nil || o.Hardware != nil || len(o.DeviceTypes) > 0
}

// readScope reads one ONVIF scope, e.g. "onvif://www.onvif.org/hardware/DS-2CD2143G2-I".
func readScope(o *model.Onvif, scope string) {
	rest, ok := cutPrefixFold(scope, "onvif://www.onvif.org/")
	if !ok {
		return
	}
	kind, value, _ := strings.Cut(rest, "/")
	value = strings.TrimSpace(unescape(value))
	if value == "" {
		return
	}
	value = clip(value, onvifMaxString)
	setOnce := func(p **string) {
		if *p == nil {
			*p = model.Ptr(value)
		}
	}
	switch strings.ToLower(kind) {
	case "name":
		setOnce(&o.Name)
	case "hardware":
		setOnce(&o.Hardware)
	case "mfr", "manufacturer":
		setOnce(&o.Manufacturer)
	case "location":
		if o.Location == nil {
			o.Location = model.Ptr(value)
		} else if !strings.Contains(*o.Location, value) {
			o.Location = model.Ptr(clip(*o.Location+", "+value, onvifMaxString))
		}
	case "type":
		if len(o.DeviceTypes) < onvifMaxTypes {
			o.DeviceTypes = appendUnique(o.DeviceTypes, value)
		}
	}
}

// unescape decodes a scope's value ("Front%20door" → "Front door"); a value
// that is not valid percent-encoding is kept as sent.
func unescape(s string) string {
	if v, err := url.PathUnescape(s); err == nil {
		return v
	}
	return s
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// clip cuts s to at most n bytes, on a character boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") // drops a character cut short
}

// mergeONVIF adds what b says to a (a device may answer several times).
func mergeONVIF(a, b model.Onvif) model.Onvif {
	for _, x := range b.Xaddrs {
		if len(a.Xaddrs) < onvifMaxXAddrs {
			a.Xaddrs = appendUnique(a.Xaddrs, x)
		}
	}
	for _, t := range b.DeviceTypes {
		if len(a.DeviceTypes) < onvifMaxTypes {
			a.DeviceTypes = appendUnique(a.DeviceTypes, t)
		}
	}
	if a.Name == nil {
		a.Name = b.Name
	}
	if a.Hardware == nil {
		a.Hardware = b.Hardware
	}
	if a.Manufacturer == nil {
		a.Manufacturer = b.Manufacturer
	}
	if a.Location == nil {
		a.Location = b.Location
	}
	return a
}
