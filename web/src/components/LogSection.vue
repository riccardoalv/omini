<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { api } from '@/lib/api'
import type { LogEntry } from '@/lib/types'

// Omini's own log: the last lines kept in memory since it started, newest
// first, refreshed while the section is open.
const { t, locale } = useI18n()

const entries = ref<LogEntry[]>([])
const loaded = ref(false)
const failed = ref(false)
const level = ref<'DEBUG' | 'INFO' | 'WARN' | 'ERROR'>('INFO')
const component = ref('')
const search = ref('')
const copied = ref(false)

const rank: Record<string, number> = { DEBUG: 0, INFO: 1, WARN: 2, ERROR: 3 }

async function load() {
  try {
    entries.value = await api.logs()
    failed.value = false
  } catch {
    failed.value = true
  } finally {
    loaded.value = true
  }
}

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void load()
  timer = setInterval(() => void load(), 5000)
})
onUnmounted(() => clearInterval(timer))

const components = computed(() =>
  [...new Set(entries.value.map((e) => e.component).filter(Boolean))].sort(),
)

const line = (e: LogEntry) =>
  [e.message, ...(e.attrs ?? []).map((a) => `${a.key}=${a.value}`)].join(' ')

const shown = computed(() => {
  const min = rank[level.value] ?? 1
  const q = search.value.trim().toLowerCase()
  return entries.value.filter(
    (e) =>
      (rank[e.level] ?? 1) >= min &&
      (!component.value || e.component === component.value) &&
      (!q || line(e).toLowerCase().includes(q)),
  )
})

const time = (iso: string) =>
  new Intl.DateTimeFormat(locale.value, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  }).format(new Date(iso))

async function copy() {
  const text = shown.value.map((e) => `${e.time} ${e.level} ${e.component} ${line(e)}`).join('\n')
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
    setTimeout(() => (copied.value = false), 2000)
  } catch {
    // no clipboard (plain HTTP): the lines can still be selected
  }
}
</script>

<template>
  <div class="log-section">
    <p class="muted hint">{{ t('settings.log.kept') }}</p>
    <div class="filters">
      <select
        v-model="level"
        class="select"
        :aria-label="t('settings.log.level')"
        data-test="level"
      >
        <option value="ERROR">{{ t('settings.log.levels.error') }}</option>
        <option value="WARN">{{ t('settings.log.levels.warn') }}</option>
        <option value="INFO">{{ t('settings.log.levels.info') }}</option>
        <option value="DEBUG">{{ t('settings.log.levels.debug') }}</option>
      </select>
      <select
        v-model="component"
        class="select"
        :aria-label="t('settings.log.component')"
        data-test="component"
      >
        <option value="">{{ t('settings.log.allComponents') }}</option>
        <option v-for="c in components" :key="c" :value="c">{{ c }}</option>
      </select>
      <input
        v-model="search"
        class="input"
        type="search"
        :placeholder="t('settings.log.search')"
        :aria-label="t('settings.log.search')"
        data-test="search"
      />
      <button type="button" class="btn" :disabled="shown.length === 0" @click="copy">
        {{ copied ? t('settings.log.copied') : t('settings.log.copy') }}
      </button>
    </div>

    <p v-if="failed" class="alert error">{{ t('common.error') }}</p>
    <p v-else-if="loaded && entries.length === 0" class="muted">{{ t('settings.log.empty') }}</p>
    <p v-else-if="loaded && shown.length === 0" class="muted">{{ t('settings.log.noMatch') }}</p>
    <ol v-else class="lines" data-test="lines">
      <li v-for="(e, i) in shown" :key="`${e.time}-${i}`" :data-level="e.level">
        <time :datetime="e.time">{{ time(e.time) }}</time>
        <span class="level">{{ e.level }}</span>
        <span class="component">{{ e.component }}</span>
        <span class="text">
          {{ e.message }}
          <span v-for="a in e.attrs ?? []" :key="a.key" class="attr"
            ><span class="key">{{ a.key }}=</span>{{ a.value }}</span
          >
        </span>
      </li>
    </ol>
  </div>
</template>

<style scoped>
.hint {
  margin: 0 0 12px;
}
.filters {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}
.filters .select {
  width: auto;
}
.filters .input {
  flex: 1;
  min-width: 160px;
}
.lines {
  list-style: none;
  margin: 0;
  padding: 0;
  max-height: 65vh;
  overflow: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--bg-sunken);
  font-family: var(--mono);
  font-size: 12px;
  line-height: 1.5;
}
.lines li {
  display: grid;
  grid-template-columns: auto 3.2em 6.5em 1fr;
  gap: 10px;
  padding: 3px 10px;
}
.lines li + li {
  border-top: 1px solid var(--border);
}
time,
.component {
  color: var(--text-muted);
  white-space: nowrap;
}
.component {
  overflow: hidden;
  text-overflow: ellipsis;
}
.level {
  font-weight: 600;
  color: var(--text-muted);
}
[data-level='WARN'] .level {
  color: var(--warn);
}
[data-level='ERROR'] .level {
  color: var(--danger);
}
.text {
  min-width: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.attr {
  margin-left: 8px;
}
.key {
  color: var(--text-muted);
}
@media (max-width: 640px) {
  .lines li {
    grid-template-columns: auto 3.2em 1fr;
  }
  .component {
    display: none;
  }
}
</style>
