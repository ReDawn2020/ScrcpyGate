<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue';
import { request } from '../api';
import { errorText, t } from '../app';
import Dialog from '../components/Dialog.vue';

type Action = 'enable' | 'external' | 'disable' | 'restart' | 'clear';
interface State {
  enabled: boolean;
  configured: boolean;
  external: boolean;
  externalAvailable: boolean;
  state: string;
  message?: string;
  name?: string;
  domain?: string;
  group?: string;
  fingerprint?: string;
  latencyMs?: number;
  transport?: string;
  expires?: number;
}
const state = ref<State>();
const code = ref('');
const mode = ref<'internal'|'external'>('internal');
const error = ref('');
const saving = ref(false);
const confirmation = ref<Action>();
const path = '/api/admin/settings/rds';
const external = computed(() => mode.value === 'external');
const canEnable = computed(() => external.value || code.value.trim() || state.value?.configured);
const label = computed(() => ({
  online: t('已连接网关','Connected to gateway'),
  starting: t('连接中','Connecting'),
  approval: t('等待审批','Approval pending'),
  waiting: t('等待连接','Waiting'),
  error: t('连接失败','Connection failed'),
  disabled: t('已关闭','Off'),
  external: t('使用外部 RDC','Using external RDC'),
}[state.value?.state ?? ''] || t('正在检查','Checking')));
let timer: number | undefined;
let version = 0;
let disposed = false;
async function update(action?: Action) {
  if (saving.value || disposed) return;
  const id = ++version;
  window.clearTimeout(timer);
  confirmation.value = undefined;
  const body = action === 'enable' && code.value.trim() ? { action, code: code.value.trim() } : { action };
  saving.value = !!action;
  if (action) code.value = '';
  try {
    const next = await request<State>(path, action ? { method:'PUT', body } : {});
    if (id !== version || disposed) return;
    if (!state.value || action || next.enabled || next.external !== state.value.external)
      mode.value = next.external ? 'external' : 'internal';
    state.value = next;
    error.value = '';
  } catch (e) {
    if (id === version) error.value = errorText(e);
  } finally {
    if (id === version && !disposed) {
      saving.value = false;
      timer = window.setTimeout(() => { if (!confirmation.value) void update(); }, state.value?.enabled ? 3500 : 12000);
    }
  }
}
function ask(action: Action) {
  confirmation.value = action;
  window.clearTimeout(timer);
  version++;
}
function cancel() {
  confirmation.value = undefined;
  void update();
}
onMounted(() => void update());
onUnmounted(() => { disposed = true; version++; window.clearTimeout(timer); code.value = ''; });
</script>

<template>
  <section class="card rds-card">
    <div class="toolbar">
      <h2>{{ t('RDS 组网','RDS network') }}</h2>
      <button type="button" role="switch" aria-label="RDS" :aria-checked="!!state?.enabled" class="rds-switch"
        :disabled="!state || saving || (!state.enabled && !canEnable)"
        @click="state?.enabled ? ask('disable') : update(external ? 'external' : 'enable')">
        {{ state?.enabled ? t('已开启','On') : t('已关闭','Off') }}<span aria-hidden="true"></span>
      </button>
    </div>
    <div class="modes" v-if="state">
      <button type="button" data-rdc="internal" :aria-pressed="!external" :disabled="saving || state.enabled"
        @click="mode='internal'">{{ t('内置客户端','Built-in client') }}</button>
      <button type="button" data-rdc="external" :aria-pressed="external" :disabled="saving || state.enabled"
        @click="mode='external';code=''">{{ t('外部 RDC','External RDC') }}</button>
    </div>
    <p v-if="external" class="muted">{{ state?.externalAvailable
      ? t('检测到宿主机 RDC。请在这条连接中允许 TCP 15788，无需再次注册。','Host RDC detected. Allow TCP 15788 on that connection. No new enrollment is required.')
      : t('等待宿主机 RDC。容器部署需连接宿主机的专用套接字，外部模式不会自动启动内置客户端。','Waiting for host RDC. Containers require a host socket. The built-in client will stay off.') }}</p>
    <template v-else>
      <p class="muted">{{ t('只向同组设备提供 Gate 数据和视频。登录和设备权限仍由 Gate 校验。','Only Gate data and video are available to group members. Gate checks sign-in and device permissions.') }}</p>
      <label v-if="state && !state.enabled" class="field">
        {{ t('RDS 连接码','RDS connection code') }}
        <input v-model="code" type="password" maxlength="4096" autocomplete="new-password" autocapitalize="none" spellcheck="false"
          :disabled="saving" :placeholder="state.configured ? t('已加密保存，留空复用或粘贴新码','Saved securely. Leave blank to reuse.') : t('粘贴共享码或 Gate 专用设备码','Shared code or dedicated Gate device code')" />
      </label>
      <p v-if="!state?.enabled && state?.externalAvailable" class="muted">{{ t('检测到外部 RDC，选择它可复用已有连接。','An external RDC is available for reuse.') }}</p>
    </template>
    <div class="status" role="status">
      <strong>{{ label }}</strong>
      <b v-if="state?.fingerprint">{{ t('审批指纹','Fingerprint') }} {{ state.fingerprint }}</b>
      <span v-if="state?.name">{{ state.name }} · {{ state.group }}</span>
      <span v-if="state?.transport">{{ state.transport }} {{ state.latencyMs ? ' · ' + state.latencyMs + ' ms' : '' }}</span>
      <span v-if="state?.message">{{ state.message }}</span>
    </div>
    <p v-if="state?.enabled" class="muted">{{ t('切换客户端前请先关闭组网。关闭只断开 Gate，不会停止系统 RDC。','Turn off networking before switching clients. System RDC will keep running.') }}</p>
    <p v-if="error" role="alert" class="error">{{ error }}</p>
    <div v-if="state?.enabled || state?.configured || error" class="actions">
      <button v-if="error" type="button" class="btn" :disabled="saving" @click="update()">{{ t('刷新','Refresh') }}</button>
      <button v-if="state?.enabled" type="button" class="btn" :disabled="saving" @click="ask('restart')">{{ t('重新连接','Reconnect') }}</button>
      <button v-if="!external && state?.configured" type="button" class="btn danger" :disabled="saving" @click="ask('clear')">{{ t('清除内置凭据','Forget credentials') }}</button>
    </div>
    <Dialog v-if="confirmation" :title="confirmation==='clear'?t('清除内置凭据？','Forget credentials?'):confirmation==='restart'?t('重新连接 RDS？','Reconnect RDS?'):t('关闭 RDS 组网？','Turn off RDS?')" @close="cancel">
      <p>{{ t('这会断开正在使用 RDS 的会话。请确保可从局域网或其他入口恢复连接。','Active RDS sessions will disconnect. Ensure you have another way to reconnect.') }}</p>
      <p v-if="confirmation==='clear'">{{ t('清除后需要重新填写连接码。RDS 服务器上的设备需另行撤销。','You will need a code next time. Revoke the server-side device separately.') }}</p>
      <template #footer>
        <button class="btn" type="button" @click="cancel">{{ t('取消','Cancel') }}</button>
        <button class="btn danger" type="button" @click="update(confirmation)">{{ t('确认','Confirm') }}</button>
      </template>
    </Dialog>
  </section>
</template>

<style scoped>
.rds-card { display:grid; gap:12px; }
.rds-card p { line-height:1.55; }
.rds-card .toolbar, .rds-switch, .modes, .status { display:flex; align-items:center; gap:10px; flex-wrap:wrap; }
.rds-card .toolbar { justify-content:space-between; }
.rds-switch { min-height:42px; color:var(--muted); }
.rds-switch span { width:38px; padding:3px; background:var(--muted); border-radius:20px; }
.rds-switch span::after { display:block; content:''; width:16px; height:16px; background:white; border-radius:50%; }
.rds-switch[aria-checked=true], .modes button[aria-pressed=true], .status b { color:var(--primary); }
.rds-switch[aria-checked=true] span { background:var(--solid); }
.rds-switch[aria-checked=true] span::after { transform:translateX(16px); }
.modes button { border:1px solid var(--border); padding:8px 14px; border-radius:10px; }
.modes button[aria-pressed=true] { border-color:currentColor; font-weight:600; opacity:1; }
.status { border-top:1px solid var(--border); padding-top:12px; overflow-wrap:anywhere; font-size:var(--ui-font); }
.status span { color:var(--muted); }
.field { display:grid; gap:6px; }
</style>
