// The demo: the web UI built with VITE_DEMO=1 (the project's GitHub Pages
// site), with no server behind it. GET requests are answered from data.json,
// captured from the devnet's fictional Acme network by site/demo/capture.py;
// anything that would change something is refused.

/** Whether this build is the demo. */
export const isDemo = import.meta.env.VITE_DEMO === '1'

/** Where the demo's files are, next to the built UI. */
const base = () => import.meta.env.BASE_URL

interface Captured {
  captured_at: string
  responses: Record<string, unknown>
}

let loaded: Promise<Record<string, unknown>> | undefined

/** The captured answers, their dates moved so that the capture is "now". */
function responses(): Promise<Record<string, unknown>> {
  loaded ??= fetch(`${base()}data.json`)
    .then((r) => r.json() as Promise<Captured>)
    .then((c) => shiftDates(c.responses, Date.now() - Date.parse(c.captured_at)))
  return loaded
}

const isoDate = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d/

/** Moves every ISO date in v by ms. */
export function shiftDates<T>(v: T, ms: number): T {
  if (typeof v === 'string') {
    if (!isoDate.test(v)) return v
    const t = Date.parse(v)
    return (Number.isNaN(t) ? v : new Date(t + ms).toISOString()) as T
  }
  if (Array.isArray(v)) return v.map((x) => shiftDates(x, ms)) as T
  if (v && typeof v === 'object') {
    const out: Record<string, unknown> = {}
    for (const [k, x] of Object.entries(v)) out[k] = shiftDates(x, ms)
    return out as T
  }
  return v
}

export interface DemoAnswer {
  status: number
  body?: unknown
}

export const readOnly = 'This is a demo with a fictional network: nothing can be changed here.'

/** Answers a request the way the server would have when captured. */
export async function demoRequest(method: string, path: string): Promise<DemoAnswer> {
  if (path === '/api/auth/status') {
    return { status: 200, body: { authenticated: true, setup_required: false, username: 'demo' } }
  }
  if (method !== 'GET') return { status: 403, body: { error: readOnly } }
  const all = await responses()
  if (path in all) return { status: 200, body: all[path] }
  const url = new URL(path, 'http://demo')
  if (url.pathname === '/api/history') {
    return { status: 200, body: history(all, url.searchParams) }
  }
  if (url.pathname === '/api/presence') return { status: 200, body: [] }
  return { status: 404, body: { error: 'not in the demo' } }
}

/** URL of an app catalog icon in the demo. */
export const demoIconURL = (name: string) => `${base()}icons/${name}.svg`

/** Names of the catalog icons the demo carries. */
export async function demoIcons(): Promise<string[]> {
  return ((await responses())['/api/icons'] as string[] | undefined) ?? []
}

/** A day of traffic for a port, drawn around the rate it has on the map:
 * quiet at night, busy during the day, the same curve on every visit. */
export function history(all: Record<string, unknown>, q: URLSearchParams) {
  const node = q.get('node') ?? ''
  const iface = q.get('iface') ?? ''
  const hours = Number(q.get('hours') ?? 24) || 24
  const { rx, tx } = rateOf(all, node, iface)
  const step = hours <= 1 ? 60_000 : hours <= 24 ? 5 * 60_000 : 3600_000
  const now = Date.now()
  let seed = 0
  for (const c of node + iface) seed = (seed * 31 + c.charCodeAt(0)) >>> 0
  const points = []
  for (let t = now - hours * 3600_000; t <= now; t += step) {
    const hour = new Date(t).getHours() + new Date(t).getMinutes() / 60
    const day = 0.25 + 0.75 * Math.max(0, Math.sin(((hour - 6) / 16) * Math.PI))
    seed = (seed * 1103515245 + 12345) >>> 0
    const noise = 0.7 + ((seed >>> 8) % 1000) / 1666
    points.push({
      at: new Date(t).toISOString(),
      rx_bps: Math.round(rx * day * noise),
      tx_bps: Math.round(tx * day * noise),
    })
  }
  return points
}

interface Rate {
  rx_bps: number
  tx_bps: number
}

/** The port's current rate in the captured map (a Wi-Fi client's own
 * traffic, or a little when there is none). */
function rateOf(all: Record<string, unknown>, node: string, iface: string) {
  const topo = (all['/api/topology'] as { topology?: { nodes?: unknown[] } } | undefined)?.topology
  const n = topo?.nodes?.find((x) => (x as { id?: string }).id === node) as
    { traffic?: Record<string, Rate>; flow?: Rate } | undefined
  const r = n?.traffic?.[iface] ?? n?.flow
  return r && r.rx_bps + r.tx_bps > 0 ? { rx: r.rx_bps, tx: r.tx_bps } : { rx: 120_000, tx: 40_000 }
}
