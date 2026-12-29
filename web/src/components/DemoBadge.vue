<script setup lang="ts">
import { useI18n } from 'vue-i18n'

// Shown only in the demo build: what this is and where to get the real one.
const { t } = useI18n()
</script>

<template>
  <div class="demo-badge" role="note" data-test="demo-badge">
    <span>{{ t('demo.note') }}</span>
    <a href="../" class="get">{{ t('demo.get') }}</a>
  </div>
</template>

<style scoped>
.demo-badge {
  position: fixed;
  top: 10px;
  left: 50%;
  z-index: 1000;
  display: flex;
  align-items: center;
  gap: 10px;
  max-width: calc(100vw - 32px);
  padding: 6px 8px 6px 14px;
  transform: translateX(-50%);
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: var(--bg-elevated);
  box-shadow: var(--shadow);
  font-size: 12.5px;
  color: var(--text-muted);
  white-space: nowrap;
}
.demo-badge span {
  overflow: hidden;
  text-overflow: ellipsis;
}
.get {
  padding: 3px 10px;
  border-radius: 999px;
  background: var(--accent);
  color: var(--accent-text);
  font-weight: 600;
  text-decoration: none;
}
</style>
