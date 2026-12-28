import { reactive } from 'vue'

import { api } from './api'
import type { Mute, MuteDuration } from './types'

type T = (key: string, params?: Record<string, unknown>) => string

/** How long a device can be muted for, shortest first. */
export const MUTE_DURATIONS: MuteDuration[] = ['1h', '8h', '24h', '7d', 'forever']

/** The devices whose alerts are muted now, shared by the map, the panel and Settings. */
export const mutesState = reactive<{ list: Mute[] }>({ list: [] })

/** The node's mute, when it holds now (one that ended is no mute). */
export function muteOf(id: string | undefined, now = Date.now()): Mute | undefined {
  if (!id) return undefined
  return mutesState.list.find(
    (m) => m.node_id === id && (!m.until || new Date(m.until).getTime() > now),
  )
}

/** "Muted until <time>", or "Muted" for a mute with no end. */
export function muteText(m: Mute, t: T, locale: string): string {
  if (!m.until) return t('mute.forever')
  const d = new Date(m.until)
  const sameDay = d.toDateString() === new Date().toDateString()
  const when = new Intl.DateTimeFormat(
    locale,
    sameDay
      ? { hour: '2-digit', minute: '2-digit' }
      : { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' },
  ).format(d)
  return t('mute.until', { when })
}

export async function refreshMutes(): Promise<void> {
  try {
    mutesState.list = await api.mutes()
  } catch {
    // shown again on the next refresh
  }
}

/** Mutes a node's alerts; the list is updated at once. */
export async function muteNode(id: string, duration: MuteDuration): Promise<void> {
  const m = await api.muteNode(id, duration)
  mutesState.list = [...mutesState.list.filter((x) => x.node_id !== id), m]
}

/** Unmutes a node; the list is updated at once. */
export async function unmuteNode(id: string): Promise<void> {
  await api.unmuteNode(id)
  mutesState.list = mutesState.list.filter((x) => x.node_id !== id)
}
