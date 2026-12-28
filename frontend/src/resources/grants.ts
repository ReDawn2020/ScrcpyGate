import { ApiError, request } from '../api';
import { t, toast } from '../app';

interface PushResult {
  status?: string;
  reason?: string;
}
export interface GrantResult {
  push_setup?: PushResult;
  push_cleanup?: PushResult;
}
export function grantNotice(result: GrantResult, message: string) {
  const warning = [result.push_setup, result.push_cleanup].some(item => item?.status === 'error' || item?.reason === 'manual_config_preserved');
  if (warning) toast(`${message} · ${t('请检查 ALAS 推送设置', 'Check ALAS push settings')}`, 'info');
  else toast(message, 'success');
}

// Retry only the exact request that the administrator reviewed, never the live form.
export async function saveBinding(body: {
  username: string;
  config_name: string;
  device_id: string;
  can_run: boolean;
  can_edit: boolean;
  grant_view: boolean;
  is_default?: boolean;
}) {
  const send = (confirm_move: boolean) => request<GrantResult>('/api/admin/alas/permissions', {
    method: 'PUT', body: { ...body, confirm_move }, timeout: 22000,
  });
  try {
    return await send(false);
  } catch (reason) {
    if (!(reason instanceof ApiError) || reason.status !== 409 ||
      (reason.payload.detail as { code?: string } | undefined)?.code !== 'alas_binding_move_confirm') throw reason;
    if (!window.confirm(t(`「${body.config_name}」已绑定其他设备，确认移动关联？`, 'Move this binding from the previous device?'))) return;
    return send(true);
  }
}
