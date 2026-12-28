<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { ApiError, request } from '../api';
import { errorText, t } from '../app';
import Dialog from '../components/Dialog.vue';

interface Task {
  id: string;
  label: string;
  default_visible: boolean;
  global_visible: boolean;
  override: boolean | null;
}
interface Catalog {
  revision: string;
  username: string;
  groups: Array<{ id: string; label: string; items: Task[] }>;
}
defineProps<{ users: Array<{ username: string; role: string }> }>();
const emit = defineEmits<{ close: [] }>();
const endpoint = '/api/admin/alas/redawn-visibility';
const username = ref('');
const search = ref('');
const catalog = ref<Catalog>();
const busy = ref(false);
const error = ref('');
const groups = computed(() => {
  const query = search.value.trim().toLowerCase();
  return (catalog.value?.groups ?? []).map(group => ({
    ...group, items: group.items.filter(task => `${group.label} ${task.label} ${task.id}`.toLowerCase().includes(query)),
  })).filter(group => group.items.length);
});

async function load() {
  busy.value = true;
  error.value = '';
  catalog.value = undefined;
  try {
    const data = await request<Catalog>(endpoint, { query: { username: username.value }, timeout: 22000 });
    if (data.username === username.value && data.revision && data.groups.length) catalog.value = data;
  } catch (reason) {
    error.value = errorText(reason);
  } finally {
    busy.value = false;
  }
}

async function save() {
  if (busy.value || !catalog.value || username.value !== catalog.value.username) return;
  const { username: target, revision, groups } = catalog.value;
  // Send only explicit overrides, including hidden rows outside the search results.
  const rules = Object.fromEntries(groups.flatMap(group => group.items.filter(item => item.override != null).map(item => [item.id, item.override])));
  busy.value = true;
  try {
    await request(endpoint, { method: 'PUT', body: { username: target, revision, rules }, timeout: 22000 });
    emit('close');
  } catch (reason) {
    error.value = reason instanceof ApiError && reason.status === 409
      ? t('规则或连接已变更，请刷新后重新编辑。', 'Rules or connection changed. Reload before editing again.') : errorText(reason);
  } finally {
    busy.value = false;
  }
}
onMounted(load);
</script>

<template>
  <Dialog wide :title="t('任务可见性', 'Task visibility')" :locked="busy && !!catalog" @close="emit('close')">
    <div class="toolbar">
      <select v-model="username" :aria-label="t('规则范围', 'Scope')" :disabled="busy" @change="load">
        <option value="">{{ t('全局规则', 'Global rules') }}</option>
        <option v-for="user in users.filter(user => user.role === 'user')" :key="user.username" :value="user.username">{{ user.username }}</option>
      </select>
      <input v-model="search" type="search" :placeholder="t('搜索任务', 'Search tasks')" />
      <button class="btn" :disabled="busy" @click="load">{{ t('刷新', 'Reload') }}</button>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="!busy && catalog && !groups.length">{{ t('没有匹配的任务', 'No matching tasks') }}</p>
    <fieldset v-for="group in groups" :key="group.id" :disabled="busy">
      <legend>{{ group.label }}</legend>
      <div class="toolbar">
        <button v-for="value in [true, false, null]" :key="String(value)" class="btn" @click="group.items.forEach(item => item.override = value)">
          {{ value === null ? t('继承', 'Inherit') : value ? t('显示', 'Show') : t('隐藏', 'Hide') }} · {{ group.items.length }}
        </button>
      </div>
      <label v-for="item in group.items" :key="item.id">
        <span>{{ item.label }} <small v-if="item.label !== item.id">{{ item.id }}</small></span>
        <select v-model="item.override">
          <option :value="null">{{ username ? t('继承全局', 'Global') : t('默认', 'Default') }} · {{ (username ? item.global_visible : item.default_visible) ? t('显示', 'Show') : t('隐藏', 'Hide') }}</option>
          <option :value="true">{{ t('显示', 'Show') }}</option>
          <option :value="false">{{ t('隐藏', 'Hide') }}</option>
        </select>
      </label>
    </fieldset>
    <template #footer>
      <button class="btn" @click="emit('close')" :disabled="busy && !!catalog">{{ t('取消', 'Cancel') }}</button>
      <button class="btn primary" :disabled="busy || !catalog" @click="save">{{ t('保存', 'Save') }}</button>
    </template>
  </Dialog>
</template>

<style scoped>
.toolbar, label { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
label { justify-content: space-between; margin-top: 8px; overflow-wrap: anywhere; }
fieldset { margin: 14px 0; border: 1px solid var(--border); border-radius: 10px; min-width: 0; padding: 12px; }
small { color: var(--muted); }
[role='alert'] { color: var(--danger); }
</style>
