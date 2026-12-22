package collector_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/riccardoalv/omini/internal/collector"
	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

func intp(v int) *int    { return &v }
func boolp(v bool) *bool { return &v }

func TestRetentionDefaultsAndValidation(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	got := e.coll.Retention(ctx)
	want := collector.Retention{OfflineVisibleHours: 1, ForgetAfterDays: 0, ForgetRandomOnly: true}
	if got != want || got.OfflineVisible() != collector.DefaultOfflineVisible || collector.DefaultOfflineVisible != time.Hour {
		t.Fatalf("defaults: %+v", got)
	}
	for _, bad := range []collector.RetentionUpdate{
		{OfflineVisibleHours: intp(2)},
		{OfflineVisibleHours: intp(0)},
		{ForgetAfterDays: intp(-1)},
		{ForgetAfterDays: intp(366)},
		{OfflineVisibleHours: intp(24), ForgetAfterDays: intp(400)}, // all or nothing
	} {
		if _, err := e.coll.SetRetention(ctx, bad); !errors.Is(err, collector.ErrInvalidRetention) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if got := e.coll.Retention(ctx); got != want {
		t.Fatalf("changed by a refused update: %+v", got)
	}
	got, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{
		OfflineVisibleHours: intp(168), ForgetAfterDays: intp(30), ForgetRandomOnly: boolp(false),
	})
	if err != nil || got != (collector.Retention{OfflineVisibleHours: 168, ForgetAfterDays: 30}) || got.OfflineVisible() != 7*24*time.Hour {
		t.Fatalf("set: %+v %v", got, err)
	}
	// Fields not given are kept.
	if got, _ := e.coll.SetRetention(ctx, collector.RetentionUpdate{ForgetAfterDays: intp(0)}); got.OfflineVisibleHours != 168 || got.ForgetRandomOnly {
		t.Fatalf("partial: %+v", got)
	}
}

func TestOfflineDevicesStayOnTheMapAsLongAsSet(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.addIntegration(t, "fake", integration.Config{})
	phone := "mac:f0:18:98:00:00:02"
	sw := model.Device{Key: "aa:00:00:00:00:01", Name: "sw", Fdb: []model.FdbEntry{{MAC: "f0:18:98:00:00:02", Port: "ge3"}}}
	e.fake.set([]model.Device{sw}, nil)
	e.collect(t)
	if _, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{OfflineVisibleHours: intp(24)}); err != nil {
		t.Fatal(err)
	}

	sw.Fdb = nil // the phone left (asleep overnight)
	e.fake.set([]model.Device{sw}, nil)
	e.clock = e.clock.Add(23 * time.Hour)
	if n, ok := node(e.collect(t), phone); !ok || n.Online {
		t.Fatalf("a sleeping phone stays on the map for a day: %+v (found=%v)", n, ok)
	}
	e.clock = e.clock.Add(2 * time.Hour)
	if _, ok := node(e.collect(t), phone); ok {
		t.Fatal("the phone should leave the map after a day")
	}
}

// inventoryIDs are the ids of the device list.
func inventoryIDs(t *testing.T, st *store.Store) []string {
	t.Helper()
	inv, err := st.ListInventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range inv {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestDevicesGoneForLongAreForgotten(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.addIntegration(t, "fake", integration.Config{})
	macs := map[string]model.MACAddress{
		"random":  "da:a1:19:00:00:01", // a private address: forgotten
		"named":   "da:a1:19:00:00:02", // the user named it
		"dragged": "da:a1:19:00:00:03", // the user placed it on the map
		"dns":     "da:a1:19:00:00:04", // the user gave it a local name
		"vendor":  "f0:18:98:00:00:05", // a real (vendor) address
	}
	sw := model.Device{Key: "aa:00:00:00:00:01", Name: "sw"}
	for i, m := range []string{"random", "named", "dragged", "dns", "vendor"} {
		sw.Fdb = append(sw.Fdb, model.FdbEntry{MAC: macs[m], Port: "ge" + string(rune('1'+i))})
	}
	e.fake.set([]model.Device{sw}, nil)
	e.collect(t)
	id := func(m string) string { return "mac:" + string(macs[m]) }
	alias := "Anna's phone"
	if _, err := e.st.UpdateInventory(ctx, id("named"), store.InventoryUpdate{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SaveLayout(ctx, map[string]store.Point{"DOWN:" + id("dragged"): {X: 1, Y: 2}}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.SetSetting(ctx, "dns_name:"+string(macs["dns"]), "tablet"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{ForgetAfterDays: intp(1)}); err != nil {
		t.Fatal(err)
	}

	sw.Fdb = nil // all of them left
	e.fake.set([]model.Device{sw}, nil)
	e.clock = e.clock.Add(23 * time.Hour)
	e.collect(t)
	if ids := inventoryIDs(t, e.st); !slices.Contains(ids, id("random")) {
		t.Fatalf("forgotten before a day offline: %v", ids)
	}
	e.clock = e.clock.Add(2 * time.Hour)
	e.collect(t)
	ids := inventoryIDs(t, e.st)
	if slices.Contains(ids, id("random")) {
		t.Fatalf("a private address gone for over a day should be forgotten: %v", ids)
	}
	for _, m := range []string{"named", "dragged", "dns", "vendor"} {
		if !slices.Contains(ids, id(m)) {
			t.Fatalf("%s must be kept: %v", m, ids)
		}
	}
	if !slices.Contains(ids, "dev:aa:00:00:00:00:01") {
		t.Fatalf("the switch is never forgotten: %v", ids)
	}

	// Any address, when asked: the vendor one goes too (at the next look).
	if _, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{ForgetRandomOnly: boolp(false)}); err != nil {
		t.Fatal(err)
	}
	e.clock = e.clock.Add(time.Minute)
	e.collect(t)
	if ids := inventoryIDs(t, e.st); slices.Contains(ids, id("vendor")) || !slices.Contains(ids, id("named")) {
		t.Fatalf("any address: %v", ids)
	}
}

func TestToForget(t *testing.T) {
	now := time.Unix(1_790_000_000, 0).UTC()
	days := func(d float64) time.Time { return now.Add(-time.Duration(d * float64(24*time.Hour))) }
	r := collector.Retention{ForgetAfterDays: 7, ForgetRandomOnly: true}
	random, vendor := "da:a1:19:00:00:01", "f0:18:98:00:00:05"
	inv := []store.InventoryEntry{
		{ID: "old", Kind: "client", MAC: random, LastSeen: days(8)},
		{ID: "edge", Kind: "client", MAC: random, LastSeen: days(7)}, // exactly 7 days: kept
		{ID: "just-over", Kind: "client", MAC: random, LastSeen: days(7).Add(-time.Second)},
		{ID: "recent", Kind: "client", MAC: random, LastSeen: days(1)},
		{ID: "vendor", Kind: "client", MAC: vendor, LastSeen: days(30)},
		{ID: "no-mac", Kind: "client", IP: "192.168.1.9", LastSeen: days(30)},
		{ID: "device", Kind: "device", MAC: random, LastSeen: days(30)},
		{ID: "unmanaged", Kind: "unmanaged", MAC: random, LastSeen: days(30)},
		{ID: "segment", Kind: "segment", LastSeen: days(30)},
		{ID: "alias", Kind: "client", MAC: random, Alias: "x", LastSeen: days(30)},
		{ID: "note", Kind: "client", MAC: random, Note: "x", LastSeen: days(30)},
		{ID: "owner", Kind: "client", MAC: random, OwnerID: 1, LastSeen: days(30)},
		{ID: "hidden", Kind: "client", MAC: random, Hidden: true, LastSeen: days(30)},
		{ID: "type", Kind: "client", MAC: random, DeviceType: "phone", LastSeen: days(30)},
		{ID: "icon", Kind: "client", MAC: random, Icon: "phone", LastSeen: days(30)},
		{ID: "in-area", Kind: "client", MAC: random, LastSeen: days(30)},
		{ID: "reserved", Kind: "client", MAC: "da:a1:19:00:00:09", LastSeen: days(30)},
		{ID: "kvm", Kind: "client", MAC: "52:54:00:12:34:56", LastSeen: days(30)},    // a QEMU/KVM guest
		{ID: "docker", Kind: "client", MAC: "02:42:ac:11:00:02", LastSeen: days(30)}, // a Docker container
		{ID: "vmware", Kind: "client", MAC: "00:50:56:00:00:01", LastSeen: days(30)},
	}
	kept := collector.Kept{IDs: map[string]bool{"in-area": true}, MACs: map[string]bool{"da:a1:19:00:00:09": true}}

	if got := collector.ToForget(inv, now, r, kept); !slices.Equal(got, []string{"old", "just-over"}) {
		t.Fatalf("randomized only: %v", got)
	}
	r.ForgetRandomOnly = false
	if got := collector.ToForget(inv, now, r, kept); !slices.Equal(got, []string{"old", "just-over", "vendor", "no-mac"}) {
		t.Fatalf("any address: %v", got)
	}
	r.ForgetAfterDays = 0
	if got := collector.ToForget(inv, now, r, kept); got != nil {
		t.Fatalf("off: %v", got)
	}
}

func TestHeldBackWhileTheIntegrationThatSawItFails(t *testing.T) {
	inv := []store.InventoryEntry{
		{ID: "a", ParentID: "dev:ap"},   // its access point is failing
		{ID: "b", ParentID: "dev:sw"},   // its switch answers
		{ID: "c", ParentID: "dev:gone"}, // its device left the map
		{ID: "d"},
	}
	topo := topology.Topology{Nodes: []topology.Node{{ID: "dev:ap"}, {ID: "dev:sw", Online: true}}}
	if got := collector.HeldBack([]string{"a", "b", "c", "d"}, inv, topo); !slices.Equal(got, []string{"b", "c", "d"}) {
		t.Fatalf("held back: %v", got)
	}
}

// Time Omini was off is not time offline: after a restart, a device is
// forgotten only once Omini has collected for the whole period.
func TestOminiDowntimeDoesNotCountAsOffline(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.addIntegration(t, "fake", integration.Config{})
	phone := "mac:da:a1:19:00:00:01"
	sw := model.Device{Key: "aa:00:00:00:00:01", Name: "sw", Fdb: []model.FdbEntry{{MAC: "da:a1:19:00:00:01", Port: "ge1"}}}
	e.fake.set([]model.Device{sw}, nil)
	e.collect(t)
	if _, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{ForgetAfterDays: intp(1)}); err != nil {
		t.Fatal(err)
	}

	// The phone leaves; an hour later Omini is stopped for ten days.
	sw.Fdb = nil
	e.fake.set([]model.Device{sw}, nil)
	e.clock = e.clock.Add(time.Hour)
	e.collect(t)
	e.clock = e.clock.Add(10 * 24 * time.Hour)
	e.coll = collector.New(e.st, e.reg, e.box, collector.Options{Now: func() time.Time { return e.clock }})
	if err := e.coll.Load(ctx); err != nil {
		t.Fatal(err)
	}
	e.collect(t)
	if ids := inventoryIDs(t, e.st); !slices.Contains(ids, phone) {
		t.Fatalf("forgotten in the first round after a restart: %v", ids)
	}
	e.clock = e.clock.Add(23 * time.Hour)
	e.collect(t)
	if ids := inventoryIDs(t, e.st); !slices.Contains(ids, phone) {
		t.Fatalf("forgotten before Omini collected for a day: %v", ids)
	}
	e.clock = e.clock.Add(2 * time.Hour)
	e.collect(t)
	if ids := inventoryIDs(t, e.st); slices.Contains(ids, phone) {
		t.Fatalf("a day of collection without it: it should be forgotten: %v", ids)
	}
}

// A client seen only by an integration that is failing is not forgotten:
// it may be there, unseen.
func TestNotForgottenWhileItsIntegrationFails(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.addIntegration(t, "fake", integration.Config{})
	e.addIntegration(t, "demo", integration.Config{}) // the rest of the network answers
	phone := "mac:da:a1:19:00:00:71"
	sw := model.Device{Key: "aa:00:00:00:00:01", Name: "sw", Fdb: []model.FdbEntry{{MAC: "da:a1:19:00:00:71", Port: "ge1"}}}
	e.fake.set([]model.Device{sw}, nil)
	e.collect(t)
	if _, err := e.coll.SetRetention(ctx, collector.RetentionUpdate{ForgetAfterDays: intp(1)}); err != nil {
		t.Fatal(err)
	}

	e.fake.set(nil, errors.New("switch unreachable")) // for three days
	for range 3 {
		e.clock = e.clock.Add(24 * time.Hour)
		e.collect(t)
	}
	if ids := inventoryIDs(t, e.st); !slices.Contains(ids, phone) {
		t.Fatalf("forgotten while the switch that saw it fails: %v", ids)
	}
	// The switch answers again, without the phone: now it is gone for sure.
	sw.Fdb = nil
	e.fake.set([]model.Device{sw}, nil)
	e.clock = e.clock.Add(2 * time.Hour)
	e.collect(t)
	if ids := inventoryIDs(t, e.st); slices.Contains(ids, phone) {
		t.Fatalf("the switch answers without it: forgotten: %v", ids)
	}
}
