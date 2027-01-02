package topology

import "slices"

// portOf is the port a link uses on one of its ends ("" when unknown).
func portOf(e *Edge, node string) string {
	if e.Source == node {
		return e.SourcePort
	}
	return e.TargetPort
}

// otherEnd is the node at the other end of a link.
func otherEnd(e *Edge, node string) string {
	if e.Source == node {
		return e.Target
	}
	return e.Source
}

// throughDeclaredSwitches drops the link a switch's LLDP draws to a device
// that is in fact behind gear in between (issue #124). An unmanaged switch
// forwards LLDP untouched: when one machine behind it speaks LLDP, the
// managed switch lists it as the neighbor of its port, as if cabled there.
// When an integration declares a device (the unmanaged switch) plugged into
// that same port, with that neighbor behind it, the neighbor hangs from the
// declared device and the port's only link is the one to it.
func (b *builder) throughDeclaredSwitches() {
	keys := make([]string, 0, len(b.edges))
	for k := range b.edges {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, key := range keys {
		declared := b.edges[key]
		if declared == nil || declared.Kind != EdgeLLDP {
			continue
		}
		// X declared it is plugged into port P of switch S.
		x := b.hangsBy[key]
		if x == "" {
			continue
		}
		s := otherEnd(declared, x)
		p := portOf(declared, s)
		if p == "" {
			continue
		}
		for _, k := range keys {
			seen := b.edges[k]
			if seen == nil || seen == declared || seen.Kind != EdgeLLDP || b.hangsBy[k] != "" {
				continue // only what S's own discovery saw on that port
			}
			if (seen.Source != s && seen.Target != s) || portOf(seen, s) != p {
				continue
			}
			y := otherEnd(seen, s)
			if y == x || b.edges[edgeKey(x, y)] == nil {
				continue // Y is not behind X as far as X says
			}
			delete(b.edges, k)
			// Y hangs from X: seen through S's port, it is downstream of what X
			// plugged there (an "other" neighbor would have X hang from Y).
			b.hangsBy[edgeKey(x, y)] = y
			b.uplinks[portKey{s, p}] = x
			if yp := portOf(seen, y); yp != "" && b.uplinks[portKey{y, yp}] == s {
				b.uplinks[portKey{y, yp}] = x
			}
		}
	}
}
