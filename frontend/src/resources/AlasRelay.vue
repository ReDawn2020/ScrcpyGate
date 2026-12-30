<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import Dialog from '../components/Dialog.vue';
import { request } from '../api';
import { errorText, t, toast } from '../app';

interface Instance {
  name: string;
  state: string;
  revision?: string;
}
interface RelaySettings {
  enabled: boolean;
  origin: string;
  items: Record<string, Instance>;
}

const emit = defineEmits<{ close: [] }>();
const endpoint = '/api/admin/alas/relay';
const settings = ref<RelaySettings>();
const enabled = ref(false);
const origin = ref('');
const busy = ref(false);
const error = ref('');
const changed = computed(() => settings.value && enabled.value !== settings.value.enabled);
const labels = computed<Record<string, string>>(() => ({
  pending: t('等待配置', 'Pending'),
  waiting: t('停机后自动配置', 'Waiting for stop'),
  active: t('已接入', 'Connected'),
  manual: t('已保留原配置', 'Existing settings preserved'),
  replace: t('等待切换', 'Switch pending'),
  restoring: t('等待恢复原配置', 'Restoring'),
  missing: t('实例已不存在，待确认', 'Instance missing, awaiting confirmation'),
  unavailable: t('读取失败，稍后重试', 'Unavailable, retrying'),
}));

async function update(action: 'refresh' | 'save', instance?: Instance) {
  if (busy.value || (action === 'save' && !settings.value)) return;
  const forget = instance?.state === 'missing' && !enabled.value;
  if (forget && !window.confirm(t(
    '确认实例已删除？将删除该实例的通知备份，之后无法恢复原配置。',
    'Confirm the instance was deleted? Its notification backup will be permanently removed.',
  ))) return;
  if (instance && !forget && !window.confirm(t(
    `将「${instance.name}」切换到网关转发？关闭转发时将恢复原配置。`,
    `Switch ${instance.name} to gateway forwarding? Disabling restores the original settings.`,
  ))) return;
  busy.value = true;
  error.value = '';
  try {
    const body = {
      enabled: enabled.value, origin: origin.value,
      ...(instance && (forget ? { forget: instance.name } : { replace: instance.name, revision: instance.revision })),
    };
    const data = action === 'refresh'
      ? settings.value ? await request<RelaySettings>(endpoint, { method: 'POST' }) : await request<RelaySettings>(endpoint)
      : await request<RelaySettings>(endpoint, { method: 'PUT', body });
    settings.value = data;
    enabled.value = data.enabled;
    origin.value = data.origin || location.origin;
    if (action === 'save') toast(t('转发设置已保存', 'Relay settings saved'), 'success');
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

onMounted(() => update('refresh'));
</script>

<template>
  <Dialog :title="t('通知转发', 'Notification relay')" :locked="busy && !!settings" @close="emit('close')">
    <p v-if="busy && !settings" role="status">{{ t('正在读取转发设置…', 'Loading relay settings…') }}</p>
    <fieldset v-if="settings" class="stack" :disabled="busy">
      <label class="check">
        <input v-model="enabled" type="checkbox" />
        {{ t('自动转发实例通知', 'Forward instance notifications') }}
      </label>
      <template v-if="enabled">
        <small class="muted">
          {{ t('自动接入已绑定实例，暂停 QQ 模板同步。如需外部提醒，请在「通知推送」中启用「ALAS 实例异常」。',
               'Connect bound instances and pause QQ template sync. Enable ALAS failure in Notifications for external alerts.') }}
        </small>
        <label class="field">
          {{ t('ALAS 可访问的网关地址', 'Gateway address reachable from ALAS') }}
          <input v-model.trim="origin" type="url" :disabled="settings.enabled" required />
        </label>
      </template>
      <small v-else-if="changed" class="muted">
        {{ t('保存后立即停止接收通知，实例停机后恢复原配置。', 'Saving stops notifications immediately. Original settings are restored when instances stop.') }}
      </small>
      <template v-if="!changed">
        <div v-for="item in settings.items" :key="item.name" class="instance">
          <span>{{ item.name }} · {{ labels[item.state] || item.state }}</span>
          <button v-if="!enabled && item.state === 'missing'" type="button" class="btn" @click="update('save', item)">
            {{ t('放弃恢复', 'Discard backup') }}
          </button>
          <button v-if="enabled && item.state === 'manual' && item.revision" type="button" class="btn" @click="update('save', item)">
            {{ t('切换到网关转发', 'Use gateway forwarding') }}
          </button>
        </div>
      </template>
    </fieldset>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <template #footer>
      <button v-if="changed" type="button" class="btn primary" :disabled="busy || (enabled && !origin)" @click="update('save')">
        {{ t('保存转发设置', 'Save forwarding settings') }}
      </button>
      <button v-else-if="settings || error" type="button" class="btn" :disabled="busy" @click="update('refresh')">
        {{ settings ? t('刷新转发状态', 'Refresh relay status') : t('重试', 'Retry') }}
      </button>
    </template>
  </Dialog>
</template>

<style scoped>
fieldset { border: 0; min-width: 0; padding: 0; margin: 0; }
.instance { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; overflow-wrap: anywhere; }
</style>
