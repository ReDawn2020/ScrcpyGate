<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { Link2 } from '@lucide/vue';
import { ApiError, request } from '../api';
import { errorText, session, t, toast } from '../app';
import type { Instance, MirrorDevice } from './model';

const props = defineProps<{
  devices: MirrorDevice[];
  instances: Instance[];
  focus: { device: string; config?: string };
  current: string;
  refresh: () => Promise<void>;
}>();
const chosen = ref('');
const pending = ref('');
const verified = ref<boolean>();
let expiry = 0;
let generation = 0;
const targets = computed(() => props.instances.flatMap(instance => {
  const device = props.devices.find(d => d.id === instance.device_id);
  if (!device || device.state === 'disabled' || instance.missing || instance.admin_fallback ||
      (!session.is_admin && (!instance.can_run || props.current !== instance.config_name))) return [];
  return [{ device, instance, name: instance.config_name, key: JSON.stringify([device.id, instance.config_name]) }];
}));
const target = computed(() => targets.value.find(x => x.key === chosen.value));
const deviceOn = computed(() => verified.value ?? (target.value?.device.online ? true : undefined));
const status = computed(() => target.value?.instance.status);
const running = computed(() => status.value === 'running');
const stopped = computed(() => ['stopped', 'idle', 'error'].includes(status.value ?? ''));
const canPower = computed(() => session.is_admin || target.value?.device.canControl === true);
const canRun = computed(() => running.value || (stopped.value && deviceOn.value === true));
const label = computed(() => target.value ? target.value.device.name + ' · ' + target.value.name : '');

// A catalog refresh may remove or rebind an instance. Never follow the
// name to another device, or implicitly substitute a different instance.
watch(() => props.focus, focus => {
  const rows = targets.value.filter(x => x.device.id === focus.device);
  const match = focus.config
    ? rows.find(x => x.name === focus.config)
    : rows.find(x => x.name === props.current) ?? rows.find(x => x.instance.is_default) ?? rows[0];
  chosen.value = match?.key ?? '';
}, { immediate: true });
watch(target, pair => {
  if (!pair) chosen.value = '';
});
watch([() => target.value?.device.id, () => target.value?.name, () => target.value?.device.online], () => {
  generation++;
  clearTimeout(expiry);
  verified.value = undefined;
});
onBeforeUnmount(() => { generation++; clearTimeout(expiry); });

async function operate(kind: 'device' | 'alas') {
  const pair = target.value;
  if (!pair || pending.value) return;
  const power = kind === 'device';
  if (power ? !canPower.value : !canRun.value) return;
  const on = power ? deviceOn.value : running.value;
  // Starting an offline target is idempotent. Gate checks actual power
  // through the ALAS provider before it sends any command.
  const action = on ? 'stop' : 'start';
  if (!power && on && !window.confirm(label.value + '\n' + t('停止这个 ALAS 任务？', 'Stop this ALAS task?'))) return;
  const stamp = generation;
  pending.value = kind;
  try {
    const result = await request<{ ok: boolean; running?: boolean; status_code?: number }>(
      power ? '/api/alas/device-power' : '/api/alas/toggle',
      { method: 'POST', timeout: power ? 50000 : 20000,
        body: { device_id: pair.device.id, config_name: pair.name, action } },
    );
    if (stamp !== generation) return;
    if (!result.ok || (power && typeof result.running !== 'boolean')) throw new Error(t('操作失败，请核对实例状态', 'Check the instance status'));
    if (power) {
      verified.value = result.running;
      clearTimeout(expiry);
      expiry = window.setTimeout(() => { verified.value = undefined; }, 30000);
      toast(pair.device.name + (result.running ? t(' 已开机', ' is on') : t(' 已关机', ' is off')), 'success');
    } else toast(pair.name + t(' 操作已提交', ' action submitted'), 'success');
  } catch (err) {
    if (stamp !== generation) return;
    verified.value = undefined;
    toast(err instanceof ApiError && err.status === 409
      ? t('设备正忙或绑定已变化，请核对 ALAS 中的 ReDroid 或 TinyDroid 绑定后再试。', 'The device is busy or its binding changed. Check the ReDroid or TinyDroid binding in ALAS and retry.')
      : errorText(err), 'error');
  } finally {
    // Do not re-enable an old action while the refreshed status is in flight.
    try {
      await props.refresh();
    } finally {
      pending.value = '';
    }
  }
}
</script>
<template>
  <section v-if="targets.length" class="power" :aria-label="t('快捷开关', 'Quick switches')">
    <label>
      <Link2 />
      <select v-model="chosen" data-power-target :disabled="!!pending" :title="label" :aria-label="t('控制目标', 'Control target')">
        <option v-if="!target" disabled value="">{{ t('选择设备和实例', 'Choose a device and instance') }}</option>
        <option v-for="x in targets" :key="x.key" :value="x.key">{{ x.device.name }} · {{ x.name }}</option>
      </select>
    </label>
    <div v-if="target">
      <button v-if="canPower" data-device-power :role="deviceOn === undefined ? 'button' : 'switch'" :aria-checked="deviceOn"
        :disabled="!!pending" :title="label + (deviceOn ? t(' · 关机将断开投屏，ALAS 仍可唤醒设备', ' · Power off disconnects viewers. ALAS may wake the device.') : t(' · 开机', ' · Power on'))" @click="operate('device')">
        {{ t('设备', 'Device') }}
        <span v-if="pending === 'device'">…</span>
        <span v-else-if="deviceOn === undefined">{{ t('开机', 'Start') }}</span>
        <i v-else />
      </button>
      <button data-alas-power role="switch" :aria-checked="running" :disabled="!!pending || !canRun"
        :title="label" @click="operate('alas')">ALAS <span v-if="pending === 'alas'">…</span><i v-else /></button>
    </div>
  </section>
</template>
<style scoped>
.power { flex: none; min-width: 0; padding: 5px; border: 1px solid var(--border); border-radius: 12px; background: var(--panel); }
label, div, button { display: flex; align-items: center; gap: 5px; }
label { padding: 0 4px; color: var(--muted); }
svg { width: 14px; height: 14px; flex: none; }
select { width: 100%; min-width: 0; height: 26px; background: transparent; border: 0; font-size: var(--ui-meta); color: var(--text); padding: 0; text-overflow: ellipsis; }
div { margin-top: 3px; }
button { justify-content: space-between; flex: 1; min-width: 0; padding: 0 7px; min-height: 34px; background: var(--segment); border-radius: 8px; font-weight: 600; font-size: var(--ui-meta); }
button:disabled { opacity: .55; }
button[aria-checked=true] { background: var(--soft); color: var(--primary); }
i { width: 30px; flex: none; background: var(--muted); border-radius: 12px; padding: 3px; }
i::after { content: ''; display: block; width: 13px; height: 13px; background: white; border-radius: 50%; }
[aria-checked=true] i { background: var(--solid); }
[aria-checked=true] i::after { margin-left: auto; }
@media (max-width: 640px), (pointer: coarse) { button { min-height: 44px; } select { height: 34px; } }
</style>
