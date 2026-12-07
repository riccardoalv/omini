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

// SetRetention changes the given settings, all or none, and redraws the map.
func (c *Collector) SetRetention(ctx context.Context, u RetentionUpdate) (Retention, error) {
	if u.OfflineVisibleHours != nil && !slices.Contains(OfflineVisibleChoices, *u.OfflineVisibleHours) {
		return Retention{}, fmt.Errorf("%w: offline devices stay on the map for 1, 24 or 168 hours", ErrInvalidRetention)
	}
	if u.ForgetAfterDays != nil && (*u.ForgetAfterDays < 0 || *u.ForgetAfterDays > MaxForgetAfterDays) {
		return Retention{}, fmt.Errorf("%w: devices are forgotten after 1 to 365 days offline, or never (0)", ErrInvalidRetention)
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

func boolSetting(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

// Kept is what the user set on devices outside their inventory entry; a
// device holding any of it is never forgotten on its own.
type Kept struct {
	// IDs: in an area, or at a position the user dragged it to.
	IDs map[string]bool
	// MACs: a DHCP reservation, a paused internet, a local DNS name.
	MACs map[string]bool
}

// ToForget selects the inventory entries to forget: clients offline for more
// than r.ForgetAfterDays (with a randomized MAC when r.ForgetRandomOnly) that
// the user left as found. Devices, segments and anything not a client are
// never forgotten, nor a client the user named, noted, gave an owner, hid,
// corrected the type or icon of, or set anything on elsewhere (kept).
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
		if userSet(e) || kept.IDs[e.ID] || (e.MAC != "" && kept.MACs[e.MAC]) {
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

// forgetGone forgets, at most once every forgetEvery, the clients gone for
// long (see ToForget), as deleting them from the device list does, and
// returns the inventory without them. It never fails the rebuild.
func (c *Collector) forgetGone(ctx context.Context, topo topology.Topology, inventory []store.InventoryEntry, now time.Time) []store.InventoryEntry {
	if last := c.lastForget.Load(); last != nil && now.Sub(*last) < forgetEvery {
		return inventory
	}
	c.lastForget.Store(&now)
	r := c.Retention(ctx)
	if r.ForgetAfterDays <= 0 {
		return inventory
	}
	kept, err := c.kept(ctx, topo)
	if err != nil {
		slog.Warn("could not read what devices to keep", "err", err)
		return inventory
	}
	ids := ToForget(inventory, now, r, kept)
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
