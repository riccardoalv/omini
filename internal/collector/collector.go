// Package collector polls every enabled integration periodically, keeps the
// last result of each one, and rebuilds the topology and inventory from them.
package collector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/riccardoalv/omini/internal/classify"
	"github.com/riccardoalv/omini/internal/flows"
	"github.com/riccardoalv/omini/internal/integration"
	"github.com/riccardoalv/omini/internal/model"
	"github.com/riccardoalv/omini/internal/models"
	"github.com/riccardoalv/omini/internal/secret"
	"github.com/riccardoalv/omini/internal/store"
	"github.com/riccardoalv/omini/internal/topology"
)

// Status is the outcome of the last collection of one integration.
type Status struct {
	IntegrationID int64     `json:"integration_id"`
	OK            bool      `json:"ok"`
	Error         string    `json:"error,omitempty"`
	CollectedAt   time.Time `json:"collected_at"`
	DurationMs    int64     `json:"duration_ms"`
	Devices       int       `json:"devices"`
	// Failures is how many rounds in a row the integration failed.
	Failures int `json:"failures,omitempty"`
}

// State is everything the UI needs to draw the map.
type State struct {
	Topology    topology.Topology `json:"topology"`
	Statuses    []Status          `json:"statuses"`
	Alerts      []store.Alert     `json:"alerts"` // open alerts
	GeneratedAt time.Time         `json:"generated_at"`
	// Round is the last collection round (nil until one ran).
	Round *Round `json:"round,omitempty"`
}

type Options struct {
	Interval time.Duration    // time between collection rounds
	Timeout  time.Duration    // per integration
	Now      func() time.Time // for tests
	// OnAlerts is told about alerts opened and resolved (notifications).
	OnAlerts func([]store.AlertChange)
	// DiscoveryLimited: what the network scan cannot do here (netscan.Capabilities.Limited).
	DiscoveryLimited []string
	// Self is the machine Omini runs on (its MACs and addresses): the way to
	// it is protected from destructive changes (see ProtectedPorts).
	Self Self
	// LocalNets are the networks Omini is on, and SendMagic broadcasts a
	// Wake-on-LAN packet on one of them (for tests).
	LocalNets func() []netip.Prefix
	SendMagic func(netip.Prefix, net.HardwareAddr) error
	// Resolve looks a name up on a DNS server, for the names of flows (nil:
	// a real lookup; tests set it).
	Resolve Resolver
	// QueryDNS checks a name on a DNS server, for the local name of the DNS
	// checks (nil: dnscheck.Query; tests set it).
	QueryDNS QueryDNS
	// Flows is the flow collector, whose scans become alerts (nil: none).
	Flows interface {
		Scans(since time.Time) []flows.Scan
	}
}

type Collector struct {
	store *store.Store
	reg   *integration.Registry
	box   *secret.Box
	opts  Options

	// thresholdsMu makes a change of the alert thresholds (read, merge, save)
	// one at a time.
	thresholdsMu sync.Mutex

	mu    sync.RWMutex
	snaps map[int64]store.Snapshot
	// failures counts each integration's failed rounds in a row.
	failures map[int64]int
	// backupDue: integrations Omini changed a device of, backed up after the round.
	backupDue map[int64]bool
	state     State

	traffic *trafficMeter

	// slow counts the DNS servers' slow answers in a row.
	slow slowDNS
	// retry backs off the automatic retries a device keeps refusing.
	retry retries

	// Names for the places devices go, from the DNS servers' lookups.
	names flowNames

	// Where each MAC was last learned by a switch (see topology.Options).
	lastSeen map[model.MACAddress]seenAt
	// Where each client was last seen for sure (see topology.Options.Attached).
	attached map[model.MACAddress]topology.Attachment
	// Whether each device is present (presence timeline); loaded once.
	presence map[string]bool
	// What changed between rounds, for the alerts (see observeChanges).
	changes changeTracker

	round      sync.Mutex // one collection round at a time
	trigger    chan struct{}
	reschedule chan struct{} // the round interval changed
	lastRound  *Round
	// The next round was asked for by the user: integrations skip their
	// caches (a deep scan, an nmap scan now).
	forceNext atomic.Bool

	// One run of an integration at a time (a collection or a change): a device
	// is never asked two things at once. A change does not wait for the round.
	busyMu sync.Mutex
	busy   map[int64]*sync.Mutex
	// When a change last replaced each integration's devices: a collection
	// that started before it is older than the map and is dropped.
	applied map[int64]time.Time
	// One rebuild at a time (a round and a change may finish together).
	rebuildMu sync.Mutex
	// When devices gone for long were last looked for (nil: at the next rebuild).
	lastForget atomic.Pointer[time.Time]
	// Since when this run has been collecting without a break (rebuilds with
	// an integration answering); zero while none answers. Only time Omini
	// collected counts toward a device's time offline (see forgetGone).
	// Guarded by rebuildMu.
	collectingSince time.Time
}

func New(st *store.Store, reg *integration.Registry, box *secret.Box, opts Options) *Collector {
	if opts.Interval == 0 {
		opts.Interval = time.Minute
	}
	if opts.Timeout == 0 {
		opts.Timeout = 45 * time.Second
	}
	if opts.LocalNets == nil {
		opts.LocalNets = localNets
	}
	if opts.SendMagic == nil {
		opts.SendMagic = sendMagic
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Collector{
		store: st, reg: reg, box: box, opts: opts,
		snaps:      map[int64]store.Snapshot{},
		failures:   map[int64]int{},
		busy:       map[int64]*sync.Mutex{},
		applied:    map[int64]time.Time{},
		traffic:    newTrafficMeter(),
		trigger:    make(chan struct{}, 1),
		reschedule: make(chan struct{}, 1),
		state: State{
			Topology: topology.Topology{Nodes: []topology.Node{}, Edges: []topology.Edge{}},
			Statuses: []Status{}, Alerts: []store.Alert{},
		},
	}
}

// Run loads the last known state, then runs a collection round every round
// interval (or when Refresh is called) until ctx is done.
func (c *Collector) Run(ctx context.Context) error {
	if err := c.Load(ctx); err != nil {
		return err
	}
	c.collectLogged(ctx)
	for {
		wait := c.RoundInterval(ctx)
		c.mu.RLock()
		if c.lastRound != nil {
			wait -= c.opts.Now().Sub(c.lastRound.StartedAt)
		}
		c.mu.RUnlock()
		timer := time.NewTimer(max(wait, 0))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
			c.collectLogged(ctx)
		case <-c.trigger:
			timer.Stop()
			c.collectLogged(ctx)
		case <-c.reschedule: // wait again, with the new interval
			timer.Stop()
		}
	}
}

// CollectOne collects one integration now (without skipping its caches, unlike
// CollectIntegration) and rebuilds the map: e.g. after a device was scanned.
func (c *Collector) CollectOne(ctx context.Context, id int64) error {
	return c.collect(ctx, func(in store.Integration) bool { return in.ID == id })
}

func (c *Collector) collectLogged(ctx context.Context) {
	round := ctx
	if c.forceNext.Swap(false) {
		round = integration.WithForce(ctx)
	}
	if err := c.CollectNow(round); err != nil && ctx.Err() == nil {
		slog.Error("collection round failed", "err", err)
	}
	if ctx.Err() == nil {
		c.afterRound(ctx)
	}
}

// Refresh asks Run to start a collection round as soon as possible.
func (c *Collector) Refresh() {
	select {
	case c.trigger <- struct{}{}:
	default: // a round is already pending
	}
}

// RunRound asks Run for a round now, requested by the user: every
// integration skips its caches, as "run now" did for one.
func (c *Collector) RunRound() {
	c.forceNext.Store(true)
	c.Refresh()
}

// State returns the current map state.
func (c *Collector) State() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// Load restores the snapshots saved by previous runs, so the map is available
// immediately after a restart.
func (c *Collector) Load(ctx context.Context) error {
	snaps, err := c.store.ListSnapshots(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	for _, s := range snaps {
		c.snaps[s.IntegrationID] = s
	}
	c.mu.Unlock()
	return c.rebuild(ctx)
}

// CollectNow runs a collection round: every enabled integration, one at a
// time, from the edge of the network to its center (see roundOrder); the map
// is built once, at the end, from that coherent picture.
func (c *Collector) CollectNow(ctx context.Context) error {
	return c.collect(ctx, nil)
}

// collect runs the enabled integrations selected by pick (nil: a whole round)
// one at a time, from the edge to the center, and rebuilds the map once. The
// others keep their last snapshot; one failing keeps its last good data.
func (c *Collector) collect(ctx context.Context, pick func(store.Integration) bool) error {
	c.round.Lock()
	defer c.round.Unlock()

	all, err := c.store.ListIntegrations(ctx)
	if err != nil {
		return err
	}
	var enabled []store.Integration
	active := map[int64]bool{}
	for _, in := range all {
		if !in.Enabled {
			continue
		}
		active[in.ID] = true
		if pick == nil || pick(in) {
			enabled = append(enabled, in)
		}
	}
	if len(enabled) == 0 {
		// Nothing due: rebuild only when an integration was disabled or deleted.
		c.mu.RLock()
		stale := false
		for id := range c.snaps {
			stale = stale || !active[id]
		}
		c.mu.RUnlock()
		if !stale {
			return nil
		}
	}

	start := c.opts.Now()
	enabled = c.roundOrder(enabled)
	results := make([]store.Snapshot, 0, len(enabled))
	order := make([]int64, 0, len(enabled))
	for _, in := range enabled {
		if ctx.Err() != nil {
			break
		}
		results = append(results, c.collectOne(ctx, in))
		order = append(order, in.ID)
	}

	c.mu.Lock()
	snaps := make(map[int64]store.Snapshot, len(active))
	for id, s := range c.snaps {
		if active[id] { // disabled and deleted integrations drop out here
			snaps[id] = s
		}
	}
	c.mu.Unlock()
	// Errors are judged over at least half a round, not over the few seconds
	// between a round and a refresh right after it.
	errWindow := c.RoundInterval(ctx) / 2
	for _, r := range results {
		if c.changedSince(r) {
			continue // a change replaced these devices after this collection started
		}
		snaps[r.IntegrationID] = r
		c.traffic.observe(r, errWindow)
		if err := c.store.SaveSnapshot(ctx, r); err != nil {
			slog.Error("save snapshot", "integration", r.IntegrationID, "err", err)
		}
	}
	c.mu.Lock()
	c.snaps = snaps
	if pick == nil {
		c.lastRound = &Round{
			StartedAt: start, DurationMs: c.opts.Now().Sub(start).Milliseconds(), Order: order,
			IntervalS: int(c.RoundInterval(ctx) / time.Second),
		}
	}
	c.mu.Unlock()
	return c.rebuild(ctx)
}

// ErrDisabled is returned when running an integration that is disabled.
var ErrDisabled = errors.New("integration is disabled")

// CollectIntegration runs one integration now (user request), skipping its
// caches, and returns its new status. The map is rebuilt right away.
func (c *Collector) CollectIntegration(ctx context.Context, id int64) (Status, error) {
	c.round.Lock()
	defer c.round.Unlock()
	in, err := c.store.GetIntegration(ctx, id)
	if err != nil {
		return Status{}, err
	}
	if !in.Enabled {
		return Status{}, ErrDisabled
	}
	snap := c.collectOne(integration.WithForce(ctx), in)
	if !c.changedSince(snap) {
		c.traffic.observe(snap, c.RoundInterval(ctx)/2)
		if err := c.store.SaveSnapshot(ctx, snap); err != nil {
			slog.Error("save snapshot", "integration", snap.IntegrationID, "err", err)
		}
		c.mu.Lock()
		c.snaps[id] = snap
		c.mu.Unlock()
	}
	if err := c.rebuild(ctx); err != nil {
		return Status{}, err
	}
	return Status{
		IntegrationID: id, OK: snap.OK, Error: snap.Error, CollectedAt: snap.CollectedAt,
		DurationMs: snap.DurationMs, Devices: countDevices(snap.Devices),
	}, nil
}

func (c *Collector) collectOne(ctx context.Context, in store.Integration) store.Snapshot {
	busy := c.lockIntegration(in.ID)
	defer busy.Unlock()
	start := c.opts.Now()
	runLog := &integration.RunLog{}
	devices, err := c.runIntegration(integration.WithRunLog(ctx, runLog), in)
	c.saveRun(ctx, in.ID, "collect", start, countDevices(devices), err, runLog)
	snap := store.Snapshot{
		IntegrationID: in.ID,
		CollectedAt:   start,
		DurationMs:    c.opts.Now().Sub(start).Milliseconds(),
		OK:            err == nil,
		Devices:       devices,
	}
	if err != nil {
		slog.Warn("integration collection failed", "integration", in.Name, "type", in.Type, "err", err)
		snap.Error = err.Error()
		// Keep the last known devices: they are shown as offline instead of vanishing.
		c.mu.Lock()
		snap.Devices = c.snaps[in.ID].Devices
		c.failures[in.ID]++
		c.mu.Unlock()
	} else {
		c.mu.Lock()
		delete(c.failures, in.ID)
		c.mu.Unlock()
	}
	if snap.Devices == nil {
		snap.Devices = []model.Device{}
	}
	return snap
}

func (c *Collector) runIntegration(ctx context.Context, in store.Integration) (devices []model.Device, err error) {
	impl, err := c.reg.Get(in.Type)
	if err != nil {
		return nil, err
	}
	cfg, err := integration.OpenSecrets(c.box, impl.Info().Fields, in.Config)
	if err != nil {
		return nil, err
	}
	limit := c.opts.Timeout
	if t, ok := impl.(interface{ Timeout() time.Duration }); ok && t.Timeout() > limit {
		limit = t.Timeout() // plugins declare their own limit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	defer func() {
		// A buggy integration must never take the whole collector down.
		if r := recover(); r != nil {
			integration.RunLogFrom(ctx).Fail(integration.FailurePanicked)
			devices, err = nil, fmt.Errorf("integration panicked: %v", r)
		}
	}()
	ctx = integration.WithKnownSubnets(integration.WithInstance(ctx, in.ID), c.knownSubnets(in.ID))
	return impl.Collect(ctx, cfg)
}

func (c *Collector) rebuild(ctx context.Context) error {
	c.rebuildMu.Lock()
	defer c.rebuildMu.Unlock()
	c.mu.RLock()
	snaps := make([]store.Snapshot, 0, len(c.snaps))
	for _, s := range c.snaps {
		snaps = append(snaps, s)
	}
	c.mu.RUnlock()
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].IntegrationID < snaps[j].IntegrationID })

	sources := make([]topology.Source, 0, len(snaps))
	statuses := make([]Status, 0, len(snaps))
	for _, s := range snaps {
		sources = append(sources, topology.Source{IntegrationID: s.IntegrationID, Online: s.OK, Devices: s.Devices})
		c.mu.RLock()
		failures := c.failures[s.IntegrationID]
		c.mu.RUnlock()
		statuses = append(statuses, Status{
			IntegrationID: s.IntegrationID, OK: s.OK, Error: s.Error,
			CollectedAt: s.CollectedAt, DurationMs: s.DurationMs, Devices: countDevices(s.Devices),
			Failures: failures,
		})
	}
	now := c.opts.Now()
	c.trackCollecting(sources, now)
	c.loadPorts(ctx, now)
	c.loadAttachments(ctx)
	topo := topology.BuildWith(sources, topology.Options{
		LastSeen: c.rememberedPorts(now), Attached: c.rememberedAttachments(), Self: c.opts.Self.IPs, Now: now,
	})
	if err := c.store.SaveMACPorts(ctx, c.rememberPorts(topo, now), now.Add(-LastSeenTTL)); err != nil {
		slog.Warn("could not save where MACs were learned", "err", err)
	}
	if err := c.store.SaveAttachments(ctx, c.rememberAttachments(topo, now), now.Add(-AttachedTTL)); err != nil {
		slog.Warn("could not save where clients were seen", "err", err)
	}

	// Where each node hangs: clients carry it; devices only have their link.
	uplink := map[string]topology.Edge{}
	for _, e := range topo.Edges {
		if _, ok := uplink[e.Target]; !ok && e.Kind != topology.EdgeVPN {
			uplink[e.Target] = e
		}
	}
	c.followMovedDevices(ctx, topo)
	// Record what is present now (before user aliases are applied to labels).
	var seen []store.InventoryEntry
	for _, n := range topo.Nodes {
		if publishedContainer(n) {
			continue // it becomes an app below (apps are not in the inventory)
		}
		if n.Online && n.Kind != topology.KindWAN { // an uplink is not a device
			if n.ParentID == "" {
				if e, ok := uplink[n.ID]; ok && !strings.HasPrefix(e.Source, "wan:") {
					n.ParentID, n.Port = e.Source, e.SourcePort
				}
			}
			seen = append(seen, store.InventoryEntry{
				ID: n.ID, Kind: string(n.Kind), Label: n.Label, MAC: n.MAC, IP: n.IP,
				Hostname: n.Hostname, Vendor: n.Vendor, ParentID: n.ParentID, Port: n.Port,
			})
		}
	}
	// The inventory as the last round left it (the user's aliases, types and
	// pins), with what is present now seen now. It is recorded below, once
	// segments are drawn as their switch.
	inventory, err := c.store.ListInventory(ctx)
	if err != nil {
		return err
	}
	inventory = seenNow(inventory, seen, now)
	classifyNodes(&topo)
	expandApps(&topo)
	if gone := attachContainers(&topo); len(gone) > 0 {
		// Containers recorded as devices before they were shown as apps.
		c.forgetContainers(ctx, gone, inventory)
	}
	attachVMs(&topo)
	inventory = c.forgetGone(ctx, topo, inventory, now)
	applyInventory(&topo, inventory, now, c.Retention(ctx).OfflineVisible())
	seen = absorbedInventory(seen, topo, absorbSegments(&topo))
	if err := c.store.MarkSeen(ctx, seen, now); err != nil {
		return fmt.Errorf("update inventory: %w", err)
	}
	if inventory, err = c.store.ListInventory(ctx); err != nil {
		return err
	}
	labels, err := c.store.PortLabels(ctx)
	if err != nil {
		return err
	}
	for i := range topo.Nodes {
		topo.Nodes[i].PortLabels = labels[topo.Nodes[i].ID]
	}
	c.traffic.attach(&topo)
	c.markChangeable(ctx, &topo)
	c.checkOwnDNSName(ctx, &topo)
	alerts := c.watch(ctx, topo, inventory, statuses, now)

	c.mu.Lock()
	c.state = State{Topology: topo, Statuses: statuses, Alerts: alerts, GeneratedAt: now, Round: c.lastRound}
	c.mu.Unlock()
	return nil
}

// applyInventory applies user aliases and pins, and adds clients that left
// less than visible ago (Retention.OfflineVisible) as offline nodes.
func applyInventory(topo *topology.Topology, inventory []store.InventoryEntry, now time.Time, visible time.Duration) {
	present := make(map[string]bool, len(topo.Nodes))
	for i := range topo.Nodes {
		present[topo.Nodes[i].ID] = true
	}
	// What the nodes on the map are known by: a client that left is not drawn
	// again when its MAC or address belongs to a node that is here.
	here := map[string]bool{}
	for _, n := range topo.Nodes {
		for _, k := range []string{n.MAC, n.IP} {
			if k != "" {
				here[k] = true
			}
		}
	}
	byID := make(map[string]store.InventoryEntry, len(inventory))
	for _, e := range inventory {
		byID[e.ID] = e
	}
	for i := range topo.Nodes {
		n := &topo.Nodes[i]
		if e, ok := byID[n.ID]; ok {
			if e.Alias != "" {
				n.Label = e.Alias
			}
			n.Hidden = e.Hidden
			applyOverrides(n, e)
		}
	}
	for _, e := range inventory {
		if e.Kind != string(topology.KindClient) || present[e.ID] || now.Sub(e.LastSeen) > visible {
			continue
		}
		if (e.MAC != "" && here[e.MAC]) || (e.IP != "" && here[e.IP]) {
			continue // the same machine, on the map under another id
		}
		lastSeen := e.LastSeen
		n := topology.Node{
			ID: e.ID, Kind: topology.KindClient, Role: "client", Label: e.Label, Online: false,
			MAC: e.MAC, IP: e.IP, Hostname: e.Hostname, Vendor: e.Vendor, Hidden: e.Hidden,
			RandomMAC: model.MACAddress(e.MAC).IsRandomized(), LastSeen: &lastSeen,
		}
		if e.Alias != "" {
			n.Label = e.Alias
		}
		classifyNode(&n)
		applyOverrides(&n, e)
		if present[e.ParentID] {
			n.ParentID, n.Port = e.ParentID, e.Port
			topo.Edges = append(topo.Edges, topology.Edge{
				ID: "e:" + e.ParentID + "|" + e.ID, Source: e.ParentID, Target: e.ID,
				SourcePort: e.Port, Kind: topology.EdgeInferred,
			})
		}
		topo.Nodes = append(topo.Nodes, n)
	}
}

// classifyNodes fills type, OS, brand and product of every node.
func classifyNodes(topo *topology.Topology) {
	upstream := upstreamNodes(topo)
	for i := range topo.Nodes {
		nameModel(&topo.Nodes[i])
		classifyWith(&topo.Nodes[i], upstream[topo.Nodes[i].ID])
	}
}

// upstreamNodes are the nodes on an internet uplink: hung under a WAN node or
// answering at one of its gateways' addresses (the ISP's modem or router).
func upstreamNodes(topo *topology.Topology) map[string]bool {
	wans, gateways := map[string]bool{}, map[string]bool{}
	for _, n := range topo.Nodes {
		if n.Kind != topology.KindWAN {
			continue
		}
		wans[n.ID] = true
		if n.WAN != nil {
			for _, g := range n.WAN.Gateways {
				if a := model.Deref(g.Address); a != "" {
					if ip, err := netip.ParseAddr(a); err == nil && ip.Is6() {
						a = ip.WithZone("").String() // as the node's ips6 are written
					}
					gateways[a] = true
				}
			}
		}
	}
	out := map[string]bool{}
	for _, n := range topo.Nodes {
		if n.Kind != topology.KindWAN && (wans[n.ParentID] || (n.IP != "" && gateways[n.IP]) ||
			slices.ContainsFunc(topology.GlobalIPv6(n.IPs6), func(ip string) bool { return gateways[ip] })) {
			out[n.ID] = true
		}
	}
	return out
}

// nameModel replaces model identifiers with the names people know
// ("iPhone14,2" → "iPhone 13 Pro"). A DHCP name that is a model code
// ("SM-S911B") names the device too.
func nameModel(n *topology.Node) {
	if name, ok := models.Name(n.Model); ok {
		n.Model = name
	}
	if name, ok := models.Name(n.Hostname); ok {
		if n.Model == "" {
			n.Model = name
		}
		if n.Label == n.Hostname {
			n.Label = name
		}
	}
}

func classifyNode(n *topology.Node) { classifyWith(n, false) }

// classifyWith classifies a node; upstream when it is on an internet uplink.
func classifyWith(n *topology.Node, upstream bool) { classifySkipping(n, upstream, nil) }

// classifySkipping classifies a node without the certificates of the given
// ports (its apps').
func classifySkipping(n *topology.Node, upstream bool, appPorts map[int]bool) {
	if n.Kind == topology.KindWAN {
		n.Type = "wan"
		return
	}
	in := classify.Input{
		Kind: string(n.Kind), Role: n.Role, Vendor: n.Vendor, Model: n.Model, Hostname: n.Hostname,
		OS: n.ReportedOS, RandomMAC: n.RandomMAC, OpenPorts: n.OpenPorts, Services: n.Services,
		Titles: n.Titles, Banners: n.Banners, TTL: n.TTL, Self: slices.Contains(n.Services, "omini"),
		Upstream: upstream,
	}
	if n.DHCP != nil {
		in.DHCPParams, in.DHCPVendor = model.Deref(n.DHCP.Params), model.Deref(n.DHCP.VendorClass)
	}
	n.Evidence(&in, appPorts)
	if in.Hostname == "" && n.Kind != topology.KindClient {
		in.Hostname = n.Label // managed devices: the name reported by the integration
	}
	r := classify.Classify(in)
	n.Type, n.OS, n.Brand, n.Product, n.Reasons = r.Type, r.OS, r.Brand, r.Product, r.Reasons
	virtualType(n)
}

// virtualType: what an integration says a device is inside its host. A
// virtual network is that whatever its name says ("immich_default" is no
// Immich); a container without an address of its own is a container, its
// product (its logo) kept.
func virtualType(n *topology.Node) {
	d := n.Device
	switch {
	case n.Kind != topology.KindDevice || d == nil:
	case d.VirtualNetwork != nil:
		n.Type, n.Product, n.Reasons = classify.VirtualNetwork, "", []string{"integration:" + classify.VirtualNetwork}
	case d.Container != nil && !ownAddress(d):
		n.Type, n.Reasons = classify.Container, append(n.Reasons, "integration:"+classify.Container)
	}
}

// applyOverrides applies the user's corrections of the classification.
func applyOverrides(n *topology.Node, e store.InventoryEntry) {
	n.Note = e.Note
	n.OwnerID = e.OwnerID
	if e.DeviceType != "" {
		n.Type = e.DeviceType
		n.Reasons = append([]string{"user"}, n.Reasons...)
	}
	if e.Icon != "" {
		n.Icon = e.Icon
	}
}

// countDevices counts devices and the hosts they report (a network scan
// reports a single gateway with every host under it), without counting a
// device twice when it also appears among the hosts.
// saveRun records one run in the integration's history. A run that could
// not be saved is only logged: the history must never stop a round.
func (c *Collector) saveRun(ctx context.Context, id int64, action string, start time.Time, devices int, err error, l *integration.RunLog) {
	r := store.Run{
		IntegrationID: id, Action: action, StartedAt: start, DurationMs: c.opts.Now().Sub(start).Milliseconds(),
		OK: err == nil, Devices: devices, Log: l.String(),
	}
	if err != nil {
		r.Error, r.Failure = err.Error(), string(l.Failure())
	}
	if err := c.store.AddRun(context.WithoutCancel(ctx), r); err != nil {
		slog.Warn("could not save an integration run", "integration", id, "err", err)
	}
}

func countDevices(devices []model.Device) int {
	n := len(devices)
	own := map[string]bool{}
	for _, d := range devices {
		for _, m := range d.MACs {
			own[string(m)] = true
		}
		for _, ip := range d.IPs {
			own[ip] = true
		}
	}
	for _, d := range devices {
		for _, h := range d.Hosts {
			if (h.MAC != nil && own[string(*h.MAC)]) || own[h.IP] {
				continue
			}
			n++
		}
	}
	return n
}

// LastSeenTTL is how long a MAC keeps its last switch port after the switch
// forgets it (MAC tables age idle entries out after about five minutes).
const LastSeenTTL = 6 * time.Hour

type seenAt struct {
	topology.PortRef
	at time.Time
}

func (c *Collector) rememberedPorts(now time.Time) map[model.MACAddress]topology.PortRef {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[model.MACAddress]topology.PortRef, len(c.lastSeen))
	for m, s := range c.lastSeen {
		if now.Sub(s.at) > LastSeenTTL {
			delete(c.lastSeen, m)
			continue
		}
		out[m] = s.PortRef
	}
	return out
}

// loadPorts reads the remembered ports from the database once, so they
// survive a restart.
func (c *Collector) loadPorts(ctx context.Context, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastSeen != nil {
		return
	}
	c.lastSeen = map[model.MACAddress]seenAt{}
	saved, err := c.store.MACPorts(ctx, now.Add(-LastSeenTTL))
	if err != nil {
		slog.Warn("could not read where MACs were learned", "err", err)
		return
	}
	for _, p := range saved {
		c.lastSeen[model.MACAddress(p.MAC)] = seenAt{topology.PortRef{Node: p.NodeID, Port: p.Port}, p.SeenAt}
	}
}

// rememberPorts notes where the switches learned each MAC this round and
// returns those entries, to be saved.
func (c *Collector) rememberPorts(topo topology.Topology, now time.Time) []store.MACPort {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastSeen == nil {
		c.lastSeen = map[model.MACAddress]seenAt{}
	}
	var seen []store.MACPort
	for _, n := range topo.Nodes {
		if n.Kind != topology.KindDevice || n.Device == nil || !n.Online {
			continue
		}
		for _, f := range n.Device.Fdb {
			c.lastSeen[f.MAC] = seenAt{topology.PortRef{Node: n.ID, Port: f.Port}, now}
			seen = append(seen, store.MACPort{MAC: string(f.MAC), NodeID: n.ID, Port: f.Port, SeenAt: now})
		}
	}
	return seen
}

// AttachedTTL is how long a client keeps the place it was last seen for sure
// (an access point, a switch port) without being seen there again.
const AttachedTTL = 365 * 24 * time.Hour

// loadAttachments reads where clients were last seen for sure, once, so it
// survives a restart.
func (c *Collector) loadAttachments(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attached != nil {
		return
	}
	c.attached = map[model.MACAddress]topology.Attachment{}
	saved, err := c.store.Attachments(ctx)
	if err != nil {
		slog.Warn("could not read where clients were seen", "err", err)
		return
	}
	for _, a := range saved {
		c.attached[model.MACAddress(a.MAC)] = topology.Attachment{Node: a.NodeID, Port: a.Port, WiFi: a.WiFi, SSID: a.SSID, Band: a.Band}
	}
}

func (c *Collector) rememberedAttachments() map[model.MACAddress]topology.Attachment {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[model.MACAddress]topology.Attachment, len(c.attached))
	for m, a := range c.attached {
		out[m] = a
	}
	return out
}

// rememberAttachments notes where clients were seen for sure this round and
// returns them, to be saved.
func (c *Collector) rememberAttachments(topo topology.Topology, now time.Time) []store.Attachment {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attached == nil {
		c.attached = map[model.MACAddress]topology.Attachment{}
	}
	out := make([]store.Attachment, 0, len(topo.Attached))
	for m, a := range topo.Attached {
		c.attached[m] = a
		out = append(out, store.Attachment{
			MAC: string(m), NodeID: a.Node, Port: a.Port, WiFi: a.WiFi, SSID: a.SSID, Band: a.Band, SeenAt: now,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MAC < out[j].MAC })
	return out
}
