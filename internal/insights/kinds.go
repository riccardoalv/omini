package insights

import (
	"slices"
	"sort"
)

// raises are the alert types of the rules that raise others than their own
// name (an Insight's Rule is its type).
var raises = map[string][]string{
	"wan_status":   {"wan_down", "wan_degraded"},
	"port_forward": {"port_forward", "upnp_forward"},
}

// Kinds are every alert type the rules raise (the Rule of their insights),
// sorted: what the user may turn off one by one (Thresholds.DisabledRules).
func Kinds() []string {
	out := make([]string, 0, len(Rules)+2)
	for name := range Rules {
		if more, ok := raises[name]; ok {
			out = append(out, more...)
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// IsKind reports whether an alert type is one the rules raise.
func IsKind(kind string) bool {
	_, found := slices.BinarySearch(Kinds(), kind)
	return found
}

// Disabled reports whether the user turned an alert type off.
func (t Thresholds) Disabled(kind string) bool { return slices.Contains(t.DisabledRules, kind) }

// CleanDisabled sorts the disabled alert types, drops repeats and types no
// rule raises any more (a stored list from an older version), and makes an
// empty list [] rather than null.
func (t *Thresholds) CleanDisabled() {
	out := []string{}
	for _, k := range t.DisabledRules {
		if IsKind(k) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	t.DisabledRules = slices.Compact(out)
}
