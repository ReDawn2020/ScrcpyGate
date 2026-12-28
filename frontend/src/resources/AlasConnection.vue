<script setup lang="ts">
import { onMounted, ref } from 'vue';
import type { Overview } from './Alas.vue';
import { ApiError, request } from '../api';
import { errorText, t } from '../app';
import Dialog from '../components/Dialog.vue';

const props = defineProps<{
  initial: boolean;
  settings?: Overview['settings'];
  hasBindings: boolean;
}>();
const emit = defineEmits<{ close: []; saved: [data?: Overview] }>();
const settings = ref(props.settings);
const address = ref(props.settings?.base_url ?? '');
const password = ref('');
const enabled = ref(props.settings?.enabled ?? false);
const visible = ref(props.settings?.workbench_alas_visible ?? false);
const passwordless = ref(false);
const busy = ref(false);
const error = ref('');
const checked = ref('');

// These refs belong to this dialog only. Late reads cannot affect a reopened form.
async function readSettings() {
  error.value = '';
  try {
    const data = await request<Pick<Overview, 'settings'>>('/api/admin/alas', { query: { settings: '1' } });
    address.value = data.settings.base_url;
    enabled.value = data.settings.enabled;
    visible.value = data.settings.workbench_alas_visible;
    settings.value = data.settings;
  } catch (reason) {
    error.value = errorText(reason);
  }
}
onMounted(() => { if (!settings.value) void readSettings(); });

function failure(state: string) {
  switch (state) {
    case 'token_missing': return t('需要 WebUI 密码', 'WebUI password required');
    case 'token_invalid': return t('WebUI 密码无效', 'Invalid WebUI password');
    case 'key_missing': return t('请检查 ALAS_TOKEN_ENCRYPTION_KEY。', 'Check ALAS_TOKEN_ENCRYPTION_KEY.');
    case 'unprotected': return t('跨主机连接需要启用 WebUI 密码。', 'Remote WebUI requires a password.');
    case 'invalid_url': return t('请检查 WebUI 地址和访问白名单。', 'Check the WebUI address and allowlist.');
    default: return `${t('WebUI 连接失败', 'WebUI connection failed')}: ${state}`;
  }
}

async function submit(action: 'check' | 'save' | 'skip' | 'clear') {
  if (busy.value || !settings.value) return;
  if (action === 'clear' && !window.confirm(t('清除已保存的连接凭据并停用服务？', 'Clear credentials and disable the service?'))) return;
  busy.value = true;
  error.value = '';
  checked.value = '';
  try {
    const url = address.value.trim();
    const connection = {
      mode: 'redawn',
      base_url: url.includes('://') ? url : `http://${url}`,
      ...(passwordless.value || password.value ? { webui_password: passwordless.value ? '' : password.value } : {}),
    };
    const check = action === 'check';
    const body = check ? connection
      : action === 'skip' ? { action: 'skip' }
      : action === 'clear' ? { mode: 'redawn', clear_token: true }
      : props.initial ? { ...connection, action: 'connect' }
      : { ...connection, enabled: enabled.value, workbench_alas_visible: visible.value };
    if (!check && !props.initial) {
      const result = await request<Overview & { ok: boolean; state: string }>('/api/admin/alas', {
        method: 'PUT', query: { overview: '1' }, body, timeout: 22000,
      });
      if (result.ok) emit('saved', result);
      else error.value = failure(result.state);
      return;
    }
    const result = await request<{ ok?: boolean; state: string; runtime_enabled?: boolean; launcher_connected?: boolean }>(check ? '/api/admin/alas/check' : '/api/admin/alas/setup', {
      method: 'POST', body, timeout: 22000,
    });
    if (action === 'skip') emit('close');
    else if (!result.ok) error.value = failure(result.state);
    else if (check) {
      const info = [t('连接检查成功', 'Connection successful')];
      if (typeof result.runtime_enabled === 'boolean')
        info.push(result.runtime_enabled ? t('运行时已启用', 'Runtime enabled') : t('运行时未启用', 'Runtime disabled'));
      if (typeof result.launcher_connected === 'boolean')
        info.push(result.launcher_connected ? t('启动器已连接', 'Launcher connected') : t('启动器未连接', 'Launcher disconnected'));
      checked.value = info.join(' · ');
    }
    else emit('saved');
  } catch (reason) {
    error.value = reason instanceof ApiError && typeof reason.payload.detail === 'string' ? failure(reason.payload.detail) : errorText(reason);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <Dialog :title="initial ? t('连接 ReDawnUI', 'Connect ReDawnUI') : t('ALAS 连接设置', 'ALAS connection settings')" :locked="busy" @close="initial ? submit('skip') : emit('close')">
    <p v-if="!settings && !error" role="status">{{ t('正在读取连接设置…', 'Loading connection settings…') }}</p>
    <form v-if="settings" id="connection-form" class="stack" novalidate @submit.prevent="submit('save')" @input="checked = ''">
      <fieldset class="stack" :disabled="busy">
        <p v-if="settings.token_error || settings.token_key?.valid === false" role="alert">
          {{ t('凭据或加密密钥不可用，请检查密钥配置或重新输入密码。', 'Credential or encryption key unavailable. Check the key or re-enter the password.') }}
        </p>
        <label>{{ t('WebUI 地址', 'WebUI address') }}
          <input v-model="address" type="url" required placeholder="http://127.0.0.1:22267" />
        </label>
        <label>{{ t('WebUI 密码（留空仅在原地址沿用）', 'WebUI password (blank reuses it only at the same address)') }}
          <input v-model="password" :disabled="passwordless" type="password" autocomplete="new-password" />
        </label>
        <p v-if="hasBindings && address.trim() !== settings.base_url">{{ t('更换地址后已有授权仍会保留，请核对同名实例。', 'Existing grants remain active. Check matching instance names before switching servers.') }}</p>
        <template v-if="!initial">
          <label v-if="settings.token_set"><input v-model="passwordless" type="checkbox" /> {{ t('尝试无密码连接', 'Try without a password') }}</label>
          <label><input v-model="enabled" type="checkbox" /> {{ t('启用 ALAS 服务', 'Enable ALAS service') }}</label>
          <label><input v-model="visible" type="checkbox" /> {{ t('在工作台显示 ALAS', 'Show ALAS in workbench') }}</label>
          <button v-if="settings.token_set" class="btn danger" type="button" @click="submit('clear')">{{ t('清除凭据并停用', 'Clear credentials and disable') }}</button>
        </template>
      </fieldset>
      <p v-if="checked" role="status">{{ checked }}</p>
    </form>
    <p v-if="error" role="alert">{{ error }}</p>
    <template #footer>
      <button v-if="!settings && error" class="btn" @click="readSettings">{{ t('重试', 'Retry') }}</button>
      <button v-if="settings" class="btn" :disabled="busy || !address.trim()" @click="submit('check')">{{ t('检查连接', 'Check connection') }}</button>
      <button class="btn" :disabled="busy" @click="initial ? submit('skip') : emit('close')">{{ initial ? t('稍后设置', 'Set up later') : t('取消', 'Cancel') }}</button>
      <button v-if="settings" class="btn primary" type="submit" form="connection-form" :disabled="busy || !address.trim()">{{ initial ? t('连接并启用', 'Connect and enable') : t('保存', 'Save') }}</button>
    </template>
  </Dialog>
</template>

<style scoped>
fieldset { border: 0; padding: 0; min-width: 0; }
input:not([type='checkbox']) { display: block; width: 100%; margin-top: 6px; }
[role='alert'] { color: var(--danger); }
</style>
