import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import { alertsState } from '@/lib/alerts'
import { api } from '@/lib/api'
import type { Alert, PresenceEvent } from '@/lib/types'

import { plugins } from '../../components/__tests__/helpers'
import AlertsView from '../AlertsView.vue'

vi.mock('@/lib/api', async (orig) => {
  const mod = await orig<typeof import('@/lib/api')>()
  return {
    ...mod,
    api: {
      ...mod.api,
      alerts: vi.fn<typeof mod.api.alerts>(),
      dismissAlert: vi.fn<typeof mod.api.dismissAlert>(),
      dismissAlerts: vi.fn<typeof mod.api.dismissAlerts>(),
      presence: vi.fn<typeof mod.api.presence>(),
      inventory: vi.fn<typeof mod.api.inventory>(),
      wifiChannelPlan: vi.fn<typeof mod.api.wifiChannelPlan>(),
      changeSettings: vi.fn<typeof mod.api.changeSettings>(),
    },
  }
})

const alert = (over: Partial<Alert>): Alert => ({
  id: 1,
  key: 'k',
  rule: 'high_cpu',
  severity: 'warning',
  node_id: 'dev:fw',
  params: { node: 'OPNsense', pct: 91 },
  opened_at: new Date().toISOString(),
  updated_at: new Date().toISOString(),
  dismissed: false,
  ...over,
})

const event = (over: Partial<PresenceEvent>): PresenceEvent => ({
  id: 1,
  node_id: 'mac:aa',
  kind: 'join',
  at: new Date().toISOString(),
  label: 'Phone',
  ...over,
})

function setup() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'map', component: { template: '<div />' } },
      { path: '/alerts', name: 'alerts', component: AlertsView },
    ],
  })
  return router
}

describe('AlertsView', () => {
  beforeEach(() => {
    alertsState.list = []
    alertsState.loaded = false
    vi.mocked(api.alerts).mockResolvedValue([
      alert({ id: 1 }),
      alert({
        id: 2,
        rule: 'disk_full',
        severity: 'critical',
        params: { node: 'NAS', mount: '/', pct: 95 },
      }),
      alert({
        id: 3,
        rule: 'unmanaged_switch',
        severity: 'info',
        node_id: 'seg:x',
        dismissed: true,
        params: { parent: 'sw', port: 'Port 5', macs: 4 },
      }),
    ])
    vi.mocked(api.presence).mockResolvedValue([
      event({ id: 3, kind: 'leave' }),
      event({ id: 2, kind: 'join', first: true, label: 'TV', node_id: 'mac:bb' }),
    ])
    vi.mocked(api.dismissAlert).mockResolvedValue()
    vi.mocked(api.inventory).mockResolvedValue([
      {
        id: 'mac:aa',
        kind: 'client',
        label: '192.168.1.10',
        alias: 'Kitchen tablet',
        hidden: false,
        first_seen: '2026-10-01T00:00:00Z',
        last_seen: '2026-10-07T00:00:00Z',
        online: false,
      },
    ])
  })

  it('lists open alerts, most severe first, hiding dismissed ones', async () => {
    const router = setup()
    await router.push('/alerts')
    const w = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    const rows = w.findAll('[data-test=alert]')
    expect(rows.map((r) => r.text())).toEqual([
      expect.stringContaining('Disk almost full on NAS'),
      expect.stringContaining('High CPU on OPNsense'),
    ])
    await w.get('[data-test=sev-critical]').trigger('click')
    expect(w.findAll('[data-test=alert]')).toHaveLength(1)
    w.unmount()
  })

  it('offers the address a device DHCP moved answers at now', async () => {
    vi.mocked(api.alerts).mockResolvedValue([
      alert({
        id: 4,
        rule: 'device_offline',
        severity: 'critical',
        node_id: 'dev:sw',
        params: {
          node: 'Horaco switch',
          moved_from: '192.168.1.96',
          moved_to: '192.168.1.110',
          integration_id: 3,
        },
      }),
      alert({ id: 1 }),
    ])
    const router = setup()
    await router.push('/alerts')
    const w = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    const rows = w.findAll('[data-test=alert]')
    expect(rows[0]!.text()).toContain('it answers at 192.168.1.110 now')
    expect(rows[0]!.get('[data-test=move-address]').text()).toBe('Use 192.168.1.110')
    expect(rows[1]!.find('[data-test=move-address]').exists()).toBe(false)
    w.unmount()
  })

  it('dismisses an alert and opens a node on the map', async () => {
    const router = setup()
    await router.push('/alerts')
    const w = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    await w.findAll('[data-test=alert-dismiss]')[1]!.trigger('click')
    expect(api.dismissAlert).toHaveBeenCalledWith(1, true)
    await flushPromises()
    expect(w.findAll('[data-test=alert]')).toHaveLength(1)

    await w.get('[data-test=alert-map]').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.name).toBe('map')
    expect(router.currentRoute.value.query.node).toBe('dev:fw')
    w.unmount()
  })

  it('dismisses every alert the list shows in one call, without asking', async () => {
    const open = [
      alert({ id: 1 }),
      alert({ id: 4, key: 'k4', rule: 'weak_wifi', params: { node: 'Phone', signal: -80 } }),
      alert({ id: 2, rule: 'disk_full', severity: 'critical', params: { node: 'NAS', pct: 95 } }),
    ]
    vi.mocked(api.alerts).mockResolvedValue(open)
    vi.mocked(api.dismissAlerts).mockImplementation(async (severity) => {
      const hit = open.filter((a) => !severity || a.severity === severity)
      vi.mocked(api.alerts).mockResolvedValue(
        open.map((a) => (hit.includes(a) ? { ...a, dismissed: true } : a)),
      )
      return { dismissed: hit.length }
    })
    const router = setup()
    await router.push('/alerts')
    const w = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    expect(w.get('[data-test=dismiss-all]').text()).toBe('Dismiss all (3)')

    // Filtered to warnings: only those two go.
    await w.get('[data-test=sev-warning]').trigger('click')
    expect(w.get('[data-test=dismiss-all]').text()).toBe('Dismiss all (2)')
    await w.get('[data-test=dismiss-all]').trigger('click')
    await flushPromises()
    expect(api.dismissAlerts).toHaveBeenLastCalledWith('warning')
    expect(w.findAll('[data-test=alert]')).toHaveLength(0)
    expect(w.find('[data-test=dismiss-all]').exists()).toBe(false)
    await w.get('[data-test=sev-all]').trigger('click')
    expect(w.findAll('[data-test=alert]').map((r) => r.text())).toEqual([
      expect.stringContaining('Disk almost full on NAS'),
    ])
    // One left: its own button is enough.
    expect(w.find('[data-test=dismiss-all]').exists()).toBe(false)
    expect(w.find('[role=dialog]').exists()).toBe(false)
    w.unmount()
  })

  it('shows the timeline by day, and only new devices when asked', async () => {
    const router = setup()
    await router.push('/alerts?tab=timeline')
    const w = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    const rows = w.findAll('[data-test=event]')
    expect(rows.map((r) => r.text())).toEqual([
      expect.stringContaining('Kitchen tablet left the network'),
      expect.stringContaining('TV seen for the first time'),
    ])
    expect(w.text()).toContain('Today')
    await w.get('[data-test=new-only]').setValue(true)
    await flushPromises()
    expect(api.presence).toHaveBeenLastCalledWith({ before: undefined, limit: 100, first: true })
    w.unmount()
  })

  it('resolves a Wi-Fi channel conflict from its alert', async () => {
    const wifi = (id: number, movable: number) =>
      alert({
        id,
        rule: 'wifi_channel_conflict',
        node_id: 'dev:hall',
        params: { aps: 'hall (6), office (6)', movable, nodes: ['dev:hall', 'dev:office'] },
      })
    vi.mocked(api.alerts).mockResolvedValue([wifi(7, 1)])
    vi.mocked(api.changeSettings).mockResolvedValue({ allow_destructive: false, dns_domain: '' })
    vi.mocked(api.wifiChannelPlan).mockResolvedValue({ steps: [], skipped: [] })
    const router = setup()
    await router.push('/alerts')
    const w = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    await w.get('[data-test=alert-resolve]').trigger('click')
    await flushPromises()
    expect(api.wifiChannelPlan).toHaveBeenCalled()
    expect(w.find('[role=dialog]').exists()).toBe(true)
    w.unmount()

    // Nothing movable (every access point on auto): no button.
    vi.mocked(api.alerts).mockResolvedValue([wifi(8, 0)])
    const again = mount(AlertsView, { global: { plugins: [...plugins(), router] } })
    await flushPromises()
    expect(again.find('[data-test=alert-resolve]').exists()).toBe(false)
    again.unmount()
  })
})
