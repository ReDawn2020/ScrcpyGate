<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ExternalLink, RefreshCw } from '@lucide/vue';
import { session, t } from '../app';

const props = defineProps<{ config: string; deviceId?: string; inline?: boolean }>();
const emit = defineEmits<{ refresh: [] }>();
const frame = ref<HTMLIFrameElement>();
const attempt = ref(0);
const state = ref<'loading' | 'ready' | 'failed'>('loading');

// Only the Gate shell may issue a gateway ticket. Never reuse a redirected frame URL.
const links = computed(() => {
  if (!session.is_admin && (!props.config || !props.deviceId)) return;
  const query = new URLSearchParams();
  if (props.config) query.set('config', props.config);
  if (props.deviceId) query.set('device_id', props.deviceId);
  const path = '/alas/embed/';
  const document = window.RedawnClient?.panel ? '/alas/embed/proxy/client.html' : path;
  const embedded = query.toString() ? `${document}?${query}` : document;
  query.set('standalone', '1');
  return { embedded, standalone: `${path}?${query}` };
});

// Replace the browsing context (including drafts and history) on every scope change.
const frameKey = computed(() =>
  JSON.stringify([session.username, session.is_admin, links.value?.embedded, attempt.value]),
);
watch(
  frameKey,
  (_, __, cleanup) => {
    state.value = 'loading';
    if (!links.value) return;
    const timer = window.setTimeout(() => {
      if (state.value === 'loading') state.value = 'failed';
    }, 25000);
    cleanup(() => window.clearTimeout(timer));
  },
  { immediate: true },
);

function reload() {
  attempt.value++;
  emit('refresh');
}

// HTTP errors also fire load. Inspect only the same-origin shell, which handles
// native readiness, isolated-origin messaging and retries for its own child.
function inspectShell(event: Event) {
  if (!frame.value || event.target !== frame.value) return;
  const marker = window.RedawnClient?.panel ? '#root[data-local-panel]' : 'iframe#alasFrame';
  const valid = event.type === 'load' && frame.value.contentDocument?.querySelector(marker);
  state.value = valid ? 'ready' : 'failed';
}
</script>

<template>
  <section v-if="links" class="alas-editor" :class="{ inline }">
    <div class="editor-toolbar">
      <span v-if="state === 'loading'" role="status" :class="{ 'sr-only': inline }">
        {{ t('正在加载 ALAS 面板…', 'Loading ALAS panel…') }}
      </span>
      <Teleport to="#alas-actions" :disabled="!inline">
        <button type="button" :class="{ btn: !inline }" :aria-label="t('刷新 ALAS', 'Refresh ALAS')"
          :title="t('刷新 ALAS', 'Refresh ALAS')" @click="reload">
          <RefreshCw :class="{ spin: state === 'loading' }" />
          <span v-if="!inline">{{ t('刷新', 'Refresh') }}</span>
        </button>
        <a :class="{ btn: !inline }" :href="links.standalone" target="_blank" rel="noopener noreferrer"
          :aria-label="t('在新窗口打开 ALAS', 'Open ALAS in new window')"
          :title="t('在新窗口打开 ALAS', 'Open ALAS in new window')">
          <ExternalLink />
          <span v-if="!inline">{{ t('在新窗口打开', 'Open in new window') }}</span>
        </a>
      </Teleport>
    </div>
    <p v-if="state === 'failed'" role="alert">
      {{ t('无法加载 ALAS 面板，请刷新重试。', 'Could not load the ALAS panel. Refresh to try again.') }}
    </p>
    <iframe
      v-else
      :id="inline ? 'alas-inline-frame' : 'alas-float-frame'"
      :key="frameKey"
      ref="frame"
      :title="config ? `ALAS · ${config}` : 'ALAS'"
      :src="links.embedded"
      referrerpolicy="no-referrer"
      :aria-busy="state === 'loading'"
      @load="inspectShell"
      @error="inspectShell"
    />
  </section>
  <p v-else role="alert">{{ t('没有访问权限', 'Access denied') }}</p>
</template>

<style scoped>
.alas-editor {
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 72dvh;
  gap: 8px;
}
.alas-editor.inline {
  position: relative;
  flex: 1;
  min-height: 0;
  height: auto;
  overflow: hidden;
}
.inline .editor-toolbar { display: contents; }
/* Give the shell the inverse viewport so the scaled frame fills the same pane. */
.inline iframe {
  position: absolute;
  inset: 0 auto auto 0;
  width: calc(100% / var(--alas-scale, 1));
  height: calc(100% / var(--alas-scale, 1));
  max-width: none;
  transform: scale(var(--alas-scale, 1));
  transform-origin: top left;
}
.editor-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}
[role='status'] {
  margin-right: auto;
  font-size: var(--ui-meta);
  color: var(--muted);
}
[role='alert'] {
  color: var(--danger);
}
iframe {
  flex: 1;
  min-height: 0;
  width: 100%;
  border: 0;
}
</style>
