import { describe, expect, it } from 'vitest'

import { createAppI18n } from '@/i18n'
import {
  alertText,
  alertTip,
  attentionCount,
  concerns,
  moved,
  resolvable,
  sortAlerts,
  worstByNode,
} from '@/lib/alerts'
import type { Alert } from '@/lib/types'

const i18n = createAppI18n('en')
const t = i18n.global.t as unknown as (k: string, p?: Record<string, unknown>) => string

const alert = (over: Partial<Alert>): Alert => ({
  id: 1,
  key: 'k',
  rule: 'high_cpu',
  severity: 'warning',
  params: {},
  opened_at: '2026-10-07T10:00:00Z',
  updated_at: '2026-10-07T10:00:00Z',
  dismissed: false,
  ...over,
})

describe('alerts', () => {
  it('words an update by what the device said', () => {
    const update = (params: Record<string, unknown>) =>
      alertText(alert({ rule: 'update_pending', params: { node: 'ap', ...params } }), t, 'en')
        .detail
    expect(update({ latest: '1.1.6', updates: 2 })).toBe('1.1.6 is available (2 updates).')
    expect(update({ latest: '1.1.6' })).toBe('1.1.6 is available.')
    expect(update({ latest: '1.1.6', reboot: true })).toBe(
      '1.1.6 is available; installing needs a reboot.',
    )
    expect(update({ updates: 7 })).toBe('7 updates available.')
  })

  it('writes the error rate as the language does', () => {
    const pt = createAppI18n('pt-BR').global.t as unknown as typeof t
    const a = alert({
      rule: 'interface_errors',
      params: {
        node: 'sw',
        iface: 'ether2',
        rx_errors: 49,
        tx_errors: 0,
        per_min: 24.5,
        limit: 7.5,
      },
    })
    expect(alertText(a, pt, 'pt-BR').detail).toBe(
      '24,5 erros por minuto na última coleta (49 de recepção, 0 de transmissão); o limite é 7,5.',
    )
    expect(alertText(a, t, 'en').detail).toBe(
      '24.5 errors a minute in the last round (49 receive, 0 transmit); the limit is 7.5.',
    )
  })

  it('fits the tip to the alert', () => {
    const slow = (params: Alert['params']) =>
      alertTip(alert({ rule: 'slow_uplink', params: { speed_mbps: 1000, ...params } }), t)
    expect(slow({ limit_mbps: 10000 })).toMatch(/they should reach 10 Gbps\.$/)
    expect(slow({ limit_mbps: 100 })).toMatch(/they should reach 100 Mbps\.$/)
    expect(slow({})).toMatch(/they should reach 1 Gbps\.$/) // from before the threshold
    const errors = (params: Alert['params']) =>
      alertTip(alert({ rule: 'interface_errors', params }), t)
    expect(errors({ radio: true })).toMatch(/interference/)
    expect(errors({ radio: false })).toMatch(/replace the cable/)
    expect(errors({})).toMatch(/replace the cable/)
    const missing = ['en', 'pt-BR'].filter(
      (locale) => !createAppI18n(locale).global.te('insights.tips.interface_errors_radio'),
    )
    expect(missing).toEqual([])
  })

  it('gives each insecure service its own tip and detail', () => {
    const keys = ['ftp', 'telnet', 'http', 'vnc', 'docker', 'redis', 'memcached']
    keys.push('elasticsearch', 'mongodb', 'ipmi', 'tr069')
    const missing = ['en', 'pt-BR'].flatMap((locale) =>
      keys
        .filter((k) => !createAppI18n(locale).global.te(`insights.tips.insecure_service_${k}`))
        .map((k) => `${locale}: ${k}`),
    )
    expect(missing).toEqual([])
    const insecure = (params: Alert['params']) =>
      alert({ rule: 'insecure_service', severity: 'critical', params: { node: 'srv', ...params } })
    const docker = insecure({ service: 'Docker API', port: 2375, key: 'docker', kind: 'noauth' })
    expect(alertTip(docker, t)).toMatch(/close port 2375/)
    expect(alertText(docker, t, 'en')).toEqual({
      title: 'Docker API open on srv',
      detail: 'Port 2375: by default it asks for no password, so anyone on the network can use it.',
    })
    const tr069 = insecure({ service: 'TR-069', port: 7547, key: 'tr069', kind: 'weak' })
    expect(alertText(tr069, t, 'en').detail).toBe(
      'Port 7547: remote management whose password is often bypassed.',
    )
    expect(alertTip(tr069, t)).toMatch(/LAN side/)
    // An alert from before the services were told apart keeps the general texts.
    const old = insecure({ service: 'Telnet', port: 23 })
    expect(alertTip(old, t)).toBe('Turn it off on the device, or use SSH, SFTP or HTTPS instead.')
    expect(alertText(old, t, 'en').detail).toBe('Port 23: passwords and data travel unencrypted.')
  })

  it('describes each rule with its values', () => {
    expect(alertText(alert({ params: { node: 'OPNsense', pct: 97 } }), t, 'en')).toEqual({
      title: 'High CPU on OPNsense',
      detail: 'CPU at 97%.',
    })
    const slow = alertText(
      alert({
        rule: 'slow_uplink',
        params: { node: 'AP', from: 'Switch', port: 'Port 3', speed_mbps: 100 },
      }),
      t,
      'en',
    )
    expect(slow.detail).toBe('The link from Switch (Port 3) runs at 100M: below 1 Gbps.')
    const slower = alertText(
      alert({
        rule: 'slow_uplink',
        params: { node: 'AP', from: 'Switch', port: 'Port 3', speed_mbps: 1000, limit_mbps: 2500 },
      }),
      t,
      'en',
    )
    expect(slower.detail).toBe('The link from Switch (Port 3) runs at 1G: below 2.5 Gbps.')
    const errors = (params: Record<string, unknown>) =>
      alertText(
        alert({ rule: 'interface_errors', params: { node: 'sw', iface: 'ether2', ...params } }),
        t,
        'en',
      ).detail
    expect(errors({ rx_errors: 12, tx_errors: 0, per_min: 24, limit: 10 })).toBe(
      '24 errors a minute in the last round (12 receive, 0 transmit); the limit is 10.',
    )
    // An alert from before the rate.
    expect(errors({ rx_errors: 4, tx_errors: 0 })).toBe(
      '4 receive and 0 transmit errors in the last poll: check the cable or transceiver.',
    )
    const offline = alertText(
      alert({ rule: 'device_offline', params: { node: 'sw', error: 'timeout' } }),
      t,
      'en',
    )
    expect(offline.detail).toContain('timeout')
    const update = alertText(
      alert({
        rule: 'update_pending',
        params: { node: 'fw', latest: '25.7', updates: 3, reboot: true },
      }),
      t,
      'en',
    )
    expect(update.detail).toContain('reboot')
  })

  it('has a text for every rule in both languages', () => {
    const rules = [
      'device_offline',
      'integration_failed',
      'wan_down',
      'wan_degraded',
      'duplicate_ip',
      'update_pending',
      'disk_full',
      'hot_cpu',
      'high_cpu',
      'high_memory',
      'slow_uplink',
      'interface_errors',
      'weak_wifi',
      'saturated_link',
      'unmanaged_switch',
      'unknown_neighbor',
      'new_device',
      'iot_with_trusted',
      'high_swap',
      'hot_sensor',
      'wifi_open',
      'reboot_pending',
      'vpn_down',
      'service_stopped',
      'wifi_channel_conflict',
      'port_forward',
      'upnp_forward',
      'loop',
    ]
    for (const locale of ['en', 'pt-BR']) {
      const { global } = createAppI18n(locale)
      for (const r of rules) {
        expect(global.te(`insights.rules.${r}.title`), `${locale} ${r}`).toBe(true)
        expect(global.te(`insights.rules.${r}.detail`), `${locale} ${r}`).toBe(true)
      }
      expect(global.te('insights.tips.iot_with_trusted'), `${locale} tip`).toBe(true)
      expect(global.te('insights.tips.high_swap'), `${locale} tip`).toBe(true)
      expect(global.te('insights.tips.hot_sensor'), `${locale} tip`).toBe(true)
      expect(global.te('insights.tips.wifi_open'), `${locale} tip`).toBe(true)
      expect(global.te('insights.tips.reboot_pending'), `${locale} tip`).toBe(true)
      expect(global.te('insights.tips.vpn_down'), `${locale} tip`).toBe(true)
      expect(global.te('insights.tips.service_stopped'), `${locale} tip`).toBe(true)
      for (const tip of [
        'iot_with_trusted',
        'wifi_channel_conflict',
        'port_forward',
        'upnp_forward',
        'loop',
      ])
        expect(global.te(`insights.tips.${tip}`), `${locale} ${tip}`).toBe(true)
    }
  })

  it('words a loop by how it was found', () => {
    const loop = (params: Alert['params']) =>
      alertText(alert({ rule: 'loop', severity: 'critical', params }), t, 'en')
    const ring = loop({
      signal: 'ring',
      node: 'sw2',
      port: 'p2',
      peer: 'sw3',
      peer_port: 'p7',
      switches: 'sw2, sw1, sw3',
      nodes: ['dev:sw2', 'dev:sw1', 'dev:sw3'],
    })
    expect(ring.title).toBe('Network loop on sw2')
    expect(ring.detail).toMatch(/^sw2, sw1, sw3 are cabled in a ring.*from sw3 p7 to sw2 p2\.$/)
    const mine = loop({
      signal: 'own_mac',
      node: 'sw1',
      mac: '02:00:00:00:00:01',
      ports: 'p3',
      port: 'p3',
    })
    expect(mine.detail).toBe(
      'It learns its own address 02:00:00:00:00:01 on p3: what it sends comes back to it. Unplug the cable on sw1 p3.',
    )
    const client = loop({
      signal: 'client_mac',
      node: 'sw1',
      mac: 'aa:bb',
      ports: 'p3, p4',
      port: 'p4',
    })
    expect(client.detail).toMatch(/^aa:bb is learned on p3, p4 at once.*on sw1 p4\.$/)
    // Every switch of the ring shows it.
    expect(
      concerns(alert({ rule: 'loop', params: { nodes: ['dev:sw1', 'dev:sw2'] } }), 'dev:sw1'),
    ).toBe(true)
  })

  it('tells the access points left on automatic channel', () => {
    const wifi = (params: Alert['params']) =>
      alertText(alert({ rule: 'wifi_channel_conflict', params }), t, 'en').detail
    expect(wifi({ aps: 'hall (6), office (6)' })).toBe('On 2.4 GHz: hall (6), office (6).')
    expect(wifi({ aps: 'hall (6), attic (6)', auto_aps: 'attic' })).toBe(
      'On 2.4 GHz: hall (6), attic (6). On automatic channel (left to their controller): attic.',
    )
  })

  it('tells where a device DHCP moved answers now', () => {
    const offline = alert({
      rule: 'device_offline',
      severity: 'critical',
      node_id: 'dev:sw',
      params: {
        node: 'Horaco switch',
        error: 'no route to host',
        moved_from: '192.168.1.96',
        moved_to: '192.168.1.110',
        integration_id: 3,
      },
    })
    expect(alertText(offline, t, 'en').detail).toBe(
      "Its integration could not reach it at 192.168.1.96: it answers at 192.168.1.110 now. Update the integration's address.",
    )
    expect(alertTip(offline, t)).toContain('press "Use 192.168.1.110"')
    expect(moved(offline)).toEqual({ integration: 3, from: '192.168.1.96', to: '192.168.1.110' })
    expect(moved({ ...offline, resolved_at: '2026-10-07T11:00:00Z' })).toBeNull()
    // The normal case keeps its texts.
    const plain = alert({ rule: 'device_offline', params: { node: 'NAS', error: 'timeout' } })
    expect(alertText(plain, t, 'en').detail).toBe('Its integration could not reach it: timeout')
    expect(alertTip(plain, t)).toMatch(/^Check that it is powered/)
    expect(moved(plain)).toBeNull()
    const failing = alert({
      rule: 'integration_failed',
      params: {
        integration: 'Horaco',
        moved_from: '192.168.1.96',
        moved_to: '192.168.1.110',
        integration_id: 3,
      },
    })
    expect(alertText(failing, t, 'en').detail).toContain('answers at 192.168.1.110 now')
    for (const locale of ['en', 'pt-BR']) {
      const { global } = createAppI18n(locale)
      expect(global.te('insights.tipMoved'), `${locale} tip`).toBe(true)
      for (const r of ['device_offline', 'integration_failed'])
        expect(global.te(`insights.rules.${r}.detailMoved`), `${locale} ${r}`).toBe(true)
    }
  })

  it('sorts by severity, then newest', () => {
    const list = sortAlerts([
      alert({ id: 1, severity: 'info' }),
      alert({ id: 2, severity: 'critical', opened_at: '2026-10-01T00:00:00Z' }),
      alert({ id: 3, severity: 'critical', opened_at: '2026-10-05T00:00:00Z' }),
    ])
    expect(list.map((a) => a.id)).toEqual([3, 2, 1])
  })

  it('marks each node with its worst open alert and counts what needs attention', () => {
    const list = [
      alert({ id: 1, node_id: 'a', severity: 'info' }),
      alert({ id: 2, node_id: 'a', severity: 'warning' }),
      alert({ id: 3, node_id: 'b', severity: 'critical', dismissed: true }),
      alert({ id: 4, severity: 'critical' }),
    ]
    expect([...worstByNode(list)]).toEqual([['a', 'warning']])
    expect(attentionCount(list)).toBe(2)
  })

  it('offers Resolve on a channel conflict with radios to move, on every access point it lists', () => {
    const wifi = alert({
      rule: 'wifi_channel_conflict',
      node_id: 'dev:hall',
      params: { movable: 2, nodes: ['dev:hall', 'dev:office'] },
    })
    expect(resolvable(wifi)).toBe(true)
    expect(resolvable({ ...wifi, params: { movable: 0 } })).toBe(false)
    expect(resolvable({ ...wifi, resolved_at: '2026-10-08T00:00:00Z' })).toBe(false)
    expect(resolvable(alert({}))).toBe(false)
    expect(concerns(wifi, 'dev:office')).toBe(true)
    expect(concerns(wifi, 'dev:hall')).toBe(true)
    expect(concerns(wifi, 'dev:attic')).toBe(false)
    expect(concerns(alert({ node_id: 'a' }), 'a')).toBe(true)
  })

  it('tells what a port forward exposes', () => {
    const text = alertText(
      alert({
        rule: 'port_forward',
        params: {
          node: 'gw',
          ports: '443',
          protocol: 'tcp',
          target: 'nas',
          internal: '192.168.1.10:443',
          description: 'Nextcloud',
        },
      }),
      t,
      'en',
    )
    expect(text).toEqual({
      title: 'Port 443/tcp open to nas',
      detail: 'gw forwards it from the internet to 192.168.1.10:443. Nextcloud',
    })
  })
})
