<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { ApiError, request } from '../api';
import { errorText, t, toast } from '../app';

const scopes = ['none', 'local', 'lan', 'public'] as const;
type Scope = (typeof scopes)[number];
interface Policy {
  configured: boolean;
  revision: number;
  scope: Scope;
  http_scope: Scope;
  allowlist: string[];
  source_ip: string;
  source_scope: Scope;
  scheme: string;
  secure_cookie: boolean;
  trust_proxy: boolean;
  allowlists: Record<string, string[]>;
}
const endpoint = '/api/admin/network-access';
const policy = ref<Policy>();
const scope = ref<Scope>('lan');
const http = ref<Scope>('local');
const sources = ref('');
const busy = ref(false);
const error = ref('');
const labels = computed(() => ({
  none: t('仅 HTTPS', 'HTTPS only'), local: t('仅本机', 'Local only'),
  lan: t('本机与局域网', 'Local and LAN'), public: t('允许公网', 'Public'),
}));
const lists = computed<Record<string, string>>(() => ({
  hosts: 'Host', origins: 'Origin', proxy_ips: t('受信代理', 'Trusted proxies'),
  notification_hosts: t('通知主机', 'Notification hosts'), alas_hosts: 'ALAS Host', alas_cidrs: 'ALAS CIDR',
}));
const httpScopes = computed(() => scopes.slice(0, policy.value?.secure_cookie ? 1 : scopes.indexOf(scope.value) + 1));

async function sync(save = false) {
  if (busy.value || (save && !policy.value)) return;
  const confirmHttp = save && (http.value === 'lan' || http.value === 'public');
  if (confirmHttp && !window.confirm(t('HTTP 会明文传输账号和画面。确认允许非本机 HTTP 访问？', 'HTTP exposes credentials and video. Allow non-local HTTP access?'))) return;
  busy.value = true;
  error.value = '';
  try {
    const result = await request<Policy>(endpoint, save ? {
      method:'PUT', body:{ revision:policy.value!.revision, scope:scope.value, http_scope:http.value,
        allowlist:sources.value.split(/[\s,，]+/).filter(Boolean), confirm_http:confirmHttp },
    } : {});
    policy.value = result;
    scope.value = result.scope;
    http.value = result.http_scope;
    sources.value = result.allowlist.join('\n');
    if (save) toast(t('网络访问设置已保存', 'Network access saved'), 'success');
  } catch (reason) {
    const code = reason instanceof ApiError ? reason.code : '';
    error.value = code === 'self_lockout' ? t('此规则会阻止当前访问，请检查来源和协议。', 'This would block your current connection.')
      : code === 'revision_conflict' ? t('规则已被其他管理员修改，请重新读取。', 'Policy changed. Reload before editing.')
      : code === 'secure_cookie_required' ? t('安全 Cookie 要求使用 HTTPS。', 'Secure cookies require HTTPS.')
      : reason instanceof ApiError && reason.status === 400 ? t('请检查访问范围和 IP 或 CIDR 格式。', 'Check scopes and IP or CIDR entries.') : errorText(reason);
  } finally { busy.value = false; }
}
onMounted(() => sync());
</script>

<template>
  <form class="network" @submit.prevent="sync(true)">
    <section class="card stack">
      <h2>{{ t('网络访问范围', 'Network access') }}</h2>
      <template v-if="policy">
        <p class="rounded-xl bg-surface p-3 wrap-anywhere">{{ t('当前来源', 'Current source') }} · {{ policy.source_ip }} · {{ policy.scheme.toUpperCase() }} · {{ labels[policy.source_scope] }}</p>
        <p v-if="!policy.configured" class="text-muted">{{ t('当前沿用部署规则，以下选项保存后生效。', 'Deployment rules apply until you save these settings.') }}</p>
        <fieldset class="grid gap-4 sm:grid-cols-2" :disabled="busy">
          <label>{{ t('允许访问', 'Allowed sources') }}
            <select v-model="scope" name="scope" @change="!httpScopes.includes(http) && (http = scope)">
              <option v-for="value in scopes.slice(1)" :key="value" :value="value">{{ labels[value] }}</option>
            </select>
          </label>
          <label>{{ t('允许 HTTP', 'Allow HTTP') }}
            <select v-model="http" name="http_scope" :disabled="policy.secure_cookie">
              <option v-for="value in httpScopes" :key="value" :value="value">{{ labels[value] }}</option>
            </select>
          </label>
          <label class="sm:col-span-2">{{ t('来源白名单（IP 或 CIDR，每行一个，最多 256 条）', 'Source allowlist (one IP or CIDR per line, up to 256)') }}
            <textarea v-model="sources" name="allowlist" rows="5" placeholder="192.168.1.0/24" />
            <small>{{ t('留空仅按范围限制。保存后，不符合规则的现有连接会断开。', 'Leave blank to use scopes only. Saving disconnects sessions outside the rules.') }}</small>
          </label>
        </fieldset>
      </template>
      <p v-if="error" role="alert" class="text-danger">{{ error }}</p>
      <div class="flex gap-2">
        <button type="button" class="btn" :disabled="busy" @click="sync()">{{ t('重新读取', 'Reload') }}</button>
        <button class="btn primary" :disabled="busy || !policy">{{ t('保存', 'Save') }}</button>
      </div>
    </section>
    <section v-if="policy" class="card stack">
      <h2>{{ t('部署配置与白名单', 'Deployment and allowlists') }}</h2>
      <span class="tag self-start">{{ t('只读', 'Read-only') }}</span>
      <p>{{ t('信任反向代理', 'Trust proxy') }} · {{ policy.trust_proxy ? t('是', 'Yes') : t('否', 'No') }}</p>
      <dl>
        <div v-for="(items, key) in policy.allowlists" :key="key" class="py-2">
          <dt class="muted ui-meta">{{ lists[key] }}</dt>
          <dd class="wrap-anywhere">{{ items?.join(', ') || '—' }}</dd>
        </div>
      </dl>
    </section>
  </form>
</template>

<style scoped>
label { display: grid; gap: 6px; }
fieldset, label, select, textarea { min-width: 0; }
.network { display: grid; gap: 18px; align-items: start; max-width: 1100px; width: 100%; margin: auto; }
@container (min-width: 800px) {
  .network { grid-template-columns: minmax(0, 1.35fr) minmax(310px, 1fr); }
}
</style>
