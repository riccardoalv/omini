import { demoRequest, isDemo } from './demo'
import { noteIntegrations } from './features'
import type {
  Alert,
  ApiToken,
  CollectionStatus,
  NewApiToken,
  Destination,
  FlowsResponse,
  InternetRange,
  InternetResponse,
  Notifier,
  NotifierType,
  PresenceEvent,
  TrafficPoint,
  AuthStatus,
  Config,
  Capabilities,
  CollectionInfo,
  Integration,
  IntegrationRun,
  IntegrationType,
  InventoryEntry,
  LogEntry,
  Person,
  PersonDeviceResult,
  MapArea,
  CatalogEntry,
  ChangeKind,
  Backup,
  ChannelPlan,
  ChannelResult,
  ChangeSettings,
  AlertSettings,
  Mute,
  MuteDuration,
  Severity,
  AlertThresholdSettings,
  MapSettings,
  MapSettingsPreview,
  ConfigChange,
  DnsName,
  HostActions,
  FixCandidate,
  FixResult,
  PluginIndexStatus,
  PluginSandboxStatus,
  Network,
  NetworkVlan,
  PluginInfo,
  PluginUpdate,
  PluginUpdateResult,
  Point,
  PortVlans,
  ServicesView,
  VlanPlan,
  TestResult,
  TopologyResponse,
  WebService,
} from './types'

/** Error returned by the API, with the server's message. */
export class ApiError extends Error {
  constructor(
    public readonly status: number,
    message: string,
    /** The answer's body, when it was JSON (what a plan did before it stopped). */
    public readonly data?: unknown,
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

let onUnauthorized: (() => void) | undefined

/** Registers a callback for 401 responses (session expired → back to login). */
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  if (isDemo) {
    const answer = await demoRequest(method, path)
    if (answer.status >= 400) {
      const err = (answer.body as { error?: string } | undefined)?.error
      throw new ApiError(answer.status, err ?? 'error', answer.body)
    }
    return answer.body as T
  }
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (method !== 'GET') {
    headers['X-Omini-Request'] = '1' // required by the server for state-changing requests (CSRF)
  }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  const res = await fetch(path, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 401 && !path.startsWith('/api/auth/')) {
    onUnauthorized?.()
  }
  if (!res.ok) {
    let message = res.statusText
    let data: unknown
    try {
      data = await res.json()
      const err = (data as { error?: unknown } | null)?.error
      if (typeof err === 'string') message = err
    } catch {
      // not JSON
    }
    throw new ApiError(res.status, message, data)
  }
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

/** Integrations are named after their type; the name is not editable. */
export interface IntegrationInput {
  type?: string
  config?: Config
  enabled?: boolean
}

/** After an integration changes, the menu learns which screens to show. */
function afterIntegrationChange<T>(result: T): T {
  void api.integrations().catch(() => undefined)
  return result
}

export const api = {
  authStatus: () => request<AuthStatus>('GET', '/api/auth/status'),
  setup: (username: string, password: string, locale?: string) =>
    request<AuthStatus>('POST', '/api/auth/setup', { username, password, locale }),
  login: (username: string, password: string) =>
    request<AuthStatus>('POST', '/api/auth/login', { username, password }),
  logout: () => request<AuthStatus>('POST', '/api/auth/logout'),
  updateMe: (input: { locale?: string }) => request<AuthStatus>('PATCH', '/api/me', input),
  changePassword: (current: string, next: string) =>
    request<void>('POST', '/api/me/password', { current, new: next }),

  health: () => request<{ status: string; version: string }>('GET', '/api/health'),

  integrationTypes: () => request<IntegrationType[]>('GET', '/api/integration-types'),
  capabilities: () =>
    request<{ capabilities: Capabilities; limited: string[] }>('GET', '/api/capabilities'),
  collection: () => request<CollectionInfo>('GET', '/api/collection'),
  setCollection: (intervalS: number) =>
    request<CollectionInfo>('PUT', '/api/collection', { interval_s: intervalS }),
  integrations: () =>
    request<Integration[]>('GET', '/api/integrations').then((list) => {
      noteIntegrations(list)
      return list
    }),
  createIntegration: (input: IntegrationInput) =>
    request<Integration>('POST', '/api/integrations', input).then(afterIntegrationChange),
  updateIntegration: (id: number, input: IntegrationInput) =>
    request<Integration>('PUT', `/api/integrations/${id}`, input).then(afterIntegrationChange),
  deleteIntegration: (id: number) =>
    request<void>('DELETE', `/api/integrations/${id}`).then(afterIntegrationChange),
  logs: () => request<LogEntry[]>('GET', '/api/logs'),
  integrationRuns: (id: number) => request<IntegrationRun[]>('GET', `/api/integrations/${id}/runs`),
  notifierTypes: () => request<NotifierType[]>('GET', '/api/notifier-types'),
  notifiers: () => request<Notifier[]>('GET', '/api/notifiers'),
  notifierSettings: () => request<{ public_url: string }>('GET', '/api/notifier-settings'),
  setNotifierSettings: (input: { public_url: string }) =>
    request<{ public_url: string }>('PUT', '/api/notifier-settings', input),
  createNotifier: (input: Partial<Omit<Notifier, 'id'>>) =>
    request<Notifier>('POST', '/api/notifiers', input),
  updateNotifier: (id: number, input: Partial<Omit<Notifier, 'id' | 'type'>>) =>
    request<Notifier>('PUT', `/api/notifiers/${id}`, input),
  deleteNotifier: (id: number) => request<void>('DELETE', `/api/notifiers/${id}`),
  apiTokens: () => request<ApiToken[]>('GET', '/api/tokens'),
  createApiToken: (name: string) => request<NewApiToken>('POST', '/api/tokens', { name }),
  deleteApiToken: (id: number) => request<void>('DELETE', `/api/tokens/${id}`),
  testNotifier: (input: { id?: number; type?: string; config?: Config }) =>
    request<{ ok: boolean; error?: string }>('POST', '/api/notifiers/test', input),
  testIntegration: (input: { id?: number; type?: string; config: Config }) =>
    request<TestResult>('POST', '/api/integrations/test', input),

  topology: () => request<TopologyResponse>('GET', '/api/topology'),
  refresh: () => request<{ status: string }>('POST', '/api/refresh'),
  /** Points an integration at the address its device answers at now, and collects it again. */
  moveIntegration: (id: number, to: string) =>
    request<{ integration: Integration; status?: CollectionStatus }>(
      'POST',
      `/api/integrations/${id}/move`,
      { to },
    ).then(afterIntegrationChange),
  runRound: () => request<{ status: string }>('POST', '/api/collection/run'),
  saveLayout: (positions: Record<string, Point>) =>
    request<void>('PUT', '/api/layout', { positions }),
  resetLayout: () => request<void>('DELETE', '/api/layout'),
  createArea: (area: Omit<MapArea, 'id'>) => request<MapArea>('POST', '/api/areas', area),
  updateArea: (id: number, patch: Partial<Omit<MapArea, 'id' | 'direction'>>) =>
    request<MapArea>('PATCH', `/api/areas/${id}`, patch),
  deleteArea: (id: number) => request<void>('DELETE', `/api/areas/${id}`),

  inventory: () => request<InventoryEntry[]>('GET', '/api/inventory'),
  updateInventory: (
    id: string,
    input: {
      alias?: string
      hidden?: boolean
      device_type?: string
      icon?: string
      note?: string
      owner_id?: number | null
    },
  ) => request<InventoryEntry>('PATCH', `/api/inventory/${encodeURIComponent(id)}`, input),
  deleteInventory: (ids: string[]) => request<void>('POST', '/api/inventory/delete', { ids }),

  people: () => request<Person[]>('GET', '/api/people'),
  createPerson: (input: { name: string; color?: string }) =>
    request<Person>('POST', '/api/people', input),
  updatePerson: (id: number, input: { name?: string; color?: string }) =>
    request<Person>('PATCH', `/api/people/${id}`, input),
  deletePerson: (id: number) => request<void>('DELETE', `/api/people/${id}`),
  /** Pauses (or resumes) the internet of every device of the person that can be. */
  pausePerson: (id: number) => request<PersonDeviceResult[]>('POST', `/api/people/${id}/pause`),
  resumePerson: (id: number) => request<PersonDeviceResult[]>('POST', `/api/people/${id}/resume`),

  setPortLabel: (nodeId: string, port: string, label: string) =>
    request<void>(
      'PUT',
      `/api/nodes/${encodeURIComponent(nodeId)}/ports/${encodeURIComponent(port)}`,
      { label },
    ),
  /** Scans one device with the nmap integration (takes up to a minute). */
  scanNode: (nodeId: string) =>
    request<{ ip: string; open_ports?: number[]; os?: string; banners?: string[] }>(
      'POST',
      `/api/nodes/${encodeURIComponent(nodeId)}/scan`,
    ),
  /** Applies a change; a destructive one fails with 409 (see DestructiveError). */
  applyChange: (
    nodeId: string,
    change: { kind: ChangeKind; port?: string; value: unknown; confirm?: boolean },
  ) => request<ConfigChange>('POST', `/api/nodes/${encodeURIComponent(nodeId)}/changes`, change),
  configChanges: (nodeId: string) =>
    request<ConfigChange[]>('GET', `/api/nodes/${encodeURIComponent(nodeId)}/changes`),
  changeSettings: () => request<ChangeSettings>('GET', '/api/change-settings'),
  setChangeSettings: (input: Partial<ChangeSettings>) =>
    request<ChangeSettings>('PUT', '/api/change-settings', input),
  alertThresholds: () => request<AlertThresholdSettings>('GET', '/api/alert-thresholds'),
  setAlertThresholds: (input: Partial<AlertSettings>) =>
    request<AlertThresholdSettings>('PUT', '/api/alert-thresholds', input),
  mapSettings: () => request<MapSettings>('GET', '/api/map-settings'),
  setMapSettings: (input: Partial<MapSettings>) =>
    request<MapSettings>('PUT', '/api/map-settings', input),
  /** What setMapSettings(input) would leave set and forget, saving nothing. */
  previewMapSettings: (input: Partial<MapSettings>) =>
    request<MapSettingsPreview>('PUT', '/api/map-settings?dry_run=1', input),
  /** What the device's panel can do: wake it, pause its internet. */
  hostActions: (nodeId: string) =>
    request<HostActions>('GET', `/api/nodes/${encodeURIComponent(nodeId)}/actions`),
  wake: (nodeId: string) =>
    request<ConfigChange>('POST', `/api/nodes/${encodeURIComponent(nodeId)}/wake`),
  pause: (nodeId: string) =>
    request<ConfigChange>('PUT', `/api/nodes/${encodeURIComponent(nodeId)}/pause`),
  resume: (nodeId: string) =>
    request<ConfigChange>('DELETE', `/api/nodes/${encodeURIComponent(nodeId)}/pause`),
  /** A device's configuration versions, newest first. */
  backups: (nodeId: string) =>
    request<Backup[]>('GET', `/api/nodes/${encodeURIComponent(nodeId)}/backups`),
  backup: (id: number) => request<Backup & { content: string }>('GET', `/api/backups/${id}`),
  /** A device's local DNS name. */
  dnsName: (nodeId: string) =>
    request<DnsName>('GET', `/api/nodes/${encodeURIComponent(nodeId)}/dns-name`),
  /** Sets it: a label, '' for the device's own, '-' for none. */
  setDnsName: (nodeId: string, name: string) =>
    request<DnsName>('PUT', `/api/nodes/${encodeURIComponent(nodeId)}/dns-name`, { name }),
  webServices: (nodeId: string) =>
    request<WebService[]>('GET', `/api/nodes/${encodeURIComponent(nodeId)}/web`),

  plugins: () => request<PluginInfo[]>('GET', '/api/plugins'),
  pluginCatalog: () => request<CatalogEntry[]>('GET', '/api/plugins/catalog'),
  pluginIndex: () => request<PluginIndexStatus>('GET', '/api/plugins/index'),
  pluginSandbox: () => request<PluginSandboxStatus>('GET', '/api/plugins/sandbox'),
  refreshPluginIndex: () => request<PluginIndexStatus>('POST', '/api/plugins/index/refresh'),
  /** unreviewed confirms a version of a store plugin other than the
   * reviewed one (else the server answers 409, code "unreviewed"). */
  installPlugin: (url: string, version?: string, unreviewed = false) =>
    request<PluginInfo>('POST', '/api/plugins', { url, version, unreviewed }),
  removePlugin: (id: string) => request<void>('DELETE', `/api/plugins/${encodeURIComponent(id)}`),
  /** Installed plugins with a newer release (GitHub is asked at most once an hour). */
  pluginUpdates: (refresh = false) =>
    request<PluginUpdate[]>('GET', `/api/plugins/updates${refresh ? '?refresh=1' : ''}`),
  /** Updates every plugin with a newer release, one by one. */
  updateAllPlugins: () => request<PluginUpdateResult[]>('POST', '/api/plugins/update-all'),

  alerts: (resolvedHours?: number) =>
    request<Alert[]>(
      'GET',
      `/api/alerts${resolvedHours ? `?resolved_hours=${resolvedHours}` : ''}`,
    ),
  dismissAlert: (id: number, dismissed: boolean) =>
    request<void>('POST', `/api/alerts/${id}/dismiss`, { dismissed }),
  /** Devices whose alerts are muted now. */
  mutes: () => request<Mute[]>('GET', '/api/mutes'),
  /** Mutes every alert of a node for a while. */
  muteNode: (nodeId: string, duration: MuteDuration) =>
    request<Mute>('PUT', `/api/nodes/${encodeURIComponent(nodeId)}/mute`, { duration }),
  unmuteNode: (nodeId: string) =>
    request<void>('DELETE', `/api/nodes/${encodeURIComponent(nodeId)}/mute`),
  /** Dismisses every open alert (of one severity, when given) in one call. */
  dismissAlerts: (severity?: Severity) =>
    request<{ dismissed: number }>('POST', '/api/alerts/dismiss', severity ? { severity } : {}),
  presence: (q: { node?: string; before?: number; limit?: number; first?: boolean } = {}) => {
    const params = new URLSearchParams()
    if (q.node) params.set('node', q.node)
    if (q.before) params.set('before', String(q.before))
    if (q.limit) params.set('limit', String(q.limit))
    if (q.first) params.set('first', '1')
    const qs = params.toString()
    return request<PresenceEvent[]>('GET', `/api/presence${qs ? `?${qs}` : ''}`)
  },
  /** The "DNS and DHCP" screen: the scan's checks, pools and leases. */
  services: () => request<ServicesView>('GET', '/api/dns-dhcp'),

  /** The network's VLANs (imported from the devices the first time). */
  vlans: () => request<NetworkVlan[]>('GET', '/api/vlans'),
  /** A network goes to the router first; a destructive one (Omini's) fails with 409 until confirmed. */
  createVlan: (v: {
    id: number
    name: string
    color?: string
    subnet?: string
    network?: Network
    confirm?: boolean
  }) => request<{ vlan: NetworkVlan; changes: ConfigChange[] }>('POST', '/api/vlans', v),
  updateVlan: (
    id: number,
    patch: { name?: string; color?: string; subnet?: string; network?: Network; confirm?: boolean },
  ) => request<{ vlan: NetworkVlan; changes: ConfigChange[] }>('PATCH', `/api/vlans/${id}`, patch),
  deleteVlan: (id: number, confirm = false) =>
    request<{ changes: ConfigChange[] }>(
      'DELETE',
      `/api/vlans/${id}${confirm ? '?confirm=1' : ''}`,
    ),
  /** Creates or changes a Wi-Fi network on every access point Omini manages (the password is not kept). */
  setWifi: (w: {
    ssid: string
    previous?: string
    vlan?: number
    password?: string
    enabled?: boolean
  }) => request<{ changes: ConfigChange[] }>('PUT', '/api/wifi', w),
  deleteWifi: (ssid: string) =>
    request<{ changes: ConfigChange[] }>('DELETE', `/api/wifi/${encodeURIComponent(ssid)}`),
  /** What settles the access points' 2.4 GHz channel conflict (and whether this browser is on one). */
  wifiChannelPlan: () => request<ChannelPlan>('GET', '/api/wifi/channels'),
  /** Applies it one access point at a time; a refusal throws an ApiError whose data has the results. */
  applyWifiChannels: (confirm = false) =>
    request<{ results: ChannelResult[] }>('POST', '/api/wifi/channels', { confirm }),
  /** Fixes a device's address on the router whose network holds it (a DHCP reservation). */
  reserve: (nodeId: string, ip: string) =>
    request<ConfigChange>('PUT', `/api/nodes/${encodeURIComponent(nodeId)}/reservation`, { ip }),
  unreserve: (nodeId: string) =>
    request<ConfigChange>('DELETE', `/api/nodes/${encodeURIComponent(nodeId)}/reservation`),
  /** Devices on DHCP without a reservation, with the address each would keep. */
  fixCandidates: () => request<FixCandidate[]>('GET', '/api/fix-ip'),
  /** Fixes many addresses at once; each device has its own result. */
  fixMany: (items: { node_id: string; ip: string }[]) =>
    request<FixResult[]>('POST', '/api/fix-ip', { items }),
  /** What putting a port in VLANs changes on every device on the way to the router. */
  planVlans: (nodeId: string, port: string, value: PortVlans) =>
    request<VlanPlan>('POST', `/api/nodes/${encodeURIComponent(nodeId)}/vlan-plan`, {
      port,
      value,
    }),
  applyVlans: (nodeId: string, port: string, value: PortVlans, confirm = false) =>
    request<{ changes: ConfigChange[] }>('POST', `/api/nodes/${encodeURIComponent(nodeId)}/vlans`, {
      port,
      value,
      confirm,
    }),
  flows: (q: { minutes?: number; node?: string; limit?: number } = {}) => {
    const params = new URLSearchParams()
    if (q.minutes) params.set('minutes', String(q.minutes))
    if (q.node) params.set('node', q.node)
    if (q.limit) params.set('limit', String(q.limit))
    const qs = params.toString()
    return request<FlowsResponse>('GET', `/api/flows${qs ? `?${qs}` : ''}`)
  },
  internet: (range: InternetRange) =>
    request<InternetResponse>('GET', `/api/internet?range=${range}`),
  destinations: (nodeId: string, hours = 24) =>
    request<{ destinations: Destination[]; hours: number }>(
      'GET',
      `/api/nodes/${encodeURIComponent(nodeId)}/destinations?hours=${hours}`,
    ),
  history: (node: string, iface: string, hours = 24) =>
    request<TrafficPoint[]>(
      'GET',
      `/api/history?${new URLSearchParams({ node, iface, hours: String(hours) })}`,
    ),
}
