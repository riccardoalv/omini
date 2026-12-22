package dhcpcheck

import (
	"encoding/binary"
	"net"
	"testing"
	"time"
)

// serverOffer is a DHCPOFFER from server for xid.
func serverOffer(xid uint32, server byte) []byte {
	return offer(xid, 53, 1, msgOffer, 54, 4, 192, 168, 1, server)
}

func TestDiscoverRetriesAskForAUnicastOffer(t *testing.T) {
	mac, _ := net.ParseMAC("00:e0:4c:68:08:a3")
	if b := Discover(1, mac, false); binary.BigEndian.Uint16(b[10:]) != 0 {
		t.Fatalf("flags % x: a unicast answer reaches Wi-Fi clients reliably", b[10:12])
	}
}

func TestSessionResendsUntilAnOfferArrives(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var s session
	if !s.due(t0) {
		t.Fatal("the first DISCOVER is due at once")
	}
	if s.broadcast() != true {
		t.Fatal("the first DISCOVER asks for a broadcast answer")
	}
	s.sent(1, t0)
	if s.due(t0.Add(Retry - time.Millisecond)) {
		t.Fatal("resent before Retry")
	}
	if !s.due(t0.Add(Retry)) {
		t.Fatal("no offer after Retry: the DISCOVER or its offer was lost, send again")
	}
	if s.broadcast() {
		t.Fatal("a retry asks for a unicast answer")
	}
	t1 := t0.Add(Retry)
	s.sent(2, t1)

	// The offer to the second DISCOVER: its round trip counts from that one.
	if !s.take(serverOffer(2, 1), []byte{0x58, 0x9c, 0xfc, 0x10, 0x8f, 0x2c}, t1.Add(40*time.Millisecond)) {
		t.Fatal("offer to a retry not taken")
	}
	if got := s.offers[0]; got.ServerIP != "192.168.1.1" || *got.RttMs != 40 || string(*got.ServerMAC) != "58:9c:fc:10:8f:2c" {
		t.Fatalf("offer: %+v", got)
	}
	if s.due(t1.Add(2 * Retry)) {
		t.Fatal("resent after an offer arrived")
	}
}

func TestSessionKeepsOneOfferPerServer(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var s session
	s.sent(1, t0)
	s.sent(2, t0.Add(Retry))
	s.take(serverOffer(1, 1), nil, t0.Add(time.Second))
	s.take(serverOffer(2, 1), nil, t0.Add(time.Second)) // the same server answers the retry too
	s.take(serverOffer(2, 9), nil, t0.Add(time.Second)) // a second server
	if s.take(serverOffer(3, 7), nil, t0.Add(time.Second)) {
		t.Fatal("an offer to a DISCOVER this check never sent")
	}
	if len(s.offers) != 2 || s.offers[1].ServerIP != "192.168.1.9" {
		t.Fatalf("offers: %+v", s.offers)
	}
}
