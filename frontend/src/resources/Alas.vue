<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import {
  Activity,
  Bot,
  EyeOff,
  ExternalLink,
  Link2,
  RefreshCw,
  Settings,
  UserRound,
} from '@lucide/vue';
import { request } from '../api';
import { saveBinding as writeBinding, grantNotice, type GrantResult } from './grants';
import { errorText, t, toast } from '../app';
import Dialog from '../components/Dialog.vue';
import AlasEditor from './AlasEditor.vue';
import AlasConnection from './AlasConnection.vue';
import AlasVisibility from './AlasVisibility.vue';

interface User {
  username: string;
  role: string;
  is_active?: boolean;
  expires_at?: number | null;
  device_ids: string[];
}
interface Device {
  device_id: string;
  name: string;
  enabled?: boolean;
}
interface Binding {
  username: string;
  config_name: string;
  device_id: string;
  device_name?: string;
  can_run: boolean;
  can_edit: boolean;
  is_default: boolean;
  updated_at?: number;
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
}
interface Overview {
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
const configSearch = ref('');
const selectedUser = ref('');
const selectedConfig = ref('');
const connectionOpen = ref(false);
const bindingOpen = ref(false);
const menuOpen = ref(false);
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
const needsView = computed(() => {
  const user = overview.value?.users.find(item => item.username === binding.value.username);
  return user?.role === 'user' && binding.value.device_id && !user.device_ids.includes(binding.value.device_id);
});
const bindingConflict = computed(() => overview.value?.assignments.find(row =>
  row.config_name.toLowerCase() === binding.value.config_name.toLowerCase() &&
  (row.username === binding.value.username ? !editingBinding.value :
    !!row.device_id && !!binding.value.device_id && row.device_id !== binding.value.device_id),
));
const configBindings = computed(() => overview.value?.assignments.filter(item => item.config_name === selectedConfig.value) ?? []);
const users = computed(() =>
  (overview.value?.users ?? []).filter((user) =>
    user.username.toLocaleLowerCase().includes(userSearch.value.toLocaleLowerCase()),
  ),
);
const configs = computed(() =>
  configNames.value.filter((name) => name.toLocaleLowerCase().includes(configSearch.value.toLocaleLowerCase())),
);
const selected = computed(() => overview.value?.users.find((user) => user.username === selectedUser.value));
const selectedBindings = computed(() =>
  (overview.value?.assignments ?? []).filter((row) => row.username === selectedUser.value),
);
const currentBinding = computed(() =>
  configBindings.value.find(row => row.device_id) ?? configBindings.value[0],
);
const configState = computed(() =>
  overview.value?.status.config_statuses?.find((item) => item.config === selectedConfig.value),
);

// Fetch one authoritative ALAS snapshot and preserve a still-valid selection.
async function load() {
  const oldUser = selectedUser.value;
  const oldConfig = selectedConfig.value;
  loading.value = true;
  error.value = '';
  try {
    const data = await request<Overview>('/api/admin/alas', { query: { overview: '1', refresh: '1' }, timeout: 22000 });
    overview.value = data;
    selectedUser.value = data.users.some((user) => user.username === oldUser)
      ? oldUser
      : (data.users[0]?.username ?? '');
    const available = configNames.value;
    selectedConfig.value = [oldConfig, data.status.config].find(name => available.includes(name)) ?? available[0] ?? '';
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    loading.value = false;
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

// Start a new binding form from the chosen user and config row.
function openBinding(item?: Binding) {
  error.value = '';
  editingBinding.value = !!item;
  binding.value = item
    ? { ...item, grant_view: false }
    : {
        username: selected.value?.role === 'user' ? selectedUser.value : overview.value?.users.find(user => user.role === 'user')?.username ?? '',
        config_name: inCatalog.value ? selectedConfig.value : overview.value?.status.runtime_configs[0] ?? '',
        device_id: inCatalog.value ? currentBinding.value?.device_id ?? '' : '',
        can_run: true,
        can_edit: true,
        is_default: false,
        grant_view: false,
      };
  bindingOpen.value = true;
}

// Save a grant and repeat only an explicitly confirmed binding move.
async function saveBinding() {
  busy.value = true;
  try {
    const result = await writeBinding({
        username: binding.value.username,
        config_name: binding.value.config_name,
        device_id: binding.value.device_id,
        can_run: binding.value.can_run,
        can_edit: binding.value.can_edit,
        is_default: binding.value.is_default,
        grant_view: !!needsView.value && binding.value.grant_view,
    });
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

// Remove one user's binding through the same permission endpoint.
async function removeBinding(item: Binding) {
  if (!window.confirm(t(`确定解除「${item.config_name}」与 ${item.username} 的关联？`, 'Remove this config binding?')))
    return;
  try {
    const result = await request<GrantResult>('/api/admin/alas/permissions', {
      method: 'PUT',
      body: { username: item.username, config_name: item.config_name, enabled: false },
    });
    grantNotice(result, t('关联已解除', 'Binding removed'));
    await load();
  } catch (reason) {
    error.value = errorText(reason);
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

onMounted(async () => {
  await load();
  if (!overview.value || overview.value.settings.token_set) return;
  try {
    const setup = await request<{ initial: boolean }>('/api/admin/alas/setup');
    if (setup.initial && !connectionOpen.value) initial.value = connectionOpen.value = true;
  } catch (reason) {
    error.value = errorText(reason);
  }
});
onBeforeUnmount(() => {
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
        <button class="btn" :disabled="!overview?.settings.enabled" @click="editorConfig = ''">
          <ExternalLink />
          {{ t('原生 WebUI', 'Native WebUI') }}
        </button>
        <button class="btn" :disabled="!overview?.settings.enabled" @click="instance = { name: '', source: '' }; error = ''; creating = true">
          {{ t('创建实例', 'Create instance') }}
        </button>
        <button
          class="btn"
          type="button"
          :disabled="!overview?.settings.enabled"
          @click="menuOpen = true"
        >
          <EyeOff />
          {{ t('任务可见性', 'Task visibility') }}
        </button>
        <button class="btn" type="button" :disabled="!overview" @click="connectionOpen = true">
          <Settings />
          {{ t('连接设置', 'Connection') }}
        </button>
      </div>
    </header>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <section v-if="overview" class="status-strip" aria-label="ALAS 状态摘要">
      <div>
        <span>{{ t('WebUI', 'WebUI') }}</span>
        <strong>{{ overview.status.connection_state || t('未检查', 'Unchecked') }}</strong>
      </div>
      <div>
        <span>{{ t('服务', 'Service') }}</span>
        <strong>{{ overview.settings.enabled ? t('已启用', 'Enabled') : t('已停用', 'Disabled') }}</strong>
      </div>
      <div>
        <span>{{ t('配置', 'Configs') }}</span>
        <strong>{{ configNames.length }}</strong>
      </div>
      <div>
        <span>{{ t('关联', 'Bindings') }}</span>
        <strong>{{ overview.assignments.length }}</strong>
      </div>
      <div>
        <span>{{ t('最近检查', 'Last check') }}</span>
        <strong>
          {{ overview.status.checked_at ? new Date(overview.status.checked_at * 1000).toLocaleString() : '—' }}
        </strong>
      </div>
    </section>
    <nav class="tabs" aria-label="ALAS 管理视图">
      <button :aria-pressed="tab === 'users'" @click="tab = 'users'">
        {{ t('用户与归属', 'Users and bindings') }}
        <b>{{ overview?.users.length ?? 0 }}</b>
      </button>
      <button :aria-pressed="tab === 'configs'" @click="tab = 'configs'">
        {{ t('配置目录', 'Config catalog') }}
        <b>{{ configNames.length }}</b>
      </button>
    </nav>
    <section v-if="tab === 'users'" class="workspace">
      <aside class="master">
        <header>
          <h2>{{ t('用户', 'Users') }}</h2>
          <span>{{ users.length }}</span>
        </header>
        <label class="search">
          <UserRound />
          <input v-model="userSearch" type="search" :placeholder="t('搜索用户名', 'Search users')" />
        </label>
        <div class="list">
          <button
            v-for="user in users"
            :key="user.username"
            type="button"
            :aria-pressed="selectedUser === user.username"
            @click="selectedUser = user.username"
          >
            <UserRound />
            <span>
              <strong>{{ user.username }}</strong>
              <small>
                {{ user.role === 'admin' ? t('管理员', 'Administrator') : t('普通用户', 'User') }}
              </small>
            </span>
            <small>
              {{ overview?.assignments.filter((row) => row.username === user.username).length ?? 0 }}
            </small>
          </button>
          <p v-if="!users.length" class="empty">{{ t('没有匹配用户', 'No matching users') }}</p>
        </div>
      </aside>
      <section class="detail">
        <header class="detail-head">
          <div class="avatar"><UserRound /></div>
          <div>
            <h2>{{ selectedUser || t('请选择用户', 'Select a user') }}</h2>
            <p>
              {{
                selected?.role === 'admin'
                  ? t('管理员自动拥有全部 ALAS 权限', 'Administrators have access to all ALAS configs')
                  : t('配置绑定与运行权限', 'Config bindings and runtime access')
              }}
            </p>
          </div>
          <button
            class="btn primary"
            type="button"
            :disabled="!selected || selected?.role === 'admin' || !overview?.status.runtime_configs.length"
            @click="openBinding()"
          >
            <Link2 />
            {{ t('新增关联', 'Add binding') }}
          </button>
        </header>
        <div v-if="selected?.role === 'admin'" class="note">
          {{ t('管理员无需单独建立 ALAS 配置关联。', 'Administrators do not need individual ALAS bindings.') }}
        </div>
        <div class="binding-list">
          <article v-for="item in selectedBindings" :key="item.config_name" class="binding-card">
            <div class="binding-main">
              <Bot />
              <div>
                <strong>{{ item.config_name }}</strong>
                <small>
                  {{
                    item.device_name ||
                    overview?.devices.find((device) => device.device_id === item.device_id)?.name ||
                    t('设备未绑定', 'No device bound')
                  }}
                </small>
              </div>
              <span class="badge">{{ item.is_default ? t('默认', 'Default') : '' }}</span>
            </div>
            <div class="permission-chips">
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
          <p v-if="!selectedBindings.length" class="empty">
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
            <strong>{{ configState?.task || '—' }}</strong>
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
          <button class="btn" type="button" :disabled="!inCatalog" @click="openBinding()">
            <Link2 />
            {{ t('分配配置', 'Assign config') }}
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
    <AlasConnection v-if="connectionOpen && overview" :initial="initial" :settings="overview.settings" :has-bindings="!!overview.assignments.length" @close="initial = connectionOpen = false" @saved="initial = connectionOpen = false; load()" />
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
          {{ t('用户', 'User') }}
          <select v-model="binding.username" :disabled="editingBinding" @change="binding.grant_view = false">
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
          <select v-model="binding.config_name" :disabled="editingBinding">
            <option v-for="name in overview?.status.runtime_configs" :key="name" :value="name">{{ name }}</option>
          </select>
        </label>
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
        <p v-if="bindingConflict" class="error">
          {{ bindingConflict.username === binding.username ? t('已有此关联，请使用编辑关联。', 'This binding exists. Edit it instead.') : t('共享配置必须关联同一台设备。', 'Shared configs must use the same device.') }}
        </p>
      </fieldset>
      <template #footer>
        <button class="btn" :disabled="busy" @click="bindingOpen = false">{{ t('取消', 'Cancel') }}</button>
        <button
          class="btn primary"
          :disabled="busy || !!bindingConflict || !binding.username || !binding.config_name || !binding.device_id || (!!needsView && !binding.grant_view)"
          @click="saveBinding()"
        >
          {{ t('保存关联', 'Save binding') }}
        </button>
      </template>
    </Dialog>
  </section>
</template>

<style scoped>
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
.status-strip,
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
.page-head h1 {
  margin: 0;
  font-size: 22px;
}
.page-head p {
  margin: 5px 0 0;
  color: var(--muted);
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
  gap: 8px;
  flex-wrap: wrap;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 13px;
  background: var(--panel);
}
.status-strip > div {
  display: grid;
  gap: 4px;
  flex: 1 1 110px;
  padding: 4px 8px;
}
.status-strip span,
.status-strip strong {
  font-size: 12px;
}
.status-strip span {
  color: var(--muted);
}
.tabs {
  gap: 6px;
  border-bottom: 1px solid var(--border);
}
.tabs button {
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 42px;
  padding: 0 12px;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--muted);
  font: inherit;
  cursor: pointer;
}
.tabs button[aria-pressed='true'] {
  border-bottom-color: var(--primary);
  color: var(--primary);
}
.tabs b {
  display: grid;
  place-items: center;
  min-width: 20px;
  padding: 2px 5px;
  border-radius: 99px;
  background: var(--hover);
  font-size: 10px;
}
.workspace {
  display: grid;
  grid-template-columns: minmax(240px, 0.8fr) minmax(0, 1.7fr);
  gap: 13px;
  min-height: 420px;
}
.master,
.detail {
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: 14px;
  background: var(--panel);
}
.master {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}
.master header {
  padding: 14px 15px;
}
.master header h2 {
  margin: 0;
  font-size: 15px;
}
.master header > span {
  color: var(--muted);
  font-size: 12px;
}
.search {
  gap: 8px;
  margin: 0 12px 10px;
  padding: 0 9px;
  border: 1px solid var(--border);
  border-radius: 9px;
  color: var(--muted);
}
.search svg {
  width: 15px;
  height: 15px;
  flex: none;
}
.search input {
  width: 100%;
  min-width: 0;
  height: 36px;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--text);
  font: inherit;
}
.list {
  display: grid;
  align-content: start;
  gap: 3px;
  padding: 0 8px 10px;
  overflow: auto;
}
.list button {
  width: 100%;
  gap: 9px;
  padding: 10px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.list button[aria-pressed='true'] {
  background: var(--soft, var(--hover));
  color: var(--primary);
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
.list button strong {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}
.list button small {
  color: var(--muted);
  font-size: 11px;
}
.detail {
  display: grid;
  align-content: start;
  gap: 18px;
  padding: 18px;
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
}
.detail-head p {
  margin: 0;
  color: var(--muted);
  font-size: 12px;
}
.avatar {
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  flex: none;
  border-radius: 12px;
  background: var(--soft, var(--hover));
  color: var(--primary);
}
.avatar svg {
  width: 19px;
}
.avatar.bot {
  color: #7455c4;
}
.binding-list {
  display: grid;
  gap: 9px;
}
.binding-card {
  display: grid;
  gap: 10px;
  padding: 13px;
  border: 1px solid var(--border);
  border-radius: 11px;
}
.binding-main {
  gap: 10px;
  min-width: 0;
}
.binding-main > svg {
  width: 18px;
  height: 18px;
  color: var(--primary);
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
  color: var(--muted);
  font-size: 11px;
}
.badge {
  color: var(--primary);
  font-size: 11px;
}
.permission-chips {
  display: flex;
  gap: 6px;
}
.permission-chips span {
  padding: 4px 7px;
  border-radius: 99px;
  background: var(--hover);
  color: var(--muted);
  font-size: 10px;
}
.binding-card footer {
  gap: 7px;
  flex-wrap: wrap;
}
.note,
.muted {
  padding: 12px;
  border-radius: 9px;
  background: var(--hover);
  color: var(--muted);
  font-size: 12px;
}
.config-facts {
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
  font-size: 11px;
}
.config-facts strong {
  overflow-wrap: anywhere;
  font-size: 13px;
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
  font-size: 12px;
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
.muted {
  margin: 0;
}
.muted svg {
  width: 14px;
  vertical-align: middle;
}
@media (max-width: 740px) {
  .page-head {
    align-items: flex-start;
    flex-direction: column;
  }
  .actions {
    width: 100%;
  }
  .workspace {
    grid-template-columns: 1fr;
  }
  .master {
    max-height: 360px;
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
