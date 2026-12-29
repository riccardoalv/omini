<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import { api } from '@/lib/api'
import { formatAgo, formatDateTime } from '@/lib/format'
import type { IntegrationRun } from '@/lib/types'

// The integration's last runs and, for each, what it logged: where to look
// when a collection fails. `stamp` changes after each collection and reloads.
const props = defineProps<{ integrationId: number; stamp?: string }>()
const { t, te, locale } = useI18n()

const runs = ref<IntegrationRun[]>([])
const loaded = ref(false)
const open = ref<number | null>(null)
const all = ref(false)
const copied = ref<number | null>(null)

watch(
  () => [props.integrationId, props.stamp],
  async () => {
    try {
      runs.value = await api.integrationRuns(props.integrationId)
    } catch {
      // the history is informative only
    } finally {
      loaded.value = true
    }
  },
  { immediate: true },
)

const shown = computed(() => (all.value ? runs.value : runs.value.slice(0, 10)))

function outcome(r: IntegrationRun): string {
  if (r.ok) return t('integrations.runs.devices', { n: r.devices }, r.devices)
  // A kind of failure has a short label; an error the integration reported
  // itself ("the controller refused the API key") is its own best summary.
  const key = `integrations.runs.failure.${r.failure}`
  if (r.failure && te(key)) return t(key)
  return r.error?.split('\n')[0] || t('integrations.runs.failed')
}

function toggle(id: number) {
  open.value = open.value === id ? null : id
}

async function copy(r: IntegrationRun) {
  const text = [
    `${formatDateTime(r.started_at, 'en')} ${r.action} ${r.ok ? 'ok' : 'failed'}${r.failure ? ` (${r.failure})` : ''}`,
    r.error ?? '',
    r.log ?? '',
  ]
    .filter(Boolean)
    .join('\n\n')
  try {
    await navigator.clipboard.writeText(text)
    copied.value = r.id
  } catch {
    // no clipboard (plain HTTP): the text can still be selected
  }
}
</script>

<template>
  <section class="runs" data-test="runs">
    <h3>{{ t('integrations.runs.title') }}</h3>
    <p v-if="loaded && runs.length === 0" class="muted">{{ t('integrations.runs.empty') }}</p>
    <ul v-else>
      <li v-for="r in shown" :key="r.id" :class="{ failed: !r.ok }">
        <button
          type="button"
          class="row"
          :aria-expanded="open === r.id"
          :data-test="`run-${r.id}`"
          @click="toggle(r.id)"
        >
          <span class="dot" :class="r.ok ? 'ok' : 'err'" aria-hidden="true" />
          <span class="when" :title="formatDateTime(r.started_at, locale)">
            {{ formatAgo(r.started_at, locale) }}
          </span>
          <span v-if="r.action !== 'collect'" class="badge">
            {{ t(`integrations.runs.action.${r.action}`) }}
          </span>
          <span class="outcome">{{ outcome(r) }}</span>
          <span class="took muted">{{ (r.duration_ms / 1000).toFixed(1) }} s</span>
        </button>
        <div v-if="open === r.id" class="detail" data-test="run-detail">
          <p v-if="r.error" class="error">{{ r.error }}</p>
          <pre v-if="r.log" class="log">{{ r.log }}</pre>
          <p v-else class="muted">{{ t('integrations.runs.noLog') }}</p>
          <button v-if="r.error || r.log" type="button" class="btn small" @click="copy(r)">
            {{ copied === r.id ? t('integrations.runs.copied') : t('integrations.runs.copy') }}
          </button>
        </div>
      </li>
    </ul>
    <button
      v-if="!all && runs.length > shown.length"
      type="button"
      class="btn small"
      data-test="runs-all"
      @click="all = true"
    >
      {{ t('integrations.runs.showAll', { n: runs.length }) }}
    </button>
  </section>
</template>

<style scoped>
h3 {
  margin: 0 0 8px;
  font-size: 13px;
  color: var(--text-muted);
  text-transform: uppercase;
  letter-spacing: 0.03em;
}
ul {
  list-style: none;
  margin: 0 0 8px;
  padding: 0;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
}
li + li {
  border-top: 1px solid var(--border);
}
.row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 7px 10px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}
.row:hover {
  background: var(--surface-hover);
}
.dot {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
}
.dot.ok {
  background: var(--ok);
}
.dot.err {
  background: var(--danger);
}
.when {
  min-width: 7em;
}
.outcome {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.failed .outcome {
  color: var(--danger);
}
.detail {
  padding: 4px 10px 10px 28px;
}
.error {
  margin: 0 0 8px;
  color: var(--danger);
  font-family: var(--mono);
  font-size: 12px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.log {
  margin: 0 0 8px;
  max-height: 320px;
  overflow: auto;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: var(--bg-sunken);
  font-family: var(--mono);
  font-size: 12px;
  line-height: 1.45;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
