<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { bandwidth } from '@/lib/alerts'
import { api, ApiError } from '@/lib/api'
import type { AlertSettings, AlertThresholds } from '@/lib/types'

/**
 * Settings → Alerts, thresholds: when the interface error, weak Wi-Fi, disk,
 * CPU, temperature and slow uplink alerts open. Saved for every user; the
 * rules use them from the next round. The alert types turned off are another
 * section's (AlertTypesSection): never sent from here.
 */
const { t } = useI18n()

type Key = keyof AlertThresholds

/** One row: a single value, or a warning and a critical level. */
interface Row {
  id: string
  keys: [Key] | [Key, Key]
  unit: string
  min: number
  max: number
  step?: number
}

const ROWS: Row[] = [
  { id: 'wiredErrors', keys: ['wired_errors_per_min'], unit: 'perMin', min: 0, max: 100000 },
  { id: 'wifiErrors', keys: ['wifi_errors_per_min'], unit: 'perMin', min: 0, max: 100000 },
  { id: 'weakSignal', keys: ['weak_signal_dbm'], unit: 'dbm', min: -95, max: -50, step: 1 },
  { id: 'disk', keys: ['disk_warn_pct', 'disk_crit_pct'], unit: 'pct', min: 1, max: 100 },
  { id: 'cpu', keys: ['cpu_warn_pct', 'cpu_crit_pct'], unit: 'pct', min: 1, max: 100 },
  {
    id: 'cpuTemp',
    keys: ['cpu_temp_warn_c', 'cpu_temp_crit_c'],
    unit: 'celsius',
    min: 30,
    max: 120,
  },
]
const UPLINK_CHOICES = [100, 1000, 2500, 10000]

const values = ref<AlertThresholds | null>(null)
const defaults = ref<AlertThresholds | null>(null)
const draft = ref<AlertThresholds | null>(null)
const error = ref('')
const saved = ref(false)
const busy = ref(false)

const changed = computed(
  () => !!draft.value && JSON.stringify(draft.value) !== JSON.stringify(values.value),
)
const isDefault = computed(
  () => !!draft.value && JSON.stringify(draft.value) === JSON.stringify(defaults.value),
)

function defaultsHint(row: Row): string {
  const d = defaults.value
  if (!d) return ''
  const v = row.keys.map((k) => d[k]).join(' / ')
  return t('settings.thresholds.default', {
    value: v,
    unit: t(`settings.thresholds.units.${row.unit}`),
  })
}

/** A row's name, as the user reads it. */
function label(row: Row): string {
  return t(`settings.thresholds.${row.id}`)
}

/** What is wrong with the values, in the user's language ('' when nothing). */
function problem(v: AlertThresholds): string {
  for (const row of ROWS) {
    for (const k of row.keys) {
      const n = v[k]
      if (typeof n !== 'number' || !Number.isFinite(n) || n < row.min || n > row.max)
        return t('settings.thresholds.errors.range', {
          setting: label(row),
          min: row.min,
          max: row.max,
        })
      if (row.step === 1 && !Number.isInteger(n))
        return t('settings.thresholds.errors.integer', { setting: label(row) })
    }
    if (row.keys.length === 2 && v[row.keys[0]] >= v[row.keys[1]])
      return t('settings.thresholds.errors.order', { setting: label(row) })
  }
  return ''
}

/** The server's refusal, worded from its field and code (never its English message). */
function refusal(e: unknown): string {
  if (!(e instanceof ApiError) || e.status !== 400) return t('common.error')
  const d = (e.data ?? {}) as { field?: string; code?: string }
  const row = ROWS.find((r) => (r.keys as string[]).includes(d.field ?? ''))
  if (row && d.code === 'range')
    return t('settings.thresholds.errors.range', {
      setting: label(row),
      min: row.min,
      max: row.max,
    })
  if (row && d.code === 'type' && row.step === 1)
    return t('settings.thresholds.errors.integer', { setting: label(row) })
  if (row && d.code === 'order')
    return t('settings.thresholds.errors.order', { setting: label(row) })
  return t('settings.thresholds.errors.invalid')
}

/** The thresholds alone, without the alert types turned off. */
function numbers(v: AlertSettings): AlertThresholds {
  const out: Partial<AlertSettings> = { ...v }
  delete out.disabled_rules
  return out as AlertThresholds
}

async function load() {
  try {
    const r = await api.alertThresholds()
    values.value = numbers(r.values)
    defaults.value = numbers(r.defaults)
    draft.value = numbers(r.values)
  } catch {
    error.value = t('common.error')
  }
}

async function save(input: AlertThresholds) {
  error.value = problem(input)
  saved.value = false
  if (error.value) return
  busy.value = true
  try {
    const r = await api.setAlertThresholds(input)
    values.value = numbers(r.values)
    defaults.value = numbers(r.defaults)
    draft.value = numbers(r.values)
    saved.value = true
  } catch (e) {
    error.value = refusal(e)
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<template>
  <form
    v-if="draft"
    class="rows card"
    data-test="alert-thresholds"
    @submit.prevent="save({ ...draft })"
  >
    <div v-for="row in ROWS" :key="row.id" class="row">
      <div class="row-text">
        <label :for="`th-${row.keys[0]}`">{{ t(`settings.thresholds.${row.id}`) }}</label>
        <small class="muted">{{ t(`settings.thresholds.${row.id}Hint`) }}</small>
        <small class="muted">{{ defaultsHint(row) }}</small>
      </div>
      <div class="values">
        <template v-for="(k, i) in row.keys" :key="k">
          <span v-if="row.keys.length === 2" class="level">{{
            t(i === 0 ? 'settings.thresholds.warning' : 'settings.thresholds.critical')
          }}</span>
          <input
            :id="`th-${k}`"
            v-model.number="draft[k]"
            class="input short"
            type="number"
            :min="row.min"
            :max="row.max"
            :step="row.step ?? 'any'"
            required
            :aria-label="`${t(`settings.thresholds.${row.id}`)} ${row.keys.length === 2 ? t(i === 0 ? 'settings.thresholds.warning' : 'settings.thresholds.critical') : ''}`"
            :data-test="`th-${k}`"
          />
        </template>
        <span class="unit muted">{{ t(`settings.thresholds.units.${row.unit}`) }}</span>
      </div>
    </div>
    <div class="row">
      <div class="row-text">
        <label for="th-slow_uplink_mbps">{{ t('settings.thresholds.slowUplink') }}</label>
        <small class="muted">{{ t('settings.thresholds.slowUplinkHint') }}</small>
      </div>
      <select
        id="th-slow_uplink_mbps"
        v-model.number="draft.slow_uplink_mbps"
        class="select"
        data-test="th-slow_uplink_mbps"
      >
        <option v-for="m in UPLINK_CHOICES" :key="m" :value="m">{{ bandwidth(m) }}</option>
      </select>
    </div>
    <div class="row actions">
      <small class="muted">{{ t('settings.thresholds.applies') }}</small>
      <small v-if="saved && !changed" class="ok" data-test="thresholds-saved">{{
        t('settings.thresholds.saved')
      }}</small>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <div class="buttons">
        <button
          class="btn"
          type="button"
          data-test="thresholds-reset"
          :disabled="busy || isDefault"
          @click="defaults && save({ ...defaults })"
        >
          {{ t('settings.thresholds.reset') }}
        </button>
        <button
          class="btn primary"
          type="submit"
          data-test="thresholds-save"
          :disabled="busy || !changed"
        >
          {{ t('common.save') }}
        </button>
      </div>
    </div>
  </form>
  <p v-else-if="error" class="error" role="alert">{{ error }}</p>
</template>

<style scoped>
.rows {
  display: grid;
}
.row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 16px 20px;
}
.row + .row {
  border-top: 1px solid var(--border);
}
.row-text {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.row-text label {
  font-weight: 600;
}
.values {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
}
.level {
  font-size: 12px;
}
.short {
  width: 100px;
}
.unit {
  min-width: 4.5em;
}
.select {
  width: 240px;
  flex: none;
}
.actions {
  flex-wrap: wrap;
}
.buttons {
  display: flex;
  gap: 8px;
  margin-left: auto;
}
.ok {
  color: var(--ok);
}
.error {
  margin: 0;
  color: var(--danger);
}
@media (max-width: 860px) {
  .row {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
  }
  .values {
    flex-wrap: wrap;
  }
  .select {
    width: 100%;
  }
}
</style>
