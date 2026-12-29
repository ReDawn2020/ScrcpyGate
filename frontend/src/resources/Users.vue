<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { KeyRound, Pencil, Plus, RefreshCw, Search, Shield, Trash2, Smartphone, Bot, UsersRound } from '@lucide/vue';
import { request } from '../api';
import { dateTime, errorText, t, toast } from '../app';
import Dialog from '../components/Dialog.vue';
import UserGrants from './UserGrants.vue';
import { grantNotice, type GrantResult } from './grants';

interface User {
  username: string;
  role: 'admin' | 'user';
  enabled: boolean;
  expires_at: number | null;
  alas_visible: boolean;
  must_change_password: boolean | number;
  password_reminder_pending: boolean | number;
  qq?: string;
  is_active?: boolean;
  expiration_state?: string;
  last_login_at?: number;
  last_login_ip?: string;
}
interface DeviceGrant {
  username: string;
  device_id: string;
  public_device_id?: string;
  assigned: boolean;
  can_view: boolean;
  can_control: boolean;
  device_enabled: boolean;
  effective: boolean;
}
interface Binding {
  device_only?: boolean;
  username?: string;
  config_name: string;
  device_id: string;
  can_run: boolean;
  can_edit: boolean;
  is_default: boolean;
  grant_view?: boolean;
  updated_at?: number;
}
const users = ref<User[]>([]);
const devices = ref<Array<{ device_id: string; name: string; enabled: boolean }>>([]);
const grants = ref<DeviceGrant[]>([]);
const bindings = ref<Binding[]>([]);
const configCatalog = ref<string[]>([]);
const bindingsAvailable = ref(false);
const permanent = ref(false);
const loading = ref(false);
const busy = ref(false);
const error = ref('');
const search = ref('');
const editor = ref(false);
const permissionsOpen = ref(false);
const selectedUser = ref('');
const editingUsername = ref<string>();
const currentPassword = ref('');
const permissionDraft = ref<{ grants: Pick<DeviceGrant, 'device_id' | 'can_view' | 'can_control'>[]; bindings: Binding[] }>();
const deletingUser = ref<User>();
const deletePassword = ref('');
const form = ref({
  username: '',
  role: 'user' as 'admin' | 'user',
  password: '',
  qq: '',
  enabled: true,
  must_change_password: false,
  alas_visible: true,
  expires_at: '',
});
const role = ref('');
const scope = ref('all');
const filters = computed<Record<string, string>>(() => ({
  all: t('全部', 'All'), normal: t('正常', 'Active'), expiring: t('即将到期', 'Expiring'),
  expired: t('已到期', 'Expired'), disabled: t('已停用', 'Disabled'), unassigned: t('未授权设备', 'No devices'),
}));
// Index the permission snapshot once. Filtering never needs another API read.
const cards = computed(() => {
  const byDevice = new Map(devices.value.map(d => [d.device_id, d.name]));
  const index = new Map(users.value.map(user => [user.username, { user, screens: [] as string[], profiles: [] as string[] }]));
  for (const grant of grants.value) {
    if (!grant.can_view) continue;
    const id = grant.public_device_id || grant.device_id;
    index.get(grant.username)?.screens.push(byDevice.get(id) || byDevice.get(grant.device_id) || id);
  }
  for (const binding of bindings.value) {
    if (binding.username) index.get(binding.username)?.profiles.push(binding.config_name);
  }
  return Array.from(index.values(), ({user, screens, profiles}) => ({
    user, screens: screens.join('、'), profiles: profiles.join('、'),
    status: !user.enabled ? 'disabled' : user.expiration_state === 'expired' || user.is_active === false ? 'expired'
      : user.expiration_state === 'expiring' ? 'expiring' : 'normal',
  }));
});
const matches = computed(() => {
  const query = search.value.trim().toLowerCase();
  return cards.value.filter(({user, screens, profiles}) => (!role.value || user.role === role.value) &&
    (!query || [user.username, user.qq, screens, profiles].some(v => v?.toLowerCase().includes(query))));
});
const count = computed(() => {
  const totals: Record<string, number> = { all: matches.value.length, unassigned: 0 };
  for (const {user, status, screens} of matches.value) {
    totals[status] = (totals[status] || 0) + 1;
    if (!screens && user.role !== 'admin') totals.unassigned++;
  }
  return totals;
});
const visibleUsers = computed(() => matches.value.filter(({user, status, screens}) =>
  scope.value === 'all' || status === scope.value || (scope.value === 'unassigned' && !screens && user.role !== 'admin')));
const selected = computed(() => users.value.find((user) => user.username === selectedUser.value));
const selectedGrants = computed(() => permissionDraft.value?.grants ?? []);
const selectedBindings = computed(() => permissionDraft.value?.bindings ?? []);
const boundDevices = computed(() => new Map(
  bindings.value.filter(row => row.device_only).map(row => [row.config_name.toLowerCase(), row.device_id]),
));
const configNames = computed(() => [
  ...new Set([...configCatalog.value, ...bindings.value.map((binding) => binding.config_name)]),
]);

// Removing and reselecting a binding to move it must not upgrade read-only access.
watch(() => selectedBindings.value.length, () => {
  if (!permissionsOpen.value) return;
  for (const item of selectedBindings.value) {
    if (item.username) continue;
    const original = bindings.value.find(row => row.username === selectedUser.value && row.config_name === item.config_name);
    if (original) Object.assign(item, { username: original.username, can_run: original.can_run, can_edit: original.can_edit });
  }
}, { flush: 'sync' });

function readPermissions() {
  return request<{
    users: User[];
    devices: Array<{ device_id: string; public_id?: string; name: string; enabled: boolean }>;
    permissions: DeviceGrant[];
  }>('/api/admin/permissions');
}
function readBindings() {
  return request<{ assignments: Binding[] }>('/api/admin/alas/permissions');
}

// The device matrix includes the complete account projection; ALAS reads are optional.
async function load() {
  loading.value = true;
  error.value = '';
  try {
    const [accounts, alasResult, catalogResult] = await Promise.allSettled([
      readPermissions(),
      readBindings(),
      request<{ configs: string[] }>('/api/admin/alas/configs'),
    ]);
    if (accounts.status === 'rejected') throw accounts.reason;
    const permissions = accounts.value;
    users.value = permissions.users.map((user) => ({
      ...user,
      must_change_password: Boolean(user.must_change_password),
      password_reminder_pending: Boolean(user.password_reminder_pending),
    }));
    devices.value = (permissions.devices ?? []).map(item => ({ ...item, device_id: item.public_id || item.device_id }));
    grants.value = permissions.permissions ?? [];
    bindingsAvailable.value = alasResult.status === 'fulfilled' && Array.isArray(alasResult.value.assignments);
    bindings.value = alasResult.status === 'fulfilled' ? (alasResult.value.assignments ?? []) : [];
    configCatalog.value = catalogResult.status === 'fulfilled' ? (catalogResult.value.configs ?? []) : [];
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    loading.value = false;
  }
}

// Initialize the account form without carrying values from a prior edit.
function editUser(user?: User) {
  error.value = '';
  permanent.value = !!user && user.expires_at == null;
  permissionDraft.value = user ? undefined : draftFor('');
  editingUsername.value = user?.username;
  form.value = user
    ? {
        username: user.username,
        role: user.role,
        password: '',
        qq: user.qq ?? '',
        enabled: user.enabled,
        must_change_password: Boolean(user.must_change_password),
        alas_visible: user.alas_visible,
        expires_at: user.expires_at == null ? '' : localExpiry(user.expires_at),
      }
    : {
        username: '',
        role: 'user',
        password: '',
        qq: '',
        enabled: true,
        must_change_password: false,
        alas_visible: true,
        expires_at: '',
      };
  currentPassword.value = '';
  editor.value = true;
}

// Format Unix seconds for the browser's local datetime input.
function localExpiry(seconds: number) {
  const value = new Date(seconds * 1000);
  return new Date(value.getTime() - value.getTimezoneOffset() * 60000).toISOString().slice(0, 19);
}

// Save account fields using Go's Unix-second expiration contract.
async function saveUser() {
  if (busy.value) return;
  const username = form.value.username.trim();
  if (
    !editingUsername.value &&
    users.value.some((user) => user.username.toLocaleLowerCase() === username.toLocaleLowerCase())
  ) {
    error.value = t('该用户名已存在，请选择其他名称。', 'That username already exists. Choose another name.');
    return;
  }
  if (!permanent.value && !form.value.expires_at) {
    error.value = t('请选择到期时间或勾选永久有效。', 'Select an expiration time or choose permanent access.');
    return;
  }
  const initialGrants = !editingUsername.value && form.value.role === 'user' &&
    (selectedGrants.value.some(item => item.can_view) || selectedBindings.value.length > 0);
  if (initialGrants && !validGrants()) return;
  const grantsToSave = initialGrants ? permissionBody() : undefined;
  busy.value = true;
  const original = users.value.find(user => user.username === editingUsername.value)?.expires_at;
  const body: Record<string, unknown> = {
    username,
    role: form.value.role,
    enabled: form.value.enabled,
    must_change_password: form.value.must_change_password,
    alas_visible: form.value.alas_visible,
    expires_at: permanent.value ? null : original != null && form.value.expires_at === localExpiry(original)
      ? original : Math.floor(new Date(form.value.expires_at).valueOf() / 1000),
    qq: form.value.qq.trim(),
  };
  if (form.value.password) body.password = form.value.password;
  if (currentPassword.value) body.current_password = currentPassword.value;
  try {
    let result = await request<GrantResult>('/api/admin/users', { method: 'PUT', body });
    editor.value = false;
    if (grantsToSave) {
      try {
        result = await writePermissions(username, grantsToSave);
      } catch (reason) {
        await load();
        error.value = `${t('账户已创建，权限保存失败', 'Account created, but access was not saved')}: ${errorText(reason)}`;
        return;
      }
    }
    await load();
    grantNotice(result, t('账户已保存', 'Account saved'));
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

// Remove an account only after the administrator supplies their current password.
function removeUser(user: User) {
  error.value = '';
  deletingUser.value = user;
  deletePassword.value = '';
}

// Confirm account deletion with the current administrator password required by Go.
async function confirmRemoveUser() {
  if (!deletingUser.value || !deletePassword.value || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    await request(`/api/admin/users/${encodeURIComponent(deletingUser.value.username)}`, {
      method: 'DELETE',
      body: { current_password: deletePassword.value },
    });
    const username = deletingUser.value.username;
    users.value = users.value.filter(item => item.username !== username);
    deletingUser.value = undefined;
    await load();
    toast(t('账户已删除', 'Account deleted'), 'success');
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    deletePassword.value = '';
    busy.value = false;
  }
}

// Ask the server to mark an account for the existing password reminder flow.
async function remind(user: User) {
  try {
    await request(`/api/admin/users/${encodeURIComponent(user.username)}/password-reminder`, {
      method: 'POST',
      body: {},
    });
    await load();
    toast(t('已发送改密提醒', 'Password reminder sent'), 'success');
  } catch (reason) {
    error.value = errorText(reason);
  }
}

// Open a fresh permission snapshot for the selected non-administrator account.
function draftFor(username: string) {
  const rows = new Map(grants.value.filter(grant => grant.username === username).map(grant => [grant.public_device_id || grant.device_id, grant]));
  return {
    grants: devices.value.map(({ device_id }) => ({ device_id, can_view: !!rows.get(device_id)?.can_view, can_control: !!rows.get(device_id)?.can_control })),
    bindings: bindings.value.filter(binding => !!username && binding.username === username).map((binding) => ({ ...binding })),
  };
}
function openPermissions(user: User) {
  error.value = '';
  selectedUser.value = user.username;
  permissionDraft.value = draftFor(user.username);
  permissionsOpen.value = true;
}

// Discard unsaved permission edits when the dialog is dismissed.
function cancelPermissions() {
  permissionDraft.value = undefined;
  permissionsOpen.value = false;
}

function validGrants() {
  for (const item of selectedBindings.value) {
    if (!item.device_id && !item.username) {
      error.value = `${item.config_name}: ${t('请选择设备', 'Select a device')}`;
      return false;
    }
    if (item.device_id && !item.grant_view && !selectedGrants.value.some(grant => grant.device_id === item.device_id && grant.can_view)) {
      error.value = `${item.config_name}: ${t('请授予设备观看权限。', 'Grant device view access.')}`;
      return false;
    }
  }
  return true;
}

// The server replaces all submitted bindings; omit the entire field if its read failed.
function permissionBody() {
  const device_permissions = selectedGrants.value.filter(grant => grant.can_view).map(grant => ({ ...grant }));
  if (!bindingsAvailable.value) return { device_permissions };
  const alas_assignments = selectedBindings.value.map(binding => ({
    config_name: binding.config_name,
    device_id: binding.device_id || null,
    can_run: binding.can_run,
    can_edit: binding.can_edit,
    is_default: binding.is_default,
    grant_view: binding.grant_view === true,
  }));
  return { device_permissions, alas_assignments };
}

function writePermissions(username: string, body: ReturnType<typeof permissionBody>) {
  return request<GrantResult>(`/api/admin/users/${encodeURIComponent(username)}/permissions`, { method: 'PUT', body });
}

// Compare stored grants, not transient effective access or other accounts' changes.
function grantSnapshot(username: string, rows: DeviceGrant[], assignments: Binding[]) {
  const devices = rows.filter(row => row.username === username && row.can_view)
    .map(row => [row.public_device_id || row.device_id, row.can_control]).sort();
  const configs = assignments.filter(row => row.username === username)
    .map(row => [row.config_name, row.device_id, row.can_run, row.can_edit, row.is_default]).sort();
  return JSON.stringify([devices, configs]);
}

async function savePermissions() {
  if (busy.value || !selected.value || !validGrants()) return;
  busy.value = true;
  try {
    const username = selected.value.username;
    const body = permissionBody();
    const original = grantSnapshot(username, grants.value, bindings.value);
    // Matrix PUT replaces every supplied row. Refuse stale drafts before the atomic write.
    const [matrix, alas] = await Promise.all([readPermissions(), body.alas_assignments ? readBindings() : null]);
    if (!matrix.users.some(user => user.username === username && user.role === 'user') ||
        (body.alas_assignments && !Array.isArray(alas?.assignments)) ||
        original !== grantSnapshot(username, matrix.permissions, alas?.assignments ?? [])) {
      error.value = t('该用户的权限已变更，请取消并刷新后重试。', 'Access changed. Cancel and refresh before retrying.');
      return;
    }
    const result = await writePermissions(username, body);
    permissionsOpen.value = false;
    permissionDraft.value = undefined;
    await load();
    grantNotice(result, t('访问权限已保存', 'Access grants saved'));
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

onMounted(load);
</script>

<template>
  <section class="page">
    <header class="page-head">
      <div>
        <h1>{{ t('用户与权限', 'Users & permissions') }}</h1>
        <p>{{ t('维护账户、有效期和设备访问权限', 'Manage accounts, expiry, and device access') }}</p>
      </div>
      <div class="actions">
        <button class="btn" type="button" :disabled="loading" @click="load">
          <RefreshCw />
          {{ t('刷新', 'Refresh') }}
        </button>
        <button class="btn primary" type="button" :disabled="busy || loading" @click="editUser()">
          <Plus />
          {{ t('添加用户', 'Add user') }}
        </button>
      </div>
    </header>
    <div class="toolbar">
      <label class="search"><Search /><input v-model="search" type="search" :placeholder="t('用户、QQ、设备名或 ALAS', 'User, QQ, device or ALAS')" /></label>
      <select v-model="role" :aria-label="t('角色', 'Role')">
        <option value="">{{ t('全部角色', 'All roles') }}</option>
        <option value="admin">{{ t('管理员', 'Administrator') }}</option>
        <option value="user">{{ t('普通用户', 'User') }}</option>
      </select>
    </div>
    <div class="tabs"><button v-for="(name, key) in filters" :key="key" :aria-pressed="scope === key" @click="scope = key">{{ name }} {{ count[key] || 0 }}</button></div>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <div v-if="loading && !users.length" class="empty">{{ t('正在加载账户…', 'Loading accounts…') }}</div>
    <div v-else-if="!visibleUsers.length" class="empty">
      <UsersRound />
      <strong>
        {{ users.length ? t('没有匹配的账户', 'No matching accounts') : t('暂无用户账户', 'No user accounts') }}
      </strong>
    </div>
    <section v-else class="user-grid" aria-label="用户账户列表">
      <article v-for="{user, status, screens, profiles} in visibleUsers" :key="user.username" class="card user-card">
        <div class="identity">
          <span class="avatar">{{ user.username.slice(0, 1) }}</span>
          <h2 class="truncate">{{ user.username }}</h2>
          <button class="btn icon ml-auto" type="button" data-action="edit" :aria-label="t('编辑', 'Edit')" @click="editUser(user)"><Pencil /></button>
        </div>
        <div class="actions">
          <span class="tag">{{ user.role === 'admin' ? t('管理员', 'Administrator') : t('普通用户', 'User') }}</span>
          <span class="tag" :class="status === 'normal' ? 'success' : status === 'expiring' ? 'warning' : 'danger'">{{ filters[status] }}</span>
          <small class="muted">{{ user.expires_at ? dateTime(user.expires_at) : t('长期有效', 'No expiration') }}</small>
        </div>
        <dl>
          <dt><Smartphone />{{ t('设备', 'Devices') }}</dt>
          <dd>{{ user.role === 'admin' ? t('全部设备', 'All devices') : screens || '—' }}</dd>
          <dt><Bot /> ALAS</dt>
          <dd>{{ user.role === 'admin' ? t('全部 ALAS 配置', 'All ALAS profiles') : profiles || '—' }}</dd>
        </dl>
        <div v-if="user.must_change_password || user.password_reminder_pending" class="notice">
          {{
            user.must_change_password
              ? t('下次登录必须修改密码', 'Password change required')
              : t('改密提醒待处理', 'Password reminder pending')
          }}
        </div>
        <footer>
          <button v-if="user.role !== 'admin'" class="btn" type="button" :disabled="loading || busy" @click="openPermissions(user)">
            <Shield />
            {{ t('权限', 'Access') }}
          </button>
          <details>
            <summary>{{ t('更多', 'More') }}</summary>
            <small class="muted block">{{ t('最近登录', 'Last login') }} · {{ user.last_login_at ? dateTime(user.last_login_at) : '—' }}</small>
          <button class="btn" type="button" @click="remind(user)">
            <KeyRound />
            {{ t('提醒改密', 'Remind') }}
          </button>
          <button class="btn danger" type="button" @click="removeUser(user)">
            <Trash2 />
            {{ t('删除', 'Delete') }}
          </button>
          </details>
        </footer>
      </article>
    </section>
    <Dialog
      v-if="editor"
      :locked="busy"
      :title="editingUsername ? t('编辑账户', 'Edit account') : t('添加账户', 'Add account')"
      @close="editor = false"
    >
      <p v-if="error" role="alert" class="error mb-2">{{ error }}</p>
      <form id="user-form" class="account-form" @submit.prevent="saveUser">
        <label>
          {{ t('用户名', 'Username') }}
          <input
            v-model="form.username"
            required
            maxlength="64"
            autocomplete="username"
            :disabled="!!editingUsername"
          />
        </label>
        <label>
          {{ t('角色', 'Role') }}
          <select v-model="form.role" name="role">
            <option value="user">{{ t('普通用户', 'User') }}</option>
            <option value="admin">{{ t('管理员', 'Administrator') }}</option>
          </select>
        </label>
        <label>
          {{ t('新密码', 'Password') }}
          <input v-model="form.password" :required="!editingUsername" type="password" autocomplete="new-password" />
        </label>
        <label v-if="editingUsername && form.password">
          {{ t('当前管理员密码', 'Current administrator password') }}
          <input v-model="currentPassword" required type="password" autocomplete="current-password" />
        </label>
        <label>
          {{ t('QQ 号码（可选）', 'QQ number (optional)') }}
          <input v-model="form.qq" inputmode="numeric" pattern="[0-9]{5,15}" />
        </label>
        <label>
          {{ t('账户到期时间', 'Account expiry') }}
          <input v-model="form.expires_at" type="datetime-local" step="1" :disabled="permanent" :required="!permanent" />
        </label>
        <label class="check">
          <input v-model="form.enabled" type="checkbox" />
          {{ t('启用账户', 'Enable account') }}
        </label>
        <label class="check">
          <input v-model="form.must_change_password" type="checkbox" />
          {{ t('要求下次登录修改密码', 'Require password change at next login') }}
        </label>
        <label class="check">
          <input v-model="form.alas_visible" type="checkbox" />
          {{ t('在工作台显示 ALAS', 'Show ALAS in workbench') }}
        </label>
        <label class="check"><input v-model="permanent" type="checkbox" /> {{ t('永久有效', 'Permanent access') }}</label>
        <details v-if="!editingUsername && form.role === 'user' && permissionDraft">
          <summary>{{ t('初始访问权限', 'Initial access grants') }}</summary>
          <UserGrants v-bind="permissionDraft" :devices="devices" :configs="configNames" :bound-devices="boundDevices" :available="bindingsAvailable" />
        </details>
      </form>
      <template #footer>
        <button class="btn" type="button" :disabled="busy" @click="editor = false">{{ t('取消', 'Cancel') }}</button>
        <button class="btn primary" type="submit" form="user-form" :disabled="busy">
          {{ t('保存', 'Save') }}
        </button>
      </template>
    </Dialog>
    <Dialog
      v-if="permissionsOpen"
      :locked="busy"
      :title="`${t('访问权限', 'Access grants')} · ${selectedUser}`"
      wide
      @close="cancelPermissions"
    >
      <p v-if="error" role="alert" class="error mb-2">{{ error }}</p>
      <div :inert="busy">
        <UserGrants v-if="permissionDraft" v-bind="permissionDraft" :devices="devices" :configs="configNames" :bound-devices="boundDevices" :available="bindingsAvailable" />
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="busy" @click="cancelPermissions">{{ t('取消', 'Cancel') }}</button>
        <button class="btn primary" :disabled="busy" @click="savePermissions">
          {{ t('保存权限', 'Save access') }}
        </button>
      </template>
    </Dialog>
    <Dialog
      v-if="deletingUser"
      :locked="busy"
      :title="t('确认删除账户', 'Confirm account deletion')"
      @close="deletingUser = undefined; deletePassword = ''"
    >
      <p v-if="error" role="alert" class="error mb-2">{{ error }}</p>
      <p>
        {{
          t(`确定删除账户「${deletingUser.username}」？此操作不可撤销。`, 'This account will be deleted permanently.')
        }}
      </p>
      <label class="delete-password">
        {{ t('当前管理员密码', 'Current administrator password') }}
        <input v-model="deletePassword" :disabled="busy" type="password" autocomplete="current-password" />
      </label>
      <template #footer>
        <button class="btn" type="button" :disabled="busy" @click="deletingUser = undefined; deletePassword = ''">{{ t('取消', 'Cancel') }}</button>
        <button class="btn danger" type="button" :disabled="busy || !deletePassword" @click="confirmRemoveUser">
          {{ busy ? t('删除中…', 'Deleting…') : t('确认删除', 'Delete account') }}
        </button>
      </template>
    </Dialog>
  </section>
</template>

<style scoped>
.search, .identity, dt, .user-card footer { display: flex; align-items: center; gap: 8px; }
.search { flex: 1; max-width: 350px; min-width: 185px; padding: 0 10px; background: var(--segment); border-radius: 9px; }
.search input[type='search'] { background: transparent; border: none; padding-inline: 0; }
.user-grid { display: grid; grid-template-columns: repeat(auto-fill,minmax(min(100%, 310px),1fr)); gap: 12px; align-items: start; }
.user-card { display: grid; gap: 12px; padding: 14px; }
.identity { min-width: 0; }
.identity h2 { font-size: var(--ui-section); }
.avatar { display: grid; place-items: center; width: 32px; height: 32px; flex: none; border-radius: 50%; background: var(--solid); color: white; font-weight: var(--ui-weight); }
.user-card .actions { gap: 5px; }
.user-card .tag { font-size: var(--ui-meta); border-radius: 16px; }
.user-card .btn { min-height: 31px; padding: 5px 8px; }
.user-card svg { width: 15px; height: 15px; }
dl { display: grid; grid-template-columns: auto 1fr; gap: 7px 15px; border-radius: 9px; background: var(--bg); margin: 0; padding: 10px; font-size: var(--ui-meta); }
dt { color: var(--muted); }
dd { margin: 0; overflow-wrap: anywhere; }
.user-card details { margin-left: auto; }
.user-card details[open] { width: 100%; }
.user-card summary { text-align: right; cursor: pointer; color: var(--muted); padding: 6px; }
.user-card details small { margin-bottom: 6px; }
.notice {
  padding: 8px 10px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--warning) 10%, var(--panel));
  color: var(--warning);
  font-size: var(--ui-meta);
}
.user-card footer {
  gap: 6px;
  flex-wrap: wrap;
}
.empty {
  display: grid;
  place-items: center;
  gap: 8px;
  min-height: 180px;
  color: var(--muted);
}
.error {
  color: var(--danger, #bd3333);
}
.empty svg {
  width: 24px;
}
.muted {
  color: var(--muted);
}
.account-form {
  display: grid;
  gap: 12px;
}
.account-form > label {
  display: grid;
  gap: 6px;
}
.account-form input:not([type='checkbox']),
.account-form select,
.delete-password input {
  min-height: 38px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: var(--panel);
  color: var(--text);
  font: inherit;
}
.account-form .check {
  display: flex;
  align-items: center;
  gap: 8px;
}
.delete-password {
  display: grid;
  gap: 7px;
}
@media (max-width: 680px) {
  .page-head {
    align-items: flex-start;
    flex-direction: column;
  }
  .actions {
    width: 100%;
  }
  .user-card .btn {
    min-height: 40px;
    white-space: nowrap;
  }
}
</style>
