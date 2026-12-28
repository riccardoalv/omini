<script setup lang="ts">
import { Bell, BellOff } from 'lucide-vue-next'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { MUTE_DURATIONS, muteNode, muteOf, muteText, unmuteNode } from '@/lib/mutes'
import type { MuteDuration } from '@/lib/types'

/**
 * The device panel's Mute: every alert of the device (its ports and apps
 * too) is neither raised nor notified for the time chosen, and its open ones
 * resolve on the next round. Muted, it says until when, with Unmute.
 */
const props = defineProps<{ nodeId: string }>()
const emit = defineEmits<{ error: [message: string] }>()
const { t, locale } = useI18n()

const mute = computed(() => muteOf(props.nodeId))
const menu = ref(false)
const busy = ref(false)

async function run(action: () => Promise<void>) {
  busy.value = true
  menu.value = false
  try {
    await action()
  } catch {
    emit('error', t('common.error'))
  } finally {
    busy.value = false
  }
}

const choose = (d: MuteDuration) => run(() => muteNode(props.nodeId, d))
const unmute = () => run(() => unmuteNode(props.nodeId))
</script>

<template>
  <div v-if="mute" class="muted" data-test="muted">
    <BellOff :size="14" />
    <span>{{ muteText(mute, t, locale) }}</span>
    <button class="btn small" type="button" :disabled="busy" data-test="unmute" @click="unmute">
      <Bell :size="14" />{{ t('mute.unmute') }}
    </button>
  </div>
  <div v-else class="mute">
    <button
      class="btn small"
      type="button"
      :disabled="busy"
      :title="t('mute.hint')"
      :aria-expanded="menu"
      data-test="mute"
      @click="menu = !menu"
    >
      <BellOff :size="14" />{{ t('mute.mute') }}
    </button>
    <div v-if="menu" class="menu card" role="menu" data-test="mute-menu">
      <button
        v-for="d in MUTE_DURATIONS"
        :key="d"
        type="button"
        role="menuitem"
        :data-test="`mute-${d}`"
        @click="choose(d)"
      >
        {{ t(`mute.durations.${d}`) }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.mute {
  position: relative;
}
.btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.menu {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  z-index: 20;
  display: grid;
  min-width: 160px;
  padding: 4px;
  box-shadow: var(--shadow);
}
.menu button {
  padding: 6px 10px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--text);
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}
.menu button:hover {
  background: var(--surface-hover);
}
.muted {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  color: var(--text-muted);
  font-size: 13px;
}
</style>
