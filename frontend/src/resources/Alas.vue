<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import {
  Activity,
  Bot,
  CircleCheck,
  ExternalLink,
  Link2,
  RefreshCw,
  Settings,
  Plus,
  Search,
} from '@lucide/vue';
import { request } from '../api';
import { bindingConflict, configDevice, removeBinding as unlink, saveBinding as writeBinding, type Binding, grantNotice } from './grants';
import { errorText, t, toast } from '../app';
import { alasTask } from '../alasTask';
import Dialog from '../components/Dialog.vue';
import AlasEditor from './AlasEditor.vue';
import AlasConnection from './AlasConnection.vue';
import AlasRelay from './AlasRelay.vue';
import AlasVisibility from './AlasVisibility.vue';

interface User {
  username: string;
  role: string;
  is_active?: boolean;
  expires_at?: number | null;
  device_ids: string[] | null;
}
interface Device {
  device_id: string;
  name: string;
  enabled?: boolean;
}
interface ConfigState {
  config: string;
  status: string;
  task?: string;
  error?: string;
}
interface Settings {
  enabled: boolean;
  base_url: string;
  workbench_alas_visible: boolean;
  token_set: boolean;
  token_error?: boolean;
  token_key?: { valid: boolean };
}
export interface Overview {
  settings: Settings;
  status: {
    connection_state?: string;
    checked_at?: number;
    config_statuses?: ConfigState[];
    runtime_configs: string[];
    config: string;
  };
  users: User[];
  devices: Device[];
  assignments: Binding[];
}
const overview = ref<Overview>();
const loading = ref(false);
const error = ref('');
const tab = ref<'users' | 'configs'>('users');
const userSearch = ref('');
const userFilter = ref<'all' | 'linked' | 'unlinked' | 'conflict'>('all');
const configSearch = ref('');
const selectedUser = ref('');
const selectedConfig = ref('');
const connectionOpen = ref(false);
const connectionSettings = ref<Settings>();
let overviewRead = 0;
let connectionRead = 0;
const bindingOpen = ref(false);
const menuOpen = ref(false);
const relayOpen = ref(false);
const editorConfig = ref<string>();
const initial = ref(false);
const creating = ref(false);
const instance = ref({ name: '', source: '' });
const editingBinding = ref(false);
const busy = ref(false);
const binding = ref({
  username: '',
  config_name: '',
  device_id: '',
  can_run: true,
  can_edit: true,
  is_default: false,
  grant_view: false,
});
const configNames = computed(() => [
  ...new Set([...(overview.value?.status.runtime_configs ?? []), ...(overview.value?.assignments.map(row => row.config_name) ?? [])]),
]);
const inCatalog = computed(() => overview.value?.settings.enabled && overview.value.status.runtime_configs.includes(selectedConfig.value));
const bindingsByUser = computed(() => {
  const groups = new Map<string, Binding[]>();
  for (const row of overview.value?.assignments ?? []) {
    if (!row.username) continue;
    const group = groups.get(row.username) ?? [];
    group.push(row);
    groups.set(row.username, group);
  }
  return groups;
});
// Sharing a config on the same device is valid, even across multiple accounts.
const conflicts = computed(() => {
  const devices = new Map<string, string>();
  const names = new Set<string>();
  for (const row of overview.value?.assignments ?? []) {
    if (!row.device_id) continue;
    const name = row.config_name.toLowerCase();
    if (devices.has(name) && devices.get(name) !== row.device_id) names.add(name);
    devices.set(name, row.device_id);
  }
  return names;
});
const users = computed(() => {
  const query = userSearch.value.trim().toLocaleLowerCase();
  return (overview.value?.users ?? []).filter(user => {
    if (!user.username.toLocaleLowerCase().includes(query) && !user.role.includes(query)) return false;
    const rows = bindingsByUser.value.get(user.username);
    switch (userFilter.value) {
      case 'linked': return !!rows;
      case 'unlinked': return !rows;
      case 'conflict': return rows?.some(row => conflicts.value.has(row.config_name.toLowerCase()));
      default: return true;
    }
  });
});
const configs = computed(() =>
  configNames.value.filter((name) => name.toLocaleLowerCase().includes(configSearch.value.toLocaleLowerCase())),
);
const selected = computed(() => overview.value?.users.find((user) => user.username === selectedUser.value));
const selectedBindings = computed(() => bindingsByUser.value.get(selectedUser.value) ?? []);
const automaticConfigs = computed(() => {
  if (selected.value?.role !== 'admin') return [];
  const bound = new Set(selectedBindings.value.map(row => row.config_name.toLowerCase()));
  return overview.value?.status.runtime_configs.filter(name => !bound.has(name.toLowerCase())) ?? [];
});
const runtimeStates = computed(() => new Map(overview.value?.status.config_statuses?.map(row => [row.config, row.status])));

function stateLabel(state?: string) {
  switch (state) {
    case 'connected': return t('已连接', 'Connected');
    case 'running': return t('运行中', 'Running');
    case 'stopped': return t('已停止', 'Stopped');
    case 'idle': return t('空闲', 'Idle');
    case 'updating': return t('更新中', 'Updating');
    case 'starting': return t('启动中', 'Starting');
    case 'stopping': return t('停止中', 'Stopping');
    case 'disabled': return t('已停用', 'Disabled');
    case 'unconfigured': return t('未配置', 'Not configured');
    case 'unreachable': return t('无法连接', 'Unreachable');
    case 'disconnected': return t('已断开', 'Disconnected');
    case 'token_invalid': return t('WebUI 密码无效', 'Invalid WebUI password');
    case 'error': return t('错误', 'Error');
    case 'unchecked': return t('未检查', 'Unchecked');
    case 'unknown': case undefined: return t('未知', 'Unknown');
    default: return state;
  }
}

function configCount(count: number) {
  return t(`${count} 个配置`, `${count} ${count === 1 ? 'config' : 'configs'}`);
}

function userInfo(user: User) {
  const role = user.role === 'admin' ? t('管理员', 'Administrator') : t('普通用户', 'User');
  if (user.is_active === false) return `${role} · ${t('已停用', 'Disabled')}`;
  if (!user.expires_at) return `${role} · ${t('长期有效', 'No expiry')}`;
  const date = new Date(user.expires_at * 1000);
  const day = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate());
  const days = (day(date) - day(new Date())) / 86400000;
  const label = date.getTime() <= Date.now() ? t('已到期', 'Expired')
    : days <= 30 ? t(`剩 ${days} 天`, `${days} days left`) : t('到期', 'Expires');
  return `${role} · ${label} ${date.toLocaleDateString('sv-SE')}`;
}

function openCreate() {
  instance.value = { name: '', source: '' };
  error.value = '';
  creating.value = true;
}
const configBindings = computed(() => (overview.value?.assignments ?? []).filter(row =>
  row.username && row.config_name.toLowerCase() === selectedConfig.value.toLowerCase(),
));
const currentBinding = computed(() => configDevice(overview.value?.assignments ?? [], selectedConfig.value));
const boundDevice = computed(() => configDevice(overview.value?.assignments ?? [], binding.value.config_name));
const needsView = computed(() => {
  const user = overview.value?.users.find(item => item.username === binding.value.username);
  return user?.role === 'user' && binding.value.device_id && !user.device_ids?.includes(binding.value.device_id);
});
const conflict = computed(() => bindingConflict(
  overview.value?.assignments ?? [], binding.value, editingBinding.value || !binding.value.username,
));
const canSaveBinding = computed(() => {
  const { username, config_name, device_id, grant_view } = binding.value;
  if (busy.value || conflict.value || !config_name || (needsView.value && !grant_view)) return false;
  if (!username) return !!device_id && !(boundDevice.value?.device_only && boundDevice.value.device_id === device_id);
  return !!device_id;
});
const configState = computed(() =>
  overview.value?.status.config_statuses?.find((item) => item.config === selectedConfig.value),
);

function applyOverview(data: Overview) {
  ++statusRead;
  overview.value = data;
  if (!data.users.some(user => user.username === selectedUser.value)) selectedUser.value = data.users[0]?.username ?? '';
  const available = configNames.value;
  selectedConfig.value = [selectedConfig.value, data.status.config].find(name => available.includes(name)) ?? available[0] ?? '';
}

// An earlier discovery must not replace a later save, even if discovery fails.
async function load() {
  const stamp = ++overviewRead;
  loading.value = true;
  error.value = '';
  try {
    const data = await request<Overview>('/api/admin/alas', { query: { overview: '1', refresh: '1' }, timeout: 22000 });
    if (stamp === overviewRead) applyOverview(data);
  } catch (reason) {
    if (stamp === overviewRead) error.value = errorText(reason);
  } finally {
    if (stamp === overviewRead) loading.value = false;
  }
}

let statusRead = 0;

async function createInstance() {
  const name = instance.value.name.trim();
  if (busy.value || !name) return;
  busy.value = true;
  try {
    const result = await request<{ ok: boolean; config: string; error?: string }>('/api/admin/alas/instances', {
      method: 'POST', body: { name, ...(instance.value.source ? { source: instance.value.source } : {}) }, timeout: 22000,
    });
    if (!result.ok) throw new Error(result.error || t('实例创建失败', 'Could not create instance'));
    creating.value = false;
    tab.value = 'configs';
    configSearch.value = '';
    selectedConfig.value = result.config;
    await load();
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

// A delayed response must not update the next selection, including A → B → A.
async function refreshConfig() {
  const config = selectedConfig.value,
    snapshot = overview.value;
  if (!config || !snapshot) return;
  const stamp = ++statusRead;
  try {
    const { status } = await request<{ status: ConfigState }>('/api/admin/alas', {
      query: { config, refresh: '1' },
      timeout: 22000,
    });
    if (
      stamp !== statusRead ||
      snapshot !== overview.value ||
      config !== selectedConfig.value ||
      status.config !== config
    )
      return;
    const states = (snapshot.status.config_statuses ??= []);
    const index = states.findIndex((item) => item.config === config);
    if (index >= 0) states[index] = status;
    else states.push(status);
    return status;
  } catch (reason) {
    if (stamp === statusRead && config === selectedConfig.value) error.value = errorText(reason);
  }
}

// Bind the confirmation, status check and action to one configuration.
async function action(op: 'start' | 'stop' | 'restart') {
  const config = selectedConfig.value;
  if (!config || busy.value) return;
  if (
    op !== 'start' &&
    !window.confirm(t(`确定${op === 'stop' ? '停止' : '重启'} ALAS 配置「${config}」？`, `${op} this ALAS config?`))
  )
    return;
  busy.value = true;
  error.value = '';
  try {
    if (op === 'start' && !['stopped', 'error'].includes(configState.value?.status || '')) {
      const result = await refreshConfig();
      if (!result || selectedConfig.value !== config || !['stopped', 'error'].includes(result.status)) return;
    }
    const result = await request<{ ok: boolean; error?: string }>('/api/admin/alas/toggle', {
      method: 'POST',
      body: {
        config_name: config,
        action: op,
      },
    });
    if (result.ok === false) throw new Error(result.error || t('ALAS 操作失败', 'ALAS operation failed'));
    if (config === selectedConfig.value) await refreshConfig();
    toast(t('ALAS 操作已完成', 'ALAS action completed'), 'success');
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

// The catalog starts in device-only mode, even when a user was selected in the other tab.
function openBinding(item?: Binding) {
  error.value = '';
  editingBinding.value = !!item;
  binding.value = item
    ? { ...item, grant_view: false }
    : {
        username: tab.value === 'users' ? selectedUser.value : '',
        config_name: inCatalog.value ? selectedConfig.value : overview.value?.status.runtime_configs[0] ?? '',
        device_id: '',
        can_run: true,
        can_edit: true,
        is_default: false,
        grant_view: false,
      };
  if (!item) selectBoundDevice();
  bindingOpen.value = true;
}

function selectBoundDevice() {
  binding.value.device_id = boundDevice.value?.device_id ?? '';
  binding.value.grant_view = false;
}

async function saveBinding() {
  if (!canSaveBinding.value) return;
  busy.value = true;
  error.value = '';
  try {
    const result = await writeBinding({ ...binding.value, grant_view: !!needsView.value && binding.value.grant_view });
    if (!result) return;
    bindingOpen.value = false;
    await load();
    grantNotice(result, t('配置关联已保存', 'Config binding saved'));
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

async function removeBinding(item: Binding) {
  if (busy.value) return;
  busy.value = true;
  try {
    const result = await unlink(item);
    if (!result) return;
    grantNotice(result, t('关联已解除', 'Binding removed'));
    await load();
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

// Apply the server's explicit ADB-address matching rule to missing admin bindings.
async function autoBind() {
  if (
    !window.confirm(
      t(
        '将按 ALAS 配置中的 ADB 地址匹配设备并补齐管理员关联，继续吗？',
        'Match ALAS configs to devices by ADB address?',
      ),
    )
  )
    return;
  busy.value = true;
  try {
    const result = await request<{ created: unknown[]; skipped: unknown[]; error?: string }>('/api/admin/alas/auto-bind', {
      method: 'POST',
      body: {},
      timeout: 22000,
    });
    if (result.error) throw new Error(result.error);
    await load();
    toast(
      t(
        `已创建 ${result.created?.length ?? 0} 项关联，跳过 ${result.skipped?.length ?? 0} 项`,
        'Created and skipped bindings',
      ),
      'info',
    );
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

function openConnection(wizard = false) {
  ++connectionRead;
  initial.value = wizard;
  connectionSettings.value = loading.value || error.value ? undefined : overview.value?.settings;
  connectionOpen.value = true;
}

function connectionSaved(data?: Overview) {
  initial.value = connectionOpen.value = false;
  if (!data) return load(); // First-run setup returns only a probe result.
  ++overviewRead;
  loading.value = false;
  error.value = '';
  applyOverview(data);
}

onMounted(async () => {
  await load();
  if (connectionRead || !overview.value || overview.value.settings.token_set) return;
  const stamp = overviewRead;
  try {
    const setup = await request<{ initial: boolean }>('/api/admin/alas/setup');
    if (setup.initial && !connectionRead && stamp === overviewRead) openConnection(true);
  } catch (reason) {
    if (!connectionRead && stamp === overviewRead) error.value = errorText(reason);
  }
});
onBeforeUnmount(() => {
  ++overviewRead;
  ++statusRead;
  overview.value = undefined;
});
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>{{ t('ALAS 管理', 'ALAS management') }}</h1>
        <p>
          {{ t('管理配置归属、设备关联与运行状态', 'Manage config ownership, device bindings, and runtime state') }}
        </p>
      </div>
      <div class="actions">
        <button class="btn" type="button" :disabled="loading" @click="load">
          <RefreshCw />
          {{ t('刷新', 'Refresh') }}
        </button>
        <button class="btn" :aria-label="t('原生 WebUI', 'Native WebUI')" :disabled="!overview?.settings.enabled" @click="editorConfig = ''">
          <ExternalLink />
          {{ t('打开 ALAS', 'Open ALAS') }}
        </button>
        <button type="button" class="btn" :disabled="!overview?.settings.enabled" @click="openCreate">
          <Plus /> {{ t('创建实例', 'Create instance') }}
        </button>
        <button class="btn" type="button" @click="openConnection()">
          <Settings />
          {{ t('连接设置', 'Connection') }}
        </button>
      </div>
    </header>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <section v-if="overview" class="status-strip" :aria-label="t('ALAS 状态摘要', 'ALAS summary')">
      <div class="connection" :class="{ online: overview.status.connection_state === 'connected' }">
        <span>ReDawnUI</span>
        <strong>{{ stateLabel(overview.status.connection_state || 'unchecked') }}</strong>
      </div>
      <div>
        <span>{{ t('服务状态', 'Service status') }}</span>
        <strong>{{ overview.settings.enabled ? t('已启用', 'Enabled') : t('已停用', 'Disabled') }}</strong>
      </div>
      <div>
        <span>{{ t('配置目录', 'Config catalog') }}</span>
        <strong>{{ configCount(configNames.length) }}</strong>
      </div>
      <button type="button" :disabled="!conflicts.size" @click="tab = 'users'; userSearch = ''; userFilter = 'conflict'; selectedUser = users[0]?.username ?? ''">
        <span>{{ t('需要处理', 'Needs attention') }}</span>
        <strong>{{ t(`${conflicts.size} 个归属冲突`, `${conflicts.size} ownership conflicts`) }}</strong>
      </button>
      <div>
        <span>{{ t('最近同步', 'Last sync') }}</span>
        <strong>
          {{ overview.status.checked_at ? new Date(overview.status.checked_at * 1000).toLocaleString('sv-SE') : '—' }}
        </strong>
      </div>
    </section>
    <nav class="tabs" :aria-label="t('ALAS 管理视图', 'ALAS views')">
      <button :aria-pressed="tab === 'users'" @click="tab = 'users'">
        {{ t('用户与归属', 'Users and bindings') }}
        <b>{{ overview?.users.length ?? 0 }}</b>
      </button>
      <button :aria-pressed="tab === 'configs'" @click="tab = 'configs'">
        {{ t('配置目录', 'Config catalog') }}
        <b>{{ configNames.length }}</b>
      </button>
      <button type="button" :disabled="!overview?.settings.enabled" aria-haspopup="dialog" @click="menuOpen = true">
        {{ t('任务可见性', 'Task visibility') }}
      </button>
      <button type="button" :disabled="!overview?.settings.enabled" aria-haspopup="dialog" @click="relayOpen = true">
        {{ t('通知转发', 'Notification relay') }}
      </button>
    </nav>
    <section v-if="tab === 'users'" class="workspace">
      <aside class="master">
        <header>
          <div>
            <h2>{{ t('用户', 'Users') }}</h2>
            <p v-if="overview">{{ t(`${overview.users.length} 个可授权账户`, `${overview.users.length} accounts`) }}</p>
          </div>
        </header>
        <label class="search">
          <Search />
          <input v-model="userSearch" type="search" :placeholder="t('搜索用户名', 'Search users')" />
        </label>
        <select v-model="userFilter" class="user-filter" :aria-label="t('关联状态', 'Binding status')">
          <option value="all">{{ t('全部用户', 'All users') }}</option>
          <option value="linked">{{ t('已关联', 'Bound') }}</option>
          <option value="unlinked">{{ t('未关联', 'Unbound') }}</option>
          <option value="conflict">{{ t('归属冲突', 'Ownership conflicts') }}</option>
        </select>
        <div class="list">
          <button
            v-for="user in users"
            :key="user.username"
            type="button"
            :aria-pressed="selectedUser === user.username"
            @click="selectedUser = user.username"
          >
            <b class="avatar" aria-hidden="true">{{ user.username.charAt(0).toUpperCase() }}</b>
            <span>
              <strong>{{ user.username }}</strong>
              <small :title="userInfo(user)">{{ userInfo(user) }}</small>
            </span>
            <small>
              {{ bindingsByUser.has(user.username) ? configCount(bindingsByUser.get(user.username)?.length ?? 0) : t('未关联', 'Unbound') }}
            </small>
          </button>
          <p v-if="!users.length" class="empty">{{ t('没有匹配用户', 'No matching users') }}</p>
        </div>
      </aside>
      <section class="detail">
        <header class="detail-head">
          <div class="avatar" aria-hidden="true">{{ selectedUser.charAt(0).toUpperCase() }}</div>
          <div>
            <h2>{{ selectedUser || t('请选择用户', 'Select a user') }}</h2>
            <p v-if="selected">{{ userInfo(selected) }} · {{ configCount(selectedBindings.length) }}</p>
          </div>
          <button
            v-if="selected?.role === 'user'"
            class="btn primary"
            type="button"
            :disabled="!overview?.status.runtime_configs.length"
            @click="openBinding()"
          >
            <Link2 />
            {{ t('新增关联', 'Add binding') }}
          </button>
        </header>
        <div v-if="selected?.role === 'admin'" class="note">
          <CircleCheck />
          {{ t('管理员自动获得全部 ALAS 配置权限，无需单独建立配置关联', 'Administrators automatically have access to all ALAS configs without individual bindings.') }}
        </div>
        <header class="binding-head">
          <h3>{{ t('配置关联', 'Config bindings') }}</h3>
          <span v-if="selected?.role === 'admin'">{{ t(`${selectedBindings.length} 个已绑定 · ${automaticConfigs.length} 个自动授权`, `${selectedBindings.length} bound · ${automaticConfigs.length} automatic`) }}</span>
          <span v-else>{{ configCount(selectedBindings.length) }}</span>
        </header>
        <div class="binding-list">
          <article v-for="item in selectedBindings" :key="item.config_name" class="binding-card">
            <div class="binding-main">
              <div>
                <strong>{{ item.config_name }}</strong>
                <small v-if="conflicts.has(item.config_name.toLowerCase())" class="error">{{ t('归属冲突', 'Ownership conflict') }}</small>
                <small>
                  {{
                    item.device_name ||
                    overview?.devices.find((device) => device.device_id === item.device_id)?.name ||
                    t('设备未绑定', 'No device bound')
                  }}
                </small>
              </div>
            </div>
            <div class="binding-main"><div><strong>{{ stateLabel(runtimeStates.get(item.config_name)) }}</strong><small>{{ t('运行状态', 'Runtime state') }}</small></div></div>
            <div class="permission-chips">
              <span v-if="item.is_default">{{ t('默认', 'Default') }}</span>
              <span>{{ item.can_run ? t('可运行', 'Can run') : t('只读', 'Read only') }}</span>
              <span v-if="item.can_edit">{{ t('可编辑', 'Can edit') }}</span>
            </div>
            <footer>
              <button v-if="overview?.status.runtime_configs.includes(item.config_name)" class="btn" type="button" @click="openBinding(item)">
                {{ t('编辑关联', 'Edit binding') }}
              </button>
              <button class="btn danger" type="button" @click="removeBinding(item)">
                {{ t('解除关联', 'Remove') }}
              </button>
            </footer>
          </article>
          <article v-for="name in automaticConfigs" :key="name" class="binding-card automatic">
            <div class="binding-main">
              <div><strong>{{ name }}</strong><small>{{ t('自动授权 · 无需关联', 'Automatic · no binding needed') }}</small></div>
            </div>
            <div class="binding-main"><div><strong>{{ stateLabel(runtimeStates.get(name)) }}</strong><small>{{ t('运行状态', 'Runtime state') }}</small></div></div>
            <div class="permission-chips"><span>{{ t('管理员权限', 'Administrator access') }}</span></div>
          </article>
          <p v-if="!selectedBindings.length && !automaticConfigs.length" class="empty">
            {{ t('该用户暂无 ALAS 配置关联', 'This user has no ALAS bindings') }}
          </p>
        </div>
      </section>
    </section>
    <section v-else class="workspace">
      <aside class="master">
        <header>
          <h2>{{ t('配置目录', 'Config catalog') }}</h2>
          <button
            class="icon-btn"
            type="button"
            :disabled="busy || !overview?.status.runtime_configs.length"
            :aria-label="t('按 ADB 地址自动匹配', 'Match by ADB address')"
            @click="autoBind"
          >
            <Activity />
          </button>
        </header>
        <label class="search">
          <Bot />
          <input v-model="configSearch" type="search" :placeholder="t('搜索配置名称', 'Search configs')" />
        </label>
        <div class="list">
          <button
            v-for="name in configs"
            :key="name"
            type="button"
            :aria-pressed="selectedConfig === name"
            @click="
              selectedConfig = name;
              refreshConfig();
            "
          >
            <Bot />
            <span>
              <strong>{{ name }}</strong>
              <small>
                {{
                  overview?.status.runtime_configs.includes(name)
                    ? t('在线目录', 'Remote catalog')
                    : t('仅保留关联', 'Binding retained')
                }}
              </small>
            </span>
            <small>{{ overview?.assignments.filter((row) => row.config_name === name).length ?? 0 }}</small>
          </button>
          <p v-if="!configs.length" class="empty">
            {{ t('ALAS 配置目录为空', 'ALAS config catalog is empty') }}
          </p>
        </div>
      </aside>
      <section class="detail">
        <header class="detail-head">
          <div class="avatar bot"><Bot /></div>
          <div>
            <h2>{{ selectedConfig || t('请选择配置', 'Select a config') }}</h2>
            <p>
              {{ configBindings.map(row => row.username).join(', ') || t('未关联用户', 'No user binding') }} ·
              {{
                currentBinding?.device_name ||
                overview?.devices.find((device) => device.device_id === currentBinding?.device_id)?.name ||
                t('设备未绑定', 'No device bound')
              }}
            </p>
          </div>
          <button
            class="btn"
            type="button"
            :disabled="!inCatalog"
            @click="editorConfig = selectedConfig"
          >
            {{ t('打开原生实例', 'Open native instance') }}
          </button>
        </header>
        <div class="config-facts">
          <div>
            <span>{{ t('运行状态', 'Runtime state') }}</span>
            <strong>{{ configState?.status || t('未知', 'Unknown') }}</strong>
          </div>
          <div>
            <span>{{ t('当前任务', 'Current task') }}</span>
            <strong>{{ alasTask(configState?.task) || '—' }}</strong>
          </div>
          <div>
            <span>{{ t('运行权限', 'Run access') }}</span>
            <strong>
              {{ configBindings.filter(row => row.can_run).map(row => row.username).join(', ') || t('未授权', 'Not granted') }}
            </strong>
          </div>
          <div>
            <span>{{ t('最近错误', 'Last error') }}</span>
            <strong>{{ configState?.error || t('无错误', 'No error') }}</strong>
          </div>
        </div>
        <div class="config-actions">
          <button class="btn" type="button" :disabled="!selectedConfig" @click="refreshConfig">
            <RefreshCw />
            {{ t('刷新状态', 'Refresh state') }}
          </button>
          <button class="btn" type="button" :disabled="busy || !inCatalog" @click="openBinding()">
            <Link2 />
            {{ t('绑定设备或分配用户', 'Link device or assign user') }}
          </button>
          <button v-if="currentBinding?.device_only" class="btn danger" type="button" :disabled="busy" @click="removeBinding(currentBinding)">
            {{ t('解除设备关联', 'Unlink device') }}
          </button>
          <button
            class="btn"
            type="button"
            :disabled="busy || !inCatalog"
            @click="action('restart')"
          >
            {{ t('重启配置', 'Restart config') }}
          </button>
          <button
            class="btn primary"
            type="button"
            data-action="start"
            :disabled="busy || !inCatalog || ['idle', 'updating'].includes(configState?.status ?? '')"
            @click="action(configState?.status === 'running' ? 'stop' : 'start')"
          >
            {{ configState?.status === 'running' ? t('停止配置', 'Stop config') : t('启动配置', 'Start config') }}
          </button>
        </div>
      </section>
    </section>
    <AlasConnection v-if="connectionOpen" :initial="initial" :settings="connectionSettings" :has-bindings="!overview || !!overview.assignments.length" @close="initial = connectionOpen = false" @saved="connectionSaved" />
    <AlasRelay v-if="relayOpen" @close="relayOpen = false" />
    <AlasVisibility v-if="menuOpen && overview" :users="overview.users" @close="menuOpen = false" />
    <Dialog v-if="creating" :title="t('创建实例', 'Create instance')" :locked="busy" @close="creating = false">
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <form id="create-instance" class="stack resource-fields" @submit.prevent="createInstance">
        <label>{{ t('实例名称', 'Instance name') }}<input v-model="instance.name" required maxlength="64" /></label>
        <label>{{ t('复制来源', 'Copy from') }}
          <select v-model="instance.source">
            <option value="">{{ t('默认模板', 'Default template') }}</option>
            <option v-for="name in overview?.status.runtime_configs" :key="name" :value="name">{{ name }}</option>
          </select>
        </label>
      </form>
      <template #footer>
        <button class="btn" :disabled="busy" @click="creating = false">{{ t('取消', 'Cancel') }}</button>
        <button class="btn primary" form="create-instance" type="submit" :disabled="busy || !instance.name.trim()">{{ t('创建', 'Create') }}</button>
      </template>
    </Dialog>
    <Dialog v-if="editorConfig !== undefined" :title="editorConfig || 'ReDawnUI'" wide @close="editorConfig = undefined; load()">
      <p v-if="error" role="alert" class="error mb-2">{{ error }}</p>
      <AlasEditor :config="editorConfig" />
      <template #footer>
        <button class="btn" @click="editorConfig = undefined; load()">{{ t('关闭', 'Close') }}</button>
      </template>
    </Dialog>
    <Dialog v-if="bindingOpen" :locked="busy" :title="t('配置关联', 'Config binding')" @close="bindingOpen = false">
      <p v-if="error" role="alert" class="error mb-2">{{ error }}</p>
      <fieldset class="stack resource-fields" :disabled="busy">
        <label>
          {{ editingBinding ? t('用户', 'User') : t('用户（可选）', 'User (optional)') }}
          <select v-model="binding.username" :disabled="editingBinding" @change="binding.grant_view = false">
            <option v-if="!editingBinding" value="">{{ t('仅关联设备，不分配用户', 'Device only, no user grant') }}</option>
            <option
              v-for="user in overview?.users.filter((item) => item.role !== 'admin' || editingBinding) ?? []"
              :key="user.username"
              :value="user.username"
            >
              {{ user.username }}
            </option>
          </select>
        </label>
        <label>
          {{ t('设备', 'Device') }}
          <select v-model="binding.device_id" @change="binding.grant_view = false">
            <option disabled value="">{{ t('请选择设备', 'Select a device') }}</option>
            <option v-for="device in overview?.devices ?? []" :key="device.device_id" :value="device.device_id">
              {{ device.name }}
            </option>
          </select>
        </label>
        <label>
          {{ t('ALAS 配置', 'ALAS config') }}
          <select v-model="binding.config_name" :disabled="editingBinding" @change="selectBoundDevice">
            <option v-for="name in overview?.status.runtime_configs" :key="name" :value="name">{{ name }}</option>
          </select>
        </label>
        <p v-if="!binding.username" class="muted">
          {{ t('仅保存设备关联，不授予用户权限。之后可在这里选择用户。', 'Linking a device grants no user access. You can select a user here later.') }}
        </p>
        <template v-else>
          <label class="check">
            <input v-model="binding.can_run" type="checkbox" />
            {{ t('允许运行', 'Allow run') }}
          </label>
          <label class="check">
            <input v-model="binding.can_edit" type="checkbox" />
            {{ t('允许编辑', 'Allow edit') }}
          </label>
          <label class="check">
            <input v-model="binding.is_default" type="checkbox" />
            {{ t('设为默认配置', 'Set as default') }}
          </label>
          <label v-if="needsView" class="check">
            <input v-model="binding.grant_view" type="checkbox" />
            {{ t('同时授予设备观看权限', 'Also grant device view access') }}
          </label>
        </template>
        <p v-if="conflict" class="error">
          {{ conflict.username === binding.username ? t('已有此关联，请使用编辑关联。', 'This binding exists. Edit it instead.') : t('共享配置必须关联同一台设备。', 'Shared configs must use the same device.') }}
        </p>
      </fieldset>
      <template #footer>
        <button class="btn" :disabled="busy" @click="bindingOpen = false">{{ t('取消', 'Cancel') }}</button>
        <button
          class="btn primary"
          :disabled="!canSaveBinding"
          @click="saveBinding()"
        >
          {{ t('保存关联', 'Save binding') }}
        </button>
      </template>
    </Dialog>
  </section>
</template>

<style scoped>
.page {
  --secondary: color-mix(in srgb, var(--text) 78%, var(--panel));
  --field-bg: color-mix(in srgb, var(--text) 4%, var(--panel));
  --success-bg: color-mix(in srgb, var(--success) 9%, var(--panel));
  gap: 18px;
  font-size: var(--ui-font);
  line-height: 1.45;
}
.page-head,
.actions,
.detail-head,
.detail-head > div,
.detail-head > div + div,
.master header,
.master header h2,
.search,
.list button,
.binding-main,
.binding-main > div,
.binding-card footer,
.config-actions,
.config-facts,
.config-facts > div,
.tabs {
  display: flex;
  align-items: center;
}
.page-head,
.detail-head,
.master header {
  justify-content: space-between;
  gap: 12px;
}
.page-head {
  align-items: flex-start;
  min-height: 58px;
}
.page-head h1 {
  margin: 0;
  font-size: var(--ui-title);
  line-height: 1.2;
  font-weight: 700;
}
.page-head p {
  margin: 7px 0 0;
  color: var(--secondary);
}
.actions .btn {
  padding: 0 12px;
  color: var(--secondary);
  font-weight: var(--ui-weight);
}
.actions .btn svg {
  width: 15px;
  height: 15px;
}
.actions {
  gap: 8px;
  flex-wrap: wrap;
}
.icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  min-height: 38px;
  padding: 7px 11px;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: var(--panel);
  color: var(--text);
  font: inherit;
  text-decoration: none;
  cursor: pointer;
}
.icon-btn svg {
  width: 16px;
  height: 16px;
}
.status-strip {
  display: grid;
  grid-template-columns: 1.35fr 1fr 1fr 1fr 1.3fr;
  gap: 8px;
}
.status-strip > * {
  display: grid;
  align-content: center;
  min-width: 0;
  min-height: 64px;
  padding: 10px 14px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--panel);
  text-align: left;
  overflow-wrap: anywhere;
}
.status-strip button:disabled {
  opacity: 1;
  cursor: default;
}
.status-strip button:enabled strong {
  color: var(--warning);
}
.connection {
  position: relative;
  padding-left: 33px;
}
.connection::before {
  content: '';
  position: absolute;
  left: 14px;
  top: calc(50% - 4.5px);
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: var(--muted);
  box-shadow: 0 0 0 4px var(--hover);
}
.connection.online::before {
  background: var(--success);
  box-shadow: 0 0 0 4px var(--success-bg);
}
.status-strip span {
  color: var(--muted);
  font-size: var(--ui-meta);
}
.status-strip strong {
  margin-top: 2px;
  line-height: 1.35;
}
.tabs {
  flex-wrap: wrap;
  align-self: flex-start;
  max-width: 100%;
  gap: 3px;
  padding: 4px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--panel);
}
.tabs button {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 36px;
  padding: 6px 14px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--secondary);
  font-weight: var(--ui-weight);
}
.tabs button:enabled:hover, .list button:hover, .status-strip button:enabled:hover {
  background: var(--hover);
}
.tabs button[aria-pressed='true'], .tabs button[aria-pressed='true']:hover {
  background: var(--soft);
  color: var(--primary);
}
.tabs b {
  display: grid;
  place-items: center;
  min-width: 20px;
  height: 20px;
  padding: 0 6px;
  border-radius: 99px;
  background: var(--hover);
  font-size: var(--ui-meta);
}
.tabs [aria-pressed='true'] b {
  background: color-mix(in srgb, var(--primary) 8%, var(--soft));
}
.workspace {
  display: grid;
  grid-template-columns: 300px minmax(0, 1fr);
  min-height: 430px;
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: 16px;
  background: var(--panel);
}
.master,
.detail {
  min-width: 0;
}
.master {
  background: var(--field-bg);
  border-right: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.master header {
  padding: 12px 16px;
  flex-wrap: wrap;
  min-height: 60px;
}
.master header h2 {
  margin: 0;
  line-height: 1.4;
}
.master header p {
  margin: 3px 0 0;
  color: var(--secondary);
  font-size: var(--ui-meta);
}
.search {
  gap: 10px;
  margin: 12px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--muted);
  background: var(--field-bg);
}
.search:focus-within {
  border-color: var(--primary);
}
.master .user-filter {
  width: auto;
  max-width: calc(100% - 24px);
  align-self: flex-start;
  margin: 0 12px 12px;
  min-height: 44px;
  padding: 0 8px;
  border: none;
  background-color: var(--field-bg);
}
.user-filter option {
  background: var(--panel);
}
.search svg {
  width: 15px;
  height: 15px;
  flex: none;
}
.search input[type='search'] {
  width: 100%;
  min-width: 0;
  min-height: 36px;
  padding: 0;
  box-shadow: none;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--text);
  font: inherit;
}
.list {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  align-content: start;
  padding: 0 8px 12px;
  max-height: 60vh;
  overflow: auto;
}
.list button {
  width: 100%;
  gap: 12px;
  min-height: 60px;
  padding: 10px 11px;
  border: 0;
  border-radius: 12px;
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.list button[aria-pressed='true'] {
  background: color-mix(in srgb, var(--primary) 9%, var(--field-bg));
}
.list button[aria-pressed='true'] .avatar {
  background: var(--solid);
  color: white;
}
.list button > svg {
  width: 17px;
  height: 17px;
  flex: none;
}
.list button > span {
  display: grid;
  gap: 3px;
  min-width: 0;
  flex: 1;
}
.list button strong, .list button span small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.list button strong {
  font-weight: var(--ui-weight);
  font-size: var(--ui-font);
}
.list button span small {
  color: var(--secondary);
  font-size: var(--ui-meta);
}
.list button small {
  color: var(--muted);
  font-size: var(--ui-meta);
}
.detail {
  padding: 0 24px 24px;
  overflow-wrap: anywhere;
  container-type: inline-size;
}
.detail-head {
  min-height: 78px;
  padding: 14px 0;
  flex-wrap: wrap;
}
.detail-head > div {
  gap: 10px;
  min-width: 0;
}
.detail-head > div + div {
  display: grid;
  gap: 3px;
  flex: 1;
}
.detail-head h2 {
  margin: 0;
  overflow-wrap: anywhere;
  font-size: 18px;
  font-weight: 680;
  line-height: 1.4;
}
.detail-head p {
  margin: 0;
  color: var(--secondary);
  font-size: var(--ui-meta);
}
.avatar, .detail-head .avatar {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  flex: none;
  border-radius: 50%;
  background: var(--hover);
  color: var(--secondary);
  font-weight: 700;
}
.detail-head .avatar {
  width: 42px;
  height: 42px;
  font-size: 16px;
}
.avatar svg {
  width: 19px;
}
.avatar.bot {
  color: var(--primary);
  background: var(--soft);
}
.binding-head {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
  margin: 20px 0 10px;
}
.binding-head h3 {
  font-weight: var(--ui-weight);
}
.binding-head span {
  color: var(--muted);
  font-size: var(--ui-meta);
}
.binding-list {
  border-top: 1px solid var(--border);
}
.binding-card {
  display: grid;
  grid-template-columns: 1.1fr .9fr .9fr 1.2fr;
  align-items: center;
  min-height: 68px;
  gap: 12px;
  padding: 10px 0;
}
.binding-card + .binding-card {
  border-top: 1px solid var(--border);
}
.binding-main {
  min-width: 0;
}
.binding-main > div {
  display: grid;
  gap: 3px;
  min-width: 0;
  flex: 1;
}
.binding-main strong {
  overflow-wrap: anywhere;
}
.binding-main small {
  color: var(--secondary);
  font-size: var(--ui-meta);
}
.permission-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.permission-chips span {
  padding: 3px 9px;
  border-radius: 99px;
  background: var(--soft);
  color: var(--primary);
  font-size: var(--ui-meta);
  font-weight: var(--ui-weight);
}
.binding-card footer {
  gap: 7px;
  justify-content: flex-end;
  flex-wrap: wrap;
}
.binding-card footer .btn {
  padding-inline: 8px;
}
.note {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 16px;
  padding: 15px 16px;
  border-radius: 14px;
  background: var(--success-bg);
  color: var(--success);
  font-size: var(--ui-font);
}
.note svg {
  width: 16px;
  height: 16px;
  flex: none;
}
.config-facts {
  margin: 16px 0;
  align-items: stretch;
  gap: 8px;
  flex-wrap: wrap;
}
.config-facts > div {
  display: grid;
  align-content: start;
  gap: 6px;
  flex: 1 1 130px;
  min-width: 0;
  padding: 12px;
  border-radius: 10px;
  background: var(--hover);
}
.config-facts span {
  color: var(--muted);
  font-size: var(--ui-meta);
}
.config-facts strong {
  overflow-wrap: anywhere;
  font-size: var(--ui-font);
}
.config-actions {
  gap: 8px;
  flex-wrap: wrap;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.empty {
  margin: 0;
  padding: 24px 10px;
  text-align: center;
  color: var(--muted);
  font-size: var(--ui-meta);
}
.error {
  color: var(--danger, #bd3333);
}
.check {
  display: flex;
  align-items: center;
  gap: 8px;
}
.icon-btn {
  width: 36px;
  min-height: 36px;
  padding: 8px;
}
.icon-btn:disabled {
  opacity: 0.5;
}
@container (max-width: 610px) {
  .binding-card {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .binding-card footer, .permission-chips {
    grid-column: 1/-1;
    justify-content: flex-start;
  }
}
@media (max-width: 767px) {
  .page-head {
    align-items: flex-start;
    flex-direction: column;
  }
  .actions {
    width: 100%;
  }
  .status-strip {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .status-strip > :last-child {
    grid-column: 1/-1;
  }
  .tabs button {
    min-height: 44px;
    padding: 6px;
    gap: 4px;
    white-space: normal;
    flex-shrink: 0;
  }
  .workspace {
    grid-template-columns: minmax(0, 1fr);
    min-height: 0;
  }
  .master {
    max-height: 400px;
    border-right: none;
    border-bottom: 1px solid var(--border);
  }
  .detail {
    padding: 0 12px 16px;
  }
  .detail-head {
    align-items: flex-start;
    flex-wrap: wrap;
  }
  .detail-head .btn {
    margin-left: auto;
  }
}
.resource-fields label:not(.check) {
  display: grid;
  gap: 6px;
}
.check {
  display: flex;
  align-items: center;
  gap: 7px;
}
</style>
