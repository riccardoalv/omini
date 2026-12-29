import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { history, shiftDates } from '../demo'

describe('demo data', () => {
  it('moves every ISO date and nothing else', () => {
    const out = shiftDates(
      {
        at: '2026-12-28T10:00:00Z',
        list: [{ seen: '2026-12-28T09:00:00.5Z' }],
        name: '2026 plan',
        n: 3,
      },
      3600_000,
    )
    expect(out).toEqual({
      at: '2026-12-28T11:00:00.000Z',
      list: [{ seen: '2026-12-28T10:00:00.500Z' }],
      name: '2026 plan',
      n: 3,
    })
  })

  it('draws a day of traffic around the port rate, the same on every visit', () => {
    const all = {
      '/api/topology': {
        topology: { nodes: [{ id: 'sw', traffic: { ge1: { rx_bps: 8e6, tx_bps: 2e6 } } }] },
      },
    }
    const q = new URLSearchParams({ node: 'sw', iface: 'ge1', hours: '24' })
    const a = history(all, q)
    expect(a.length).toBeGreaterThan(280)
    expect(Math.max(...a.map((p) => p.rx_bps))).toBeLessThan(8e6 * 1.4)
    expect(Math.max(...a.map((p) => p.rx_bps))).toBeGreaterThan(8e6 * 0.5)
    expect(history(all, q).map((p) => p.rx_bps)).toEqual(a.map((p) => p.rx_bps))
    const unknown = history(all, new URLSearchParams({ node: 'x', iface: 'y', hours: '1' }))
    expect(unknown.length).toBe(61)
    expect(unknown.every((p) => p.rx_bps > 0)).toBe(true)
  })
})

describe('demo requests', () => {
  beforeEach(() => {
    vi.resetModules()
    vi.stubEnv('VITE_DEMO', '1')
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({
        json: async () => ({
          captured_at: new Date(Date.now() - 3600_000).toISOString(),
          responses: {
            '/api/vlans': [{ id: 20, at: new Date(Date.now() - 7200_000).toISOString() }],
          },
        }),
      })),
    )
  })
  afterEach(() => {
    vi.unstubAllEnvs()
    vi.unstubAllGlobals()
  })

  it('answers what was captured, as if captured now, and refuses changes', async () => {
    const { demoRequest, isDemo, readOnly } = await import('../demo')
    expect(isDemo).toBe(true)
    const vlans = await demoRequest('GET', '/api/vlans')
    const at = Date.parse((vlans.body as { at: string }[])[0]!.at)
    expect(Math.abs(Date.now() - 3600_000 - at)).toBeLessThan(5000)
    expect(await demoRequest('PUT', '/api/vlans')).toEqual({
      status: 403,
      body: { error: readOnly },
    })
    expect((await demoRequest('GET', '/api/nope')).status).toBe(404)
    expect((await demoRequest('GET', '/api/auth/status')).body).toMatchObject({
      authenticated: true,
    })
    expect((await demoRequest('GET', '/api/presence?before=1&limit=100')).body).toEqual([])
  })
})
