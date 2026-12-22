package dhcpcheck

import (
	"time"

	"github.com/riccardoalv/omini/internal/model"
)

// try is one DISCOVER of a check: its transaction id and when it left.
type try struct {
	xid uint32
	at  time.Time
}

// session is one check on one interface: the DISCOVERs sent (a retry has its
// own transaction id, so each offer's round trip counts from the DISCOVER it
// answers) and the offers collected, one per server.
type session struct {
	tries  []try
	offers []model.DhcpOffer
}

// due reports whether a DISCOVER should go out at now: the first one, and a
// retry every Retry while no offer has arrived.
func (s *session) due(now time.Time) bool {
	if len(s.tries) == 0 {
		return true
	}
	return len(s.offers) == 0 && now.Sub(s.tries[len(s.tries)-1].at) >= Retry
}

// broadcast reports whether the next DISCOVER asks for a broadcast answer:
// the first one does (as before, and what every server handles); the
// retries ask for an answer to this machine's MAC, which Wi-Fi acknowledges
// and retransmits, where a broadcast that does not arrive is simply lost.
func (s *session) broadcast() bool { return len(s.tries) == 0 }

// sent records a DISCOVER with xid sent at at.
func (s *session) sent(xid uint32, at time.Time) {
	s.tries = append(s.tries, try{xid: xid, at: at})
}

// take adds the offer in a BOOTP payload from the frame source MAC src,
// received at now, if it answers one of the DISCOVERs and its server has not
// answered yet.
func (s *session) take(payload, src []byte, now time.Time) bool {
	for _, t := range s.tries {
		o, ok := ParseOffer(payload, t.xid)
		if !ok {
			continue
		}
		for _, prev := range s.offers {
			if prev.ServerIP == o.ServerIP {
				return false
			}
		}
		if m := model.MACFromBytes(src); m != "" {
			o.ServerMAC = &m
		}
		o.RttMs = model.Ptr(float64(now.Sub(t.at).Microseconds()) / 1000)
		s.offers = append(s.offers, o)
		return true
	}
	return false
}
