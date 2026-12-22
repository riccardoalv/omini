package netscan

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// The scan fits in the collector's time limit (#59): it stops a safety
// margin before the limit and reports what it found, and addresses outside
// the directly connected networks (routed: no ARP, so each silent one costs
// a TCP check of about 2 s) are checked in rotation, a time budget per round,
// so every subnet is covered over the next rounds.

// MaxMargin is the most the scan keeps between its end and the collector's
// limit (an eighth of the time it is given, at most this).
const MaxMargin = 5 * time.Second

// scanDeadline is when the scan stops looking and reports what it found.
func scanDeadline(ctx context.Context, now time.Time) (time.Time, bool) {
	limit, ok := ctx.Deadline()
	if !ok {
		return time.Time{}, false
	}
	return limit.Add(-min(limit.Sub(now)/8, MaxMargin)), true
}

// routedShare is the part of the scan's remaining time the routed TCP check
// may use; the rest is for ports, names and SNMP of the hosts found.
const routedShare = 2

// routedState is where the routed TCP check is, kept from round to round.
type routedState struct {
	// next is the first address of the next round's rotation (zero: the start).
	next netip.Addr
	// known are the hosts found in routed subnets: they are checked first
	// every round and, when the budget does not reach them, kept as they
	// were until their address is checked again (they do not flap offline).
	known map[netip.Addr]hostAcc
}

// routedOrder returns the routed addresses to check this round, the known
// hosts first and then the rest from where the last round stopped; and how
// many of them are known hosts.
func (r *routedState) routedOrder(addrs []netip.Addr) ([]netip.Addr, int) {
	var known, rest []netip.Addr
	for _, ip := range addrs {
		if _, ok := r.known[ip]; ok {
			known = append(known, ip)
		} else {
			rest = append(rest, ip)
		}
	}
	slices.SortFunc(known, netip.Addr.Compare)
	slices.SortFunc(rest, netip.Addr.Compare)
	if r.next.IsValid() {
		i, _ := slices.BinarySearchFunc(rest, r.next, netip.Addr.Compare)
		rest = append(rest[i:], rest[:i]...)
	}
	return append(known, rest...), len(known)
}

// advance records a round's check: known hosts checked and silent are
// forgotten, and the rotation goes on at the first address left unchecked.
func (r *routedState) advance(order []netip.Addr, nKnown int, checked []bool, found func(netip.Addr) bool) {
	for i, ip := range order[:nKnown] {
		if checked[i] && !found(ip) {
			delete(r.known, ip)
		}
	}
	r.next = netip.Addr{}
	for i := nKnown; i < len(order); i++ {
		if !checked[i] {
			r.next = order[i]
			return
		}
	}
}

// rememberRouted records the round's routed check, adds the known hosts the
// budget did not reach (as they were), and remembers the routed hosts found.
func (s *Integration) rememberRouted(hosts map[netip.Addr]*hostAcc, order []netip.Addr, nKnown int,
	checked []bool, routed func(netip.Addr) bool,
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routed.advance(order, nKnown, checked, func(ip netip.Addr) bool { return hosts[ip] != nil })
	for ip, h := range s.routed.known {
		if hosts[ip] == nil && routed(ip) {
			h.src = slices.Clone(h.src)
			hosts[ip] = &h
		}
	}
	known := map[netip.Addr]hostAcc{}
	for ip, h := range hosts {
		if routed(ip) {
			c := *h
			c.src = slices.Clone(h.src)
			known[ip] = c
		}
	}
	s.routed.known = known
}

// sweepOrdered runs fn for the addresses in order with bounded concurrency,
// stopping when ctx is done; it reports which ones were fully checked (fn
// returns false when ctx ended its check).
func sweepOrdered(ctx context.Context, ips []netip.Addr, workers int, fn func(netip.Addr) bool) []bool {
	done := make([]bool, len(ips))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			done[i] = fn(ip)
		}()
	}
	wg.Wait()
	return done
}

// pendingSubnets names the subnets of the addresses left unchecked.
func pendingSubnets(prefixes []netip.Prefix, order []netip.Addr, checked []bool) string {
	var out []string
	for i, ip := range order {
		if checked[i] {
			continue
		}
		for _, p := range prefixes {
			if p.Contains(ip) && !slices.Contains(out, p.String()) {
				out = append(out, p.String())
			}
		}
	}
	return strings.Join(out, ", ")
}
