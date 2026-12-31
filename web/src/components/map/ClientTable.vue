<script setup lang="ts">
import { Handle, Position } from '@vue-flow/core'
import { AlertTriangle, ChevronDown } from 'lucide-vue-next'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import DeviceIcon from '@/components/DeviceIcon.vue'
import { formatSpeed } from '@/lib/format'
import type { ClientGroup } from '@/lib/graph'
import { appPort, displayName } from '@/lib/names'
import { TABLE } from '@/lib/sizes'
import type { Severity, TopoNode } from '@/lib/types'

export interface TableData {
  group: ClientGroup
  direction?: 'RIGHT' | 'DOWN'
  /** The most severe open alert of each client in it. */
  alerts: Map<string, Severity>
}

const props = defineProps<{ data: TableData; selectedId?: string }>()
const emit = defineEmits<{ pick: [id: string]; fold: [] }>()
const { t } = useI18n()

const horizontal = computed(() => props.data.direction !== 'DOWN')
const bands: Record<string, string> = { '2.4ghz': '2.4 GHz', '5ghz': '5 GHz', '6ghz': '6 GHz' }

/** Where a client is attached: its port on the parent, or its Wi-Fi band and signal. */
function where(c: TopoNode): { text: string; weak?: boolean } | undefined {
  const link = props.data.group.links?.[c.id]
  if (c.kind === 'app') {
    const port = appPort(c)
    return port ? { text: port } : undefined
  }
  if (link?.kind === 'wifi' || c.band) {
    const parts = [c.band ? bands[c.band] : '', c.signal_dbm ? `${c.signal_dbm} dBm` : '']
    const text = parts.filter(Boolean).join(' · ')
    return text ? { text, weak: (c.signal_dbm ?? 0) < -75 } : undefined
  }
  const parts = [link?.source_port ?? '', formatSpeed(link?.speed_mbps)]
  const text = parts.filter(Boolean).join(' · ')
  return text ? { text } : undefined
}

function row(c: TopoNode) {
  return {
    node: c,
    name: displayName(c, t),
    sub: c.ip && displayName(c, t) !== c.ip ? c.ip : '',
    where: where(c),
    alert: props.data.alerts.get(c.id),
  }
}

/** The rows, under a heading per kind in a split table. */
const sections = computed(() =>
  (props.data.group.sections ?? [{ kind: '', clients: props.data.group.clients }]).map((s) => ({
    kind: s.kind,
    rows: s.clients.map(row),
  })),
)
</script>

<template>
  <div
    class="client-table"
    :style="{
      '--row': `${TABLE.row}px`,
      '--title': `${TABLE.title}px`,
      '--section': `${TABLE.section}px`,
    }"
    data-test="client-table"
  >
    <Handle type="target" :position="horizontal ? Position.Left : Position.Top" class="handle" />
    <header>
      <button
        class="fold"
        :title="t('map.tables.fold')"
        data-test="table-fold"
        @click.stop="emit('fold')"
      >
        <ChevronDown :size="14" />
      </button>
      <span class="title">{{ t(`map.tables.${data.group.table}`) }}</span>
      <span class="count" :title="t('map.groupOnline', { n: data.group.online })">{{
        data.group.clients.length
      }}</span>
    </header>
    <ul>
      <template v-for="s in sections" :key="s.kind">
        <li v-if="s.kind" class="section" data-test="table-section">
          <span>{{ t(`map.tables.sections.${s.kind}`) }}</span>
          <span class="section-count">{{ s.rows.length }}</span>
        </li>
        <li
          v-for="r in s.rows"
          :key="r.node.id"
          :class="{ offline: !r.node.online, selected: r.node.id === selectedId }"
          :title="r.name"
          data-test="table-row"
          @click.stop="emit('pick', r.node.id)"
        >
          <span class="icon"><DeviceIcon :device="r.node" :size="15" /></span>
          <span class="text">
            <strong>{{ r.name }}</strong>
            <span v-if="r.sub" class="sub">{{ r.sub }}</span>
          </span>
          <AlertTriangle
            v-if="r.alert && r.alert !== 'info'"
            :size="13"
            class="alert"
            :class="r.alert"
            :title="t(`insights.severity.${r.alert}`)"
          />
          <span v-if="r.where" class="where" :class="{ weak: r.where.weak }">{{
            r.where.text
          }}</span>
        </li>
      </template>
    </ul>
  </div>
</template>

<style scoped>
.client-table {
  height: 100%;
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius);
  background: color-mix(in srgb, var(--bg-elevated) 70%, var(--bg));
  color: var(--text);
  cursor: pointer;
  overflow: hidden;
}
header {
  display: flex;
  align-items: center;
  gap: 6px;
  height: var(--title);
  padding: 0 10px 0 6px;
  font-size: 12.5px;
  font-weight: 600;
}
.fold {
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}
.fold:hover {
  background: var(--surface-hover);
  color: var(--text);
}
li.section {
  justify-content: space-between;
  height: var(--section);
  margin: 0;
  padding: 0 8px 0 6px;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.03em;
  text-transform: uppercase;
  cursor: default;
}
li.section:hover {
  border-color: transparent;
}
.section-count {
  font-weight: 500;
}
.title {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.count {
  min-width: 20px;
  padding: 0 6px;
  border-radius: 999px;
  background: var(--surface-hover);
  color: var(--text-muted);
  font-size: 11px;
  line-height: 18px;
  text-align: center;
}
ul {
  margin: 0;
  padding: 0 6px;
  list-style: none;
}
li {
  display: flex;
  align-items: center;
  gap: 8px;
  height: calc(var(--row) - 4px);
  margin-bottom: 4px;
  padding: 0 8px 0 4px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--bg-elevated);
}
li:hover {
  border-color: var(--border-strong);
}
li.selected {
  border-color: var(--accent);
  box-shadow: 0 0 0 2px var(--accent-soft);
}
li.offline {
  opacity: 0.5;
}
.icon {
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  flex: none;
  border-radius: 50%;
  background: var(--surface-hover);
  color: var(--text-muted);
}
.text {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
  line-height: 1.15;
}
strong {
  overflow: hidden;
  font-size: 12px;
  font-weight: 500;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.sub {
  overflow: hidden;
  color: var(--text-muted);
  font-size: 10.5px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.where {
  flex: none;
  max-width: 96px;
  overflow: hidden;
  padding: 1px 6px;
  border: 1px solid var(--border);
  border-radius: 6px;
  color: var(--text-muted);
  font-family: var(--mono);
  font-size: 10.5px;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.where.weak {
  border-color: color-mix(in srgb, var(--warn) 50%, var(--border));
  color: var(--warn);
}
.alert {
  flex: none;
}
.alert.critical {
  color: var(--danger);
}
.alert.warning {
  color: var(--warn);
}
.handle {
  opacity: 0;
  pointer-events: none;
}
</style>
