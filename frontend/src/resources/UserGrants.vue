<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { request } from '../api';
import { t } from '../app';

interface Binding {
  config_name: string;
  device_id: string;
  can_run: boolean;
  can_edit: boolean;
  is_default: boolean;
  grant_view?: boolean;
}
const props = defineProps<{
  devices: Array<{ device_id: string; name: string; enabled: boolean }>;
  grants: Array<{ device_id: string; can_view: boolean; can_control: boolean }>;
  configs: string[];
  bindings: Binding[];
  boundDevices: Map<string, string>;
  available: boolean;
}>();
const matches = ref<Array<{ state: string; config_name: string; device_id?: string }>>([]);
const rows = computed(() => props.configs.map(name => ({ name, binding: props.bindings.find(item => item.config_name === name) })));

onMounted(async () => {
  if (!props.available || !props.configs.length) return;
  try {
    const data = await request<{ matches: typeof matches.value }>('/api/admin/alas/config-matches', { timeout: 20000 });
    matches.value = data.matches ?? [];
  } catch {
    // ADB suggestions are optional. Keep the manual device picker available offline.
  }
});

function toggle(name: string, checked: boolean) {
  const index = props.bindings.findIndex(item => item.config_name === name);
  if (!checked && index >= 0) {
    const [removed] = props.bindings.splice(index, 1);
    if (removed.is_default && props.bindings.length) props.bindings[0].is_default = true;
  } else if (checked && index < 0) {
    const match = matches.value.find(item => item.config_name === name && item.state === 'matched');
    props.bindings.push({ config_name: name, device_id: props.boundDevices.get(name.toLowerCase()) ?? match?.device_id ?? '', can_run: true, can_edit: true,
      is_default: !props.bindings.length, grant_view: false });
  }
}

function setDefault(name: string) {
  for (const item of props.bindings) item.is_default = item.config_name === name;
}
</script>

<template>
  <h3>{{ t('设备', 'Devices') }}</h3>
  <div v-for="grant in grants" :key="grant.device_id" class="grant-row">
    <strong>{{ devices.find(item => item.device_id === grant.device_id)?.name }}</strong>
    <label><input v-model="grant.can_view" type="checkbox" @change="grant.can_control = false" /> {{ t('可观看', 'Can view') }}</label>
    <label><input v-model="grant.can_control" type="checkbox" :disabled="!grant.can_view" /> {{ t('可控制', 'Can control') }}</label>
  </div>
  <h3>{{ t('ALAS 配置', 'ALAS configs') }}</h3>
  <p v-if="!available">{{ t('未能读取关联，保存时将保留原有关联。', 'Could not load bindings. Existing bindings will be preserved.') }}</p>
  <template v-else>
    <div v-for="{ name, binding } in rows" :key="name" class="grant-row">
      <label><input type="checkbox" :checked="!!binding" @change="toggle(name, ($event.target as HTMLInputElement).checked)" /> {{ name }}</label>
      <template v-if="binding">
        <label>{{ t('绑定设备', 'Device') }}
          <select v-model="binding.device_id" :disabled="boundDevices.has(name.toLowerCase())" @change="binding.grant_view = false">
            <option value="">{{ t('未绑定，无法访问', 'Unbound, no access') }}</option>
            <option v-for="device in devices" :key="device.device_id" :value="device.device_id">{{ device.name }}</option>
          </select>
        </label>
        <label v-if="binding.device_id && !grants.some(grant => grant.device_id === binding.device_id && grant.can_view)">
          <input v-model="binding.grant_view" type="checkbox" /> {{ t('授予观看', 'Grant view') }}
        </label>
        <label><input v-model="binding.can_run" type="checkbox" /> {{ t('可运行', 'Run') }}</label>
        <label><input v-model="binding.can_edit" type="checkbox" /> {{ t('可编辑', 'Edit') }}</label>
        <label><input type="radio" name="default-instance" :checked="binding.is_default" @change="setDefault(name)" /> {{ t('默认', 'Default') }}</label>
      </template>
    </div>
  </template>
</template>

<style scoped>
.grant-row, label { display: flex; align-items: center; gap: 7px; }
.grant-row { gap: 12px; flex-wrap: wrap; padding: 10px 0; border-top: 1px solid var(--border); }
strong { flex: 1; }
</style>
