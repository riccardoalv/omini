package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

// Settings keys of how long devices that left are kept (see Retention).
const (
	OfflineVisibleSetting   = "offline_visible_h"
	ForgetAfterSetting      = "forget_after_days"
	ForgetRandomOnlySetting = "forget_random_only"
)

// DefaultOfflineVisible is how long a client that left stays on the map
// (dimmed) unless set otherwise.
const DefaultOfflineVisible = time.Hour

// OfflineVisibleChoices are the hours a client that left may stay on the
// map: an hour, a day, a week.
var OfflineVisibleChoices = []int{1, 24, 7 * 24}

// MaxForgetAfterDays is the longest "forget devices offline for" there is.
const MaxForgetAfterDays = 365

// forgetEvery is how often devices gone for long are looked for.
const forgetEvery = time.Hour

// day is a calendar-free day, for "offline for more than N days".
const day = 24 * time.Hour

// ErrInvalidRetention: a setting outside its choices.
var ErrInvalidRetention = errors.New("invalid retention setting")

// Retention is how long devices that left are kept: on the map (dimmed),
// then in the inventory.
type Retention struct {
	// OfflineVisibleHours is how long a client that left stays on the map.
	OfflineVisibleHours int `json:"offline_visible_hours"`
	// ForgetAfterDays: clients offline for longer leave the inventory (0: never).
	ForgetAfterDays int `json:"forget_after_days"`
	// ForgetRandomOnly: only clients with a randomized (private) MAC are forgotten.
	ForgetRandomOnly bool `json:"forget_random_only"`
}

// RetentionUpdate holds the settings to change; nil means unchanged.
type RetentionUpdate struct {
	OfflineVisibleHours *int  `json:"offline_visible_hours"`
	ForgetAfterDays     *int  `json:"forget_after_days"`
	ForgetRandomOnly    *bool `json:"forget_random_only"`
}

// OfflineVisible is how long a client that left stays on the map.
func (r Retention) OfflineVisible() time.Duration {
	if r.OfflineVisibleHours <= 0 {
		return DefaultOfflineVisible
	}
	return time.Duration(r.OfflineVisibleHours) * time.Hour
}

// Retention reads the settings; an unset or unreadable one is its default.
func (c *Collector) Retention(ctx context.Context) Retention {
	r := Retention{OfflineVisibleHours: int(DefaultOfflineVisible / time.Hour), ForgetRandomOnly: true}
	if h, ok := c.intSetting(ctx, OfflineVisibleSetting); ok && slices.Contains(OfflineVisibleChoices, h) {
		r.OfflineVisibleHours = h
	}
	if d, ok := c.intSetting(ctx, ForgetAfterSetting); ok && d >= 0 && d <= MaxForgetAfterDays {
		r.ForgetAfterDays = d
	}
	if v, ok, err := c.store.GetSetting(ctx, ForgetRandomOnlySetting); err == nil && ok {
		r.ForgetRandomOnly = v != "0"
	}
	return r
}

func (c *Collector) intSetting(ctx context.Context, key string) (int, bool) {
	v, ok, err := c.store.GetSetting(ctx, key)
	if err != nil || !ok {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}

// validate refuses a setting outside its choices.
func (u RetentionUpdate) validate() error {
	if u.OfflineVisibleHours != nil && !slices.Contains(OfflineVisibleChoices, *u.OfflineVisibleHours) {
		return fmt.Errorf("%w: offline devices stay on the map for 1, 24 or 168 hours", ErrInvalidRetention)
	}
	if u.ForgetAfterDays != nil && (*u.ForgetAfterDays < 0 || *u.ForgetAfterDays > MaxForgetAfterDays) {
		return fmt.Errorf("%w: devices are forgotten after 1 to 365 days offline, or never (0)", ErrInvalidRetention)
	}
	return nil
}

// apply is r with the given fields of u.
func (r Retention) apply(u RetentionUpdate) Retention {
	if u.OfflineVisibleHours != nil {
		r.OfflineVisibleHours = *u.OfflineVisibleHours
	}
	if u.ForgetAfterDays != nil {
		r.ForgetAfterDays = *u.ForgetAfterDays
	}
	if u.ForgetRandomOnly != nil {
		r.ForgetRandomOnly = *u.ForgetRandomOnly
	}
	return r
}

// SetRetention changes the given settings, all or none, and redraws the map.
func (c *Collector) SetRetention(ctx context.Context, u RetentionUpdate) (Retention, error) {
	if err := u.validate(); err != nil {
		return Retention{}, err
	}
	set := map[string]string{}
	if u.OfflineVisibleHours != nil {
		set[OfflineVisibleSetting] = strconv.Itoa(*u.OfflineVisibleHours)
	}
	if u.ForgetAfterDays != nil {
		set[ForgetAfterSetting] = strconv.Itoa(*u.ForgetAfterDays)
		c.lastForget.Store(nil) // look again at the next rebuild
	}
	if u.ForgetRandomOnly != nil {
		set[ForgetRandomOnlySetting] = boolSetting(*u.ForgetRandomOnly)
		c.lastForget.Store(nil)
	}
	for k, v := range set {
		if err := c.store.SetSetting(ctx, k, v); err != nil {
			return Retention{}, err
		}
	}
	if len(set) > 0 {
		c.Refresh()
	}
	return c.Retention(ctx), nil
}

// ForgetCandidate is a device the forget setting selects (see PreviewRetention).
type ForgetCandidate struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	MAC      string    `json:"mac,omitempty"`
	IP       string    `json:"ip,omitempty"`
	Hostname string    `json:"hostname,omitempty"`
	Vendor   string    `json:"vendor,omitempty"`
	LastSeen time.Time `json:"last_seen"`
}

// RetentionPreview is what the settings would be with an update, and the
// devices they would forget, saving nothing.
type RetentionPreview struct {
	Retention
	WouldForget []ForgetCandidate `json:"would_forget"`
}

// PreviewRetention answers what SetRetention(u) would leave set and which
// devices it would forget, without changing anything, so the user can
// confirm first. It lists every device the settings select now, also those
// held back for a while (Omini not collecting for long enough yet, or the
// integration that saw it failing): they go as soon as that passes.
func (c *Collector) PreviewRetention(ctx context.Context, u RetentionUpdate) (RetentionPreview, error) {
	if err := u.validate(); err != nil {
		return RetentionPreview{}, err
	}
	r := c.Retention(ctx).apply(u)
	out := RetentionPreview{Retention: r, WouldForget: []ForgetCandidate{}}
	if r.ForgetAfterDays <= 0 {
		return out, nil
	}
	inventory, err := c.store.ListInventory(ctx)
	if err != nil {
		return RetentionPreview{}, err
	}
	kept, err := c.kept(ctx, c.State().Topology)
	if err != nil {
		return RetentionPreview{}, err
	}
	ids := ToForget(inventory, c.opts.Now(), r, kept)
	for _, e := range inventory {
		if slices.Contains(ids, e.ID) {
			out.WouldForget = append(out.WouldForget, ForgetCandidate{
				ID: e.ID, Label: e.Label, MAC: e.MAC, IP: e.IP, Hostname: e.Hostname,
				Vendor: e.Vendor, LastSeen: e.LastSeen,
			})
		}
	}
	return out, nil
}

func boolSetting(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// Kept is what the user set on devices outside their inventory entry; a
// device holding any of it is never forgotten on its own.
type Kept struct {
	// IDs: in an area, at a position the user dragged it to, or muted.
	IDs map[string]bool
	// MACs: a DHCP reservation, a paused internet, a local DNS name.
	MACs map[string]bool
}

// virtualPrefixes are the MAC prefixes hypervisors and container engines
// give their guests by default (QEMU/KVM and libvirt, Docker, Xen and LXD,
// VirtualBox, Hyper-V, VMware). Several are locally administered, so they
// look "private" like a phone's, but a guest keeps its MAC: it is never
// forgotten on its own.
var virtualPrefixes = []string{
	"52:54:00:", "02:42:", "00:16:3e:", "08:00:27:", "00:15:5d:",
	"00:50:56:", "00:0c:29:", "00:05:69:", "00:1c:14:",
}

// virtualMAC: the MAC is one a hypervisor or container engine gives.
func virtualMAC(mac string) bool {
	return slices.ContainsFunc(virtualPrefixes, func(p string) bool { return strings.HasPrefix(mac, p) })
}

// ToForget selects the inventory entries to forget: clients offline for more
// than r.ForgetAfterDays (with a private or locally administered MAC when
// r.ForgetRandomOnly) that the user left as found. Devices, segments and
// anything not a client are never forgotten, nor a virtual machine or
// container (by its MAC), nor a client the user named, noted, gave an owner,
// hid, corrected the type or icon of, or set anything on elsewhere (kept).
// The time offline is now - LastSeen; forgetGone also makes sure Omini was
// collecting all that time.
func ToForget(inventory []store.InventoryEntry, now time.Time, r Retention, kept Kept) []string {
	if r.ForgetAfterDays <= 0 {
		return nil
	}
	limit := time.Duration(r.ForgetAfterDays) * day
	var out []string
	for _, e := range inventory {
		if e.Kind != string(topology.KindClient) || now.Sub(e.LastSeen) <= limit {
			continue
		}
		if r.ForgetRandomOnly && !model.MACAddress(e.MAC).IsRandomized() {
			continue
		}
		if virtualMAC(e.MAC) || userSet(e) || kept.IDs[e.ID] || (e.MAC != "" && kept.MACs[e.MAC]) {
			continue
		}
		out = append(out, e.ID)
	}
	return out
}

// userSet: the user changed anything on the entry.
func userSet(e store.InventoryEntry) bool {
	return e.Alias != "" || e.Note != "" || e.OwnerID != 0 || e.Hidden || e.DeviceType != "" || e.Icon != ""
}

// trackCollecting keeps collectingSince: when the first rebuild with an
// integration answering happened in this run, zero again while none does.
// Being in memory, a restart starts it over: the time Omini was off never
// counts as a device's time offline.
func (c *Collector) trackCollecting(sources []topology.Source, now time.Time) {
	if !slices.ContainsFunc(sources, func(s topology.Source) bool { return s.Online }) {
		c.collectingSince = time.Time{}
		return
	}
	if c.collectingSince.IsZero() {
		c.collectingSince = now
	}
}

// HeldBack removes from ids the clients whose last place (the device they
// hung from) is on the map but offline: its integration is failing, so the
// client may well be there unseen. They are looked at again once it answers.
func HeldBack(ids []string, inventory []store.InventoryEntry, topo topology.Topology) []string {
	offline := map[string]bool{}
	for _, n := range topo.Nodes {
		if !n.Online {
			offline[n.ID] = true
		}
	}
	parent := make(map[string]string, len(inventory))
	for _, e := range inventory {
		parent[e.ID] = e.ParentID
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return offline[parent[id]] })
}

// forgetGone forgets, at most once every forgetEvery, the clients gone for
// long (see ToForget), as deleting them from the device list does, and
// returns the inventory without them. Nothing is forgotten before Omini has
// been collecting for the whole forget period (time it was off is not time
// offline), nor a client whose integration is failing (HeldBack). It never
// fails the rebuild. Called by rebuild (rebuildMu held).
func (c *Collector) forgetGone(ctx context.Context, topo topology.Topology, inventory []store.InventoryEntry, now time.Time) []store.InventoryEntry {
	if last := c.lastForget.Load(); last != nil && now.Sub(*last) < forgetEvery {
		return inventory
	}
	c.lastForget.Store(&now)
	r := c.Retention(ctx)
	if r.ForgetAfterDays <= 0 {
		return inventory
	}
	if c.collectingSince.IsZero() || now.Sub(c.collectingSince) <= time.Duration(r.ForgetAfterDays)*day {
		return inventory // not collecting for long enough to tell
	}
	kept, err := c.kept(ctx, topo)
	if err != nil {
		slog.Warn("could not read what devices to keep", "err", err)
		return inventory
	}
	ids := HeldBack(ToForget(inventory, now, r, kept), inventory, topo)
	if len(ids) == 0 {
		return inventory
	}
	if err := c.store.DeleteInventory(ctx, ids); err != nil {
		slog.Warn("could not forget devices gone for long", "err", err)
		return inventory
	}
	slog.Info("forgot devices gone for long", "count", len(ids), "days", r.ForgetAfterDays,
		"random_only", r.ForgetRandomOnly)
	return slices.DeleteFunc(slices.Clone(inventory), func(e store.InventoryEntry) bool {
		return slices.Contains(ids, e.ID)
	})
}

// kept gathers what the user set on devices outside the inventory.
func (c *Collector) kept(ctx context.Context, topo topology.Topology) (Kept, error) {
	k := Kept{IDs: map[string]bool{}, MACs: map[string]bool{}}
	areas, err := c.store.ListAreas(ctx)
	if err != nil {
		return k, err
	}
	for _, a := range areas {
		for _, id := range a.Members {
			k.IDs[id] = true
		}
	}
	layout, err := c.store.GetLayout(ctx)
	if err != nil {
		return k, err
	}
	for key := range layout {
		// Positions are kept per map direction: "<id>" or "DOWN:<id>".
		k.IDs[key] = true
		k.IDs[strings.TrimPrefix(key, "DOWN:")] = true
	}
	mutes, err := c.store.ListMutes(ctx, c.opts.Now())
	if err != nil {
		return k, err
	}
	for _, m := range mutes {
		k.IDs[m.NodeID] = true
	}
	names, err := c.store.SettingsWithPrefix(ctx, dnsNameSetting)
	if err != nil {
		return k, err
	}
	for key := range names {
		k.MACs[string(model.NormMAC(strings.TrimPrefix(key, dnsNameSetting)))] = true
	}
	for _, n := range topo.Nodes {
		if n.Device == nil {
			continue
		}
		for _, r := range n.Device.DhcpReservations {
			k.MACs[string(model.NormMAC(string(r.MAC)))] = true
		}
		for _, p := range n.Device.Paused {
			k.MACs[string(model.NormMAC(string(p.MAC)))] = true
		}
	}
	return k, nil
}
