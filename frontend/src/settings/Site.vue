<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { Download, RefreshCw, RotateCcw, Save, Upload, Wrench } from '@lucide/vue';
import { request, saveFile } from '../api';
import { errorText, t, toast } from '../app';
import Runtime from './Runtime.vue';
import Rds from './Rds.vue';
import Dialog from '../components/Dialog.vue';

interface Settings {
  accessLogEnabled: boolean;
  accessRetentionDays: number;
  expiryReminderDays: number;
  logRetentionDays: number;
  runtimeRetentionDays: number;
}
interface Snapshot {
  settings: Settings;
  webEnabled?: boolean;
  rdsSupported?: boolean;
  version: string;
  timezone: string;
  serverTime: number;
}
const data = ref<Snapshot>();
const original = ref('');
const busy = ref(false);
const failure = ref('');
const confirmWebOff = ref(false);
const importing = ref<HTMLInputElement>();
const dirty = () => !!data.value && JSON.stringify(data.value.settings) !== original.value;

// Load server-managed retention and access-record settings.
async function load() {
  busy.value = true;
  failure.value = '';
  try {
    data.value = await request<Snapshot>('/api/admin/settings');
    original.value = JSON.stringify(data.value.settings);
  } catch (e) {
    failure.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

// Apply this switch independently so a stale retention form cannot restore web access.
async function setWeb(enabled: boolean) {
  if (busy.value || !data.value || typeof data.value.webEnabled !== 'boolean') return;
  busy.value = true;
  failure.value = '';
  confirmWebOff.value = false;
  try {
    const result = await request<{ enabled: boolean }>('/api/admin/settings/web', {
      method: 'PUT',
      body: { enabled },
    });
    if (result.enabled !== enabled) throw new Error(t('请刷新并核实网页分发状态。', 'Refresh to check the web delivery status.'));
    data.value.webEnabled = enabled;
    toast(enabled ? t('网页分发已开启', 'Web delivery enabled') : t('网页分发已关闭', 'Web delivery disabled'), 'success');
  } catch (e) {
    failure.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

// Save only public site settings validated by the existing server endpoint.
async function save() {
  if (!data.value || !dirty() || busy.value) return;
  busy.value = true;
  failure.value = '';
  try {
    data.value = await request<Snapshot>('/api/admin/settings', { method: 'PUT', body: data.value.settings });
    original.value = JSON.stringify(data.value.settings);
    toast(t('站点设置已保存', 'Site settings saved'), 'success');
  } catch (e) {
    failure.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

// Import only files selected by the administrator and let the server validate every section.
async function importFile(file?: File) {
  if (!file) return;
  busy.value = true;
  failure.value = '';
  try {
    const bundle = JSON.parse(await file.text());
    const body = bundle?.settings ? bundle : { settings: bundle };
    await request('/api/admin/settings/import', { method: 'POST', body });
    await load();
    toast(t('设置已导入', 'Settings imported'), 'success');
  } catch (e) {
    failure.value = errorText(e);
  } finally {
    busy.value = false;
  }
  if (importing.value) importing.value.value = '';
}

// Confirm settings reset before replacing the currently saved site values.
async function reset() {
  if (!confirm(t('恢复所有站点设置默认值？', 'Reset all site settings to defaults?'))) return;
  busy.value = true;
  failure.value = '';
  try {
    data.value = await request<Snapshot>('/api/admin/settings/reset', { method: 'POST' });
    original.value = JSON.stringify(data.value.settings);
    toast(t('设置已恢复默认值', 'Defaults restored'), 'success');
  } catch (e) {
    failure.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

// Run supported server maintenance actions with visible completion feedback.
async function maintenance(action: 'reload-config' | 'clean-sessions') {
  if (action === 'clean-sessions' && !confirm(t('关闭所有正在进行的投屏？', 'Stop every active cast session?'))) return;
  busy.value = true;
  failure.value = '';
  try {
    const result = await request<{ stopped?: number }>('/api/admin/settings/maintenance', {
      method: 'POST',
      body: { action },
    });
    toast(
      action === 'clean-sessions'
        ? t('已关闭 ' + (result.stopped ?? 0) + ' 个投屏会话', 'Stopped ' + (result.stopped ?? 0) + ' cast sessions')
        : t('配置已重新加载', 'Configuration reloaded'),
      'success',
    );
  } catch (e) {
    failure.value = errorText(e);
  } finally {
    busy.value = false;
  }
}

// Export the server's curated public configuration bundle.
async function exportFile() {
  try {
    const bundle = await request<{ filename: string }>('/api/admin/settings/export');
    saveFile(new Blob([JSON.stringify(bundle, null, 2)], { type: 'application/json' }), bundle.filename);
  } catch (e) {
    failure.value = errorText(e);
  }
}
onMounted(() => {
  void load();
});
</script>
<template>
  <div class="page site-settings">
    <header class="page-head">
      <div>
        <h1>{{ t('站点设置', 'Site settings') }}</h1>
        <p>{{ t('登录页、记录保留与部署诊断', 'Sign-in page, retention, and deployment diagnostics') }}</p>
      </div>
      <button class="btn" :disabled="busy" @click="load">
        <RefreshCw :class="{ spin: busy }" />
        {{ t('刷新', 'Refresh') }}
      </button>
    </header>
    <p v-if="failure" class="error" role="alert">{{ failure }}</p>
    <section v-if="data && typeof data.webEnabled === 'boolean'" class="card web-delivery">
      <div>
        <h2>{{ t('网页分发', 'Web delivery') }}</h2>
        <p id="web-description" class="muted">
          {{ data.webEnabled
            ? t('浏览器和客户端均可使用。关闭后，Gate 将停止提供网页和静态资源。', 'Browsers and apps can connect. Turn this off to stop serving pages and static files.')
            : t('网页已关闭。客户端仍可登录、投屏和使用 ALAS。开启后可恢复浏览器访问。', 'Web pages are off. Sign-in, casting and ALAS still work in the apps. Turn this on to restore browser access.') }}
        </p>
      </div>
      <button type="button" role="switch" class="delivery-switch" :aria-label="t('网页分发', 'Web delivery')"
        aria-describedby="web-description" :aria-checked="data.webEnabled" :disabled="busy"
        @click="data.webEnabled ? confirmWebOff = true : setWeb(true)">
        {{ data.webEnabled ? t('已开启', 'On') : t('已关闭', 'Off') }}
        <span aria-hidden="true"></span>
      </button>
    </section>
    <Dialog v-if="confirmWebOff" :title="t('关闭网页分发？', 'Turn off web delivery?')" @close="confirmWebOff = false">
      <div class="stack">
        <p>{{ t('关闭后，浏览器将无法新开或刷新登录页、工作台、后台和 ALAS 面板。已经打开的页面可能仍能使用。', 'Browsers cannot open or reload sign-in, the workbench, administration or ALAS. Already loaded pages may still work.') }}</p>
        <p>{{ t('请先确认能用管理员账号登录新版 SG远程或桌面客户端。需要恢复时，在客户端的“后台 → 站点设置”开启网页分发。', 'First verify admin sign-in in the updated SG远程 or desktop app. To restore access, turn on Web delivery in Administration → Site settings in the app.') }}</p>
      </div>
      <template #footer>
        <button type="button" class="btn" @click="confirmWebOff = false">{{ t('取消', 'Cancel') }}</button>
        <button type="button" class="btn danger" :disabled="busy" @click="setWeb(false)">{{ t('确认关闭', 'Turn off') }}</button>
      </template>
    </Dialog>
    <Rds v-if="data?.rdsSupported" />
    <Runtime area="site" />
    <form v-if="data" class="card retention" @submit.prevent="save">
      <h2>{{ t('记录保留', 'Record retention') }}</h2>
      <label class="toolbar">
        {{ t('记录访问明细', 'Record access details') }}
        <input v-model="data.settings.accessLogEnabled" type="checkbox" role="switch" class="switch" />
      </label>
      <div>
        <label class="field">
          {{ t('访问记录保留', 'Access record retention') }}
          <select v-model.number="data.settings.accessRetentionDays" :disabled="!data.settings.accessLogEnabled">
            <option v-for="days in [0, 1, 3, 7, 15, 30]" :key="days" :value="days">
              {{ days === 0 ? t('不限', 'Unlimited') : t(days + ' 天', days + ' days') }}
            </option>
          </select>
        </label>
        <label class="field">
          {{ t('审计记录保留', 'Audit record retention') }}
          <select v-model.number="data.settings.logRetentionDays">
            <option v-for="days in [0, 1, 3, 7, 15, 30]" :key="days" :value="days">
              {{ days === 0 ? t('不限', 'Unlimited') : t(days + ' 天', days + ' days') }}
            </option>
          </select>
        </label>
        <label class="field">
          {{ t('运行日志保留', 'Runtime log retention') }}
          <select v-model.number="data.settings.runtimeRetentionDays">
            <option v-for="days in [0, 1, 3, 7, 15, 30]" :key="days" :value="days">
              {{ days === 0 ? t('不限', 'Unlimited') : t(days + ' 天', days + ' days') }}
            </option>
          </select>
        </label>
        <label class="field">
          {{ t('到期提醒提前天数', 'Expiry reminder lead time') }}
          <input v-model.number="data.settings.expiryReminderDays" type="number" min="0" max="90" />
        </label>
      </div>
      <div class="actions">
        <button class="btn primary" :disabled="busy || !dirty()" type="submit">
          <Save />
          {{ t('保存设置', 'Save settings') }}
        </button>
      </div>
    </form>
    <section class="card stack maintenance">
      <h2>{{ t('配置维护', 'Configuration maintenance') }}</h2>
      <p class="muted">
        {{
          t(
            '导出包包含公开设置和引用，不含密码或令牌。导入会先由服务端完整校验。',
            'Exports contain public settings and references, without passwords or tokens. Imports are validated by the server.',
          )
        }}
      </p>
      <div class="actions">
        <button class="btn" :disabled="busy" @click="exportFile">
          <Download />
          {{ t('导出配置', 'Export settings') }}
        </button>
        <button class="btn" :disabled="busy" @click="importing?.click()">
          <Upload />
          {{ t('导入配置', 'Import settings') }}
        </button>
        <input
          ref="importing"
          class="sr-only"
          type="file"
          accept="application/json,.json"
          @change="importFile(($event.target as HTMLInputElement).files?.[0])"
        />
      </div>
      <div class="actions">
        <button class="btn" :disabled="busy" @click="maintenance('reload-config')">
          <Wrench />
          {{ t('重新加载运行配置', 'Reload runtime settings') }}
        </button>
        <button class="btn danger" :disabled="busy" @click="maintenance('clean-sessions')">
          {{ t('关闭所有投屏会话', 'Stop all cast sessions') }}
        </button>
        <button class="btn danger" :disabled="busy" @click="reset">
          <RotateCcw />
          {{ t('恢复默认', 'Reset settings') }}
        </button>
      </div>
      <small v-if="data" class="muted">
        {{ t('服务器版本', 'Server version') }} {{ data.version }} · {{ data.timezone }}
      </small>
    </section>
  </div>
</template>
<style scoped>
.page.site-settings { max-width: 1024px; }
.web-delivery, .delivery-switch { display: flex; align-items: center; }
.web-delivery { gap: 18px; justify-content: space-between; }
.web-delivery p { margin-top: 6px; line-height: 1.6; }
.delivery-switch { gap: 9px; flex: none; min-height: 44px; color: var(--muted); font-weight: var(--ui-weight); }
.delivery-switch span { width: 38px; padding: 3px; background: var(--muted); border-radius: 20px; }
.delivery-switch span::after { display: block; content: ''; width: 16px; height: 16px; background: white; border-radius: 50%; }
.delivery-switch[aria-checked="true"] { color: var(--primary); }
.delivery-switch[aria-checked="true"] span { background: var(--solid); }
.delivery-switch[aria-checked="true"] span::after { transform: translateX(16px); }
.retention { container-type: inline-size; }
.retention h2 { margin-bottom: 14px; }
.retention label {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 56%;
  align-items: center;
  gap: 10px;
  padding: 12px 0;
  border-top: 1px solid var(--border);
  font-size: var(--ui-font);
  font-weight: var(--ui-weight);
}
.retention .actions, .maintenance .actions + .actions { padding-top: 12px; border-top: 1px solid var(--border); }
.retention .actions { justify-content: flex-end; }
.maintenance { gap: 12px; }
@container (max-width: 520px) {
  .retention .field { grid-template-columns: 1fr; gap: 6px; }
  .retention .toolbar { grid-template-columns: 1fr auto; }
}
</style>
