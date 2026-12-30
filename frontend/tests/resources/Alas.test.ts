import { mount, flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../src/api';
import Alas from '../../src/resources/Alas.vue';

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('../../src/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  request,
}));

const overview = {
  settings: { enabled: true, base_url: 'http://alas:22267', workbench_alas_visible: true, token_set: true },
  status: {
    connection_state: 'connected',
    config: 'farm', runtime_configs: ['farm'],
    config_statuses: [{ config: 'farm', status: 'stopped' }],
  },
  users: [{ username: 'operator', role: 'user', is_active: true, device_ids: ['phone'] }],
  devices: [{ device_id: 'phone', name: 'Phone' }],
  assignments: [
    {
      username: 'operator',
      config_name: 'farm',
      device_id: 'phone',
      can_run: true,
      can_edit: true,
      is_default: true,
    },
  ],
};

describe('Alas', () => {
  beforeEach(() => {
    request.mockReset();
  });

  it('loads relay settings on demand and confirms replacement only for the selected revision', async () => {
    const relay = { enabled: false, origin: 'http://scrcpygate:5000', items: {} };
    const active = {
      ...relay, enabled: true,
      items: {
        farm: { name: 'farm', state: 'manual', revision: 'previous' },
        locked: { name: 'locked', state: 'manual' },
      },
    };
    request.mockResolvedValueOnce(overview).mockResolvedValueOnce(relay)
      .mockResolvedValueOnce(active).mockResolvedValueOnce(active);
    const wrapper = mount(Alas);
    await flushPromises();
    expect(request).toHaveBeenCalledTimes(1);
    await wrapper.findAll('button').find(b => b.text() === '通知转发')!.trigger('click');
    await flushPromises();
    expect(request).toHaveBeenLastCalledWith('/api/admin/alas/relay');
    expect(wrapper.find('dialog input[type=password]').exists()).toBe(false);
    expect(wrapper.find('dialog input[type=url]').exists()).toBe(false);
    await wrapper.get('dialog input[type=checkbox]').setValue(true);
    await wrapper.findAll('dialog button').find(b => b.text() === '保存转发设置')!.trigger('click');
    await flushPromises();
    expect(request).toHaveBeenLastCalledWith('/api/admin/alas/relay', {
      method: 'PUT', body: { enabled: true, origin: relay.origin },
    });
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
    const replace = wrapper.findAll('dialog button').filter(b => b.text() === '切换到网关转发');
    expect(replace).toHaveLength(1);
    await replace[0].trigger('click');
    expect(request).toHaveBeenCalledTimes(3);
    await replace[0].trigger('click');
    await flushPromises();
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining('farm'));
    expect(request).toHaveBeenLastCalledWith('/api/admin/alas/relay', {
      method: 'PUT', body: { enabled: true, origin: relay.origin, replace: 'farm', revision: 'previous' },
    });
    wrapper.unmount();
  });

  it('keeps the relay form read-only after denied access and shows pending restores on retry', async () => {
    request.mockResolvedValueOnce(overview).mockRejectedValueOnce(new ApiError(403, 'forbidden'))
      .mockResolvedValueOnce({ enabled: false, origin: '', items: { farm: { name: 'farm', state: 'restoring' } } });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('button').find(b => b.text() === '通知转发')!.trigger('click');
    await flushPromises();
    expect(wrapper.get('dialog [role=alert]').text()).toBeTruthy();
    expect(wrapper.find('dialog input').exists()).toBe(false);
    await wrapper.findAll('dialog button').find(b => b.text() === '重试')!.trigger('click');
    await flushPromises();
    expect(wrapper.get('dialog').text()).toContain('等待恢复原配置');
    expect(wrapper.find('dialog [role=alert]').exists()).toBe(false);
    wrapper.unmount();
  });

  it('repairs from local settings while discovery hangs and ignores stale discovery after save', async () => {
    let discover!: (data: unknown) => void;
    const saved = { ...overview, ok: true, settings: { ...overview.settings, base_url: 'http://other:22267' } };
    request.mockReturnValueOnce(new Promise(resolve => { discover = resolve; }))
      .mockResolvedValueOnce({ settings: { ...overview.settings, token_error: true } })
      .mockResolvedValueOnce(saved);
    const wrapper = mount(Alas);
    const open = wrapper.findAll('button').find(b => b.text() === '连接设置')!;
    await open.trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas', { query: { settings: '1' } });
    expect(wrapper.get('dialog [role=alert]').text()).toContain('加密密钥');
    expect((wrapper.get('input[type=password]').element as HTMLInputElement).value).toBe('');
    await wrapper.get('input[type=url]').setValue(saved.settings.base_url);
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenLastCalledWith('/api/admin/alas', expect.objectContaining({ method: 'PUT', query: { overview: '1' } }));
    discover(overview);
    await flushPromises();
    await open.trigger('click');
    expect((wrapper.get('input[type=url]').element as HTMLInputElement).value).toBe(saved.settings.base_url);
    wrapper.unmount();
  });

  it('isolates reopened forms from delayed settings and discovery responses', async () => {
    let discover!: (data: unknown) => void;
    let local!: (data: unknown) => void;
    request.mockReturnValueOnce(new Promise(resolve => { discover = resolve; }))
      .mockReturnValueOnce(new Promise(resolve => { local = resolve; }))
      .mockResolvedValueOnce({ settings: overview.settings });
    const wrapper = mount(Alas);
    const open = wrapper.findAll('button').find(b => b.text() === '连接设置')!;
    await open.trigger('click');
    expect(wrapper.find('dialog [role=status]').exists()).toBe(true);
    expect(wrapper.find('dialog input').exists()).toBe(false);
    await wrapper.findAll('dialog button').find(b => b.text() === '取消')!.trigger('click');
    await open.trigger('click');
    await flushPromises();
    await wrapper.get('input[type=url]').setValue('http://edited:22267');
    local({ settings: overview.settings });
    discover(overview);
    await flushPromises();
    expect((wrapper.get('input[type=url]').element as HTMLInputElement).value).toBe('http://edited:22267');
    wrapper.unmount();
  });

  it('offers retry rather than an empty editable form when local settings fail', async () => {
    request.mockRejectedValueOnce(new Error('offline')).mockRejectedValueOnce(new Error('retry'))
      .mockResolvedValueOnce({ settings: overview.settings });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('button').find(b => b.text() === '连接设置')!.trigger('click');
    await flushPromises();
    expect(wrapper.get('dialog [role=alert]').text()).toContain('retry');
    expect(wrapper.find('dialog form').exists()).toBe(false);
    await wrapper.findAll('dialog button').find(b => b.text() === '重试')!.trigger('click');
    await flushPromises();
    expect(wrapper.find('dialog input[type=url]').exists()).toBe(true);
    wrapper.unmount();
  });

  it('separates explicit admin bindings from automatic catalog access and retained records', async () => {
    request.mockResolvedValue({
      ...overview,
      users: [{ username: 'admin', role: 'admin', device_ids: [] }, ...overview.users],
      status: {
        ...overview.status, runtime_configs: ['farm', 'second'],
        config_statuses: [...overview.status.config_statuses, { config: 'second', status: 'running' }],
      },
      assignments: [
        ...overview.assignments,
        { ...overview.assignments[0], username: 'admin' },
        { ...overview.assignments[0], config_name: 'retained' },
      ],
    });
    const wrapper = mount(Alas);
    await flushPromises();
    expect(wrapper.get('.status-strip').text()).toContain('0 个归属冲突');
    expect(wrapper.get('.binding-head').text()).toContain('1 个已绑定 · 1 个自动授权');
    expect(wrapper.findAll('.binding-card')).toHaveLength(2);
    expect(wrapper.get('.binding-card').text()).toContain('编辑关联');
    expect(wrapper.get('.automatic').text()).toContain('second');
    expect(wrapper.get('.automatic').text()).toContain('运行中');
    expect(wrapper.find('.automatic button').exists()).toBe(false);
    expect(wrapper.get('.detail').text()).not.toContain('retained');
    await wrapper.findAll('.list button')[1].trigger('click');
    expect(wrapper.find('.automatic').exists()).toBe(false);
    expect(wrapper.get('.detail').text()).toContain('retained');
    expect(request).toHaveBeenCalledTimes(1);
    wrapper.unmount();
  });

  it('filters explicit bindings and conflicting devices, and displays account expiry', async () => {
    request.mockResolvedValue({
      ...overview,
      users: [
        { username: 'admin', role: 'admin', device_ids: [] }, ...overview.users,
        { username: 'viewer', role: 'user', expires_at: new Date(2020, 2, 5).getTime() / 1000, device_ids: [] },
      ],
      assignments: [...overview.assignments, { ...overview.assignments[0], username: 'viewer', device_id: 'other' }],
    });
    const wrapper = mount(Alas);
    await flushPromises();
    expect(wrapper.get('.list').text()).toContain('已到期 2020-03-05');
    expect(wrapper.get('.list .avatar').text()).toBe('A');
    await wrapper.get('.user-filter').setValue('unlinked');
    expect(wrapper.findAll('.list button')).toHaveLength(1);
    expect(wrapper.get('.list').text()).toContain('admin');
    expect(wrapper.get('.status-strip button').text()).toContain('1 个归属冲突');
    await wrapper.get('.status-strip button').trigger('click');
    expect(wrapper.findAll('.list button')).toHaveLength(2);
    expect(wrapper.get('.detail-head').text()).toContain('operator');
    await wrapper.get('.search input').setValue('VIEW');
    expect(wrapper.findAll('.list button')).toHaveLength(1);
    expect(wrapper.get('.list').text()).toContain('viewer');
    wrapper.unmount();
  });

  it('requests the editor overview and sends the selected config action', async () => {
    request.mockImplementation((path: string, options?: { query?: Record<string, string> }) =>
      path === '/api/admin/alas' && options?.query?.refresh === '1'
        ? Promise.resolve(overview)
        : Promise.resolve({ ok: true }),
    );
    const wrapper = mount(Alas);
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas', expect.objectContaining({ query: { overview: '1', refresh: '1' } }));
    await wrapper.findAll('.tabs button')[1].trigger('click');
    await flushPromises();
    await wrapper.get('button[data-action="start"]').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith(
      '/api/admin/alas/toggle',
      expect.objectContaining({
        method: 'POST',
        body: expect.objectContaining({ config_name: 'farm', action: 'start' }),
      }),
    );
  });

  it('auto-opens the first-run wizard and verifies native credentials without persisting a failed connection', async () => {
    request.mockImplementation(async (path: string, options?: { method?: string }) => {
      if (path.endsWith('/setup')) return options?.method ? { ok: false, state: 'token_invalid' } : { initial: true };
      return { ...overview, settings: { ...overview.settings, token_set: false, enabled: false } };
    });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.get('input[type=password]').setValue('test-credential');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas/setup', expect.objectContaining({
      method: 'POST', body: { action: 'connect', mode: 'redawn', base_url: overview.settings.base_url, webui_password: 'test-credential' },
    }));
    expect(wrapper.get('dialog [role=alert]').text()).toContain('密码无效');
    wrapper.unmount();
  });

  it('omits the password when saving an existing native address and probes without updating', async () => {
    request.mockImplementation(async (path: string) => path.endsWith('/check') ? { ok: true } : { ...overview, ok: true });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('button').find(b => b.text() === '连接设置')!.trigger('click');
    await wrapper.findAll('dialog button').find(b => b.text() === '检查连接')!.trigger('click');
    await flushPromises();
    const connection = { mode: 'redawn', base_url: overview.settings.base_url };
    expect(request).toHaveBeenCalledWith('/api/admin/alas/check', expect.objectContaining({ method: 'POST', body: connection }));
    expect(request).not.toHaveBeenCalledWith('/api/admin/alas', expect.objectContaining({ method: 'PUT' }));
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas', expect.objectContaining({
      method: 'PUT', body: { ...connection, enabled: true, workbench_alas_visible: true },
    }));
    wrapper.unmount();
  });

  it('uses the native revision, supports inheritance and reports stale user rules', async () => {
    const endpoint = '/api/admin/alas/redawn-visibility';
    request.mockImplementation(async (path: string, options?: { method?: string; query?: { username?: string } }) => {
      if (path !== endpoint) return overview;
      if (options?.method === 'PUT') throw new ApiError(409, 'HTTP_ERROR');
      return { username: options?.query?.username, revision: '3:7', groups: [{ id: 'a', label: 'Menu', items: [
        { id: 'Task', label: 'Task', override: false }, { id: 'Other', label: 'Other', override: true },
      ] }] };
    });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('button').find(b => b.text() === '任务可见性')!.trigger('click');
    await flushPromises();
    await wrapper.get('dialog select').setValue('operator');
    await flushPromises();
    await wrapper.get('dialog input[type=search]').setValue('Task');
    await wrapper.findAll('fieldset button').find(b => b.text().includes('继承'))!.trigger('click');
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith(endpoint, expect.objectContaining({ method: 'PUT', body: { username: 'operator', revision: '3:7', rules: { Other: true } } }));
    expect(wrapper.get('dialog [role=alert]').text()).toContain('刷新');
    wrapper.unmount();
  });

  it('creates an instance from the default template without a blank source', async () => {
    request.mockImplementation(async (path: string) => path.endsWith('/instances') ? { ok: true, config: '三 号' } : overview);
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('button').find(b => b.text() === '创建实例')!.trigger('click');
    await wrapper.get('dialog input').setValue('三 号');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas/instances', expect.objectContaining({ method: 'POST', body: { name: '三 号' } }));
    wrapper.unmount();
  });

  it('refreshes an unknown status before starting and stops when it remains unavailable', async () => {
    const fresh = { ...overview, status: { ...overview.status, config_statuses: [] } };
    request.mockImplementation((path: string, options?: { query?: Record<string, string> }) => {
      if (path === '/api/admin/alas' && !options?.query?.config) return Promise.resolve(fresh);
      if (path === '/api/admin/alas' && options?.query?.config === 'farm')
        return Promise.resolve({ status: { config: 'farm', status: 'unknown' } });
      return Promise.resolve({});
    });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('.tabs button')[1].trigger('click');
    await flushPromises();
    await wrapper.get('button[data-action="start"]').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith(
      '/api/admin/alas',
      expect.objectContaining({ query: { config: 'farm', refresh: '1' } }),
    );
    expect(request).not.toHaveBeenCalledWith('/api/admin/alas/toggle', expect.anything());
  });

  it('does not apply a delayed preflight or its action to the next config', async () => {
    const data = {
      ...overview,
      status: {
        ...overview.status,
        runtime_configs: ['farm', 'other'],
        config_statuses: [
          { config: 'farm', status: 'unknown' },
          { config: 'other', status: 'stopped', task: 'other-task' },
        ],
      },
    };
    let finish!: (data: unknown) => void;
    request.mockImplementation((path: string, options?: { query?: { config?: string } }) => {
      if (options?.query?.config === 'farm')
        return new Promise((resolve) => {
          finish = resolve;
        });
      if (options?.query?.config === 'other')
        return { status: { config: 'other', status: 'stopped', task: 'other-task' } };
      if (path === '/api/admin/alas') return data;
      return { ok: true };
    });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('.tabs button')[1].trigger('click');
    await wrapper.get('button[data-action=start]').trigger('click');
    await wrapper
      .findAll('.list button')
      .find((b) => b.text().includes('other'))!
      .trigger('click');
    await flushPromises();
    finish({ status: { config: 'farm', status: 'stopped', task: 'old-task' } });
    await flushPromises();
    expect(wrapper.text()).toContain('other-task');
    expect(request).not.toHaveBeenCalledWith('/api/admin/alas/toggle', expect.anything());
    wrapper.unmount();
  });

  it('links a config without granting access, then assigns a user on the linked device only', async () => {
    const link = { username: '', device_only: true, config_name: 'farm', device_id: 'phone' };
    const assignments: unknown[] = [];
    request.mockImplementation(async (path: string, options?: { body?: typeof link }) => {
      if (path === '/api/admin/alas/permissions') {
        assignments.push(options?.body?.device_only ? link : options?.body);
        return { ok: true };
      }
      return {
        ...overview, assignments: [...assignments],
        users: [{ ...overview.users[0], device_ids: null }],
        devices: [...overview.devices, { device_id: 'other', name: 'Other' }],
      };
    });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper.findAll('.tabs button')[1].trigger('click');
    const open = wrapper.findAll('.config-actions button').find(button => button.text().includes('绑定设备'))!;
    await open.trigger('click');
    expect(wrapper.find('dialog input[type=checkbox]').exists()).toBe(false);
    expect(wrapper.get('dialog button.primary').attributes('disabled')).toBeDefined();
    await wrapper.findAll('dialog select')[1].setValue('phone');
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas/permissions', expect.objectContaining({
      method: 'PUT', body: { device_only: true, config_name: 'farm', device_id: 'phone', enabled: true, confirm_move: false },
    }));
    expect(wrapper.get('.detail-head').text()).toContain('未关联用户 · Phone');
    await open.trigger('click');
    const [user, device] = wrapper.findAll('dialog select');
    expect((device.element as HTMLSelectElement).value).toBe('phone');
    await user.setValue('operator');
    expect(wrapper.get('dialog button.primary').attributes('disabled')).toBeDefined();
    await device.setValue('other');
    expect(wrapper.get('dialog .error').text()).toContain('同一台设备');
    await device.setValue('phone');
    await wrapper.findAll('dialog input[type=checkbox]')[3].setValue(true);
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/alas/permissions', expect.objectContaining({
      method: 'PUT', body: { username: 'operator', config_name: 'farm', device_id: 'phone',
        can_run: true, can_edit: true, grant_view: true, is_default: false, confirm_move: false },
    }));
    expect(wrapper.get('.detail-head').text()).toContain('operator · Phone');
    expect(wrapper.get('.config-actions').text()).toContain('解除设备关联');
    expect(wrapper.get('.status-strip').text()).toContain('0 个归属冲突');
    wrapper.unmount();
  });

  it('keeps device-only assignments out of the user list and cancels an unconfirmed move', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false);
    request.mockImplementation(async (path: string) => {
      if (path === '/api/admin/alas/permissions')
        throw new ApiError(409, 'HTTP_ERROR', { detail: { code: 'alas_binding_move_confirm' } });
      return {
        ...overview, users: [],
        assignments: [{ username: '', device_only: true, config_name: 'farm', device_id: 'phone' }],
        devices: [...overview.devices, { device_id: 'other', name: 'Other' }],
      };
    });
    const wrapper = mount(Alas);
    await flushPromises();
    expect(wrapper.find('.binding-card').exists()).toBe(false);
    await wrapper.findAll('.tabs button')[1].trigger('click');
    await wrapper.findAll('.config-actions button').find(button => button.text().includes('绑定设备'))!.trigger('click');
    await wrapper.findAll('dialog select')[1].setValue('other');
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(confirm).toHaveBeenCalledOnce();
    expect(request.mock.calls.filter(([path]) => path === '/api/admin/alas/permissions')).toHaveLength(1);
    expect(wrapper.find('dialog').exists()).toBe(true);
    confirm.mockRestore();
    wrapper.unmount();
  });

  it('retries a binding move only after the conflict dialog is confirmed', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
    request.mockImplementation((path: string, options?: { method?: string }) => {
      if (path === '/api/admin/alas' && !options?.method) return Promise.resolve({ ...overview,
        devices: [...overview.devices, {device_id: 'other', name: 'Other'}],
        users: [{ ...overview.users[0], device_ids: ['phone', 'other'] }],
      });
      if (path === '/api/admin/alas/permissions') {
        const body = (options as unknown as { body: Record<string, unknown> }).body;
        if (!body.confirm_move)
          throw new ApiError(409, 'HTTP_ERROR', { detail: { code: 'alas_binding_move_confirm' } });
      }
      return Promise.resolve({});
    });
    const wrapper = mount(Alas);
    await flushPromises();
    await wrapper
      .findAll('button')
      .find((button) => button.text().includes('编辑关联'))!
      .trigger('click');
    await flushPromises();
    const bindingDialog = wrapper.findAll('dialog').find((dialog) => dialog.text().includes('配置关联'))!;
    await bindingDialog.findAll('select')[1].setValue('other');
    await bindingDialog.get('button.primary').trigger('click');
    await flushPromises();
    const writes = request.mock.calls.filter(([path]) => path === '/api/admin/alas/permissions');
    expect(writes).toHaveLength(2);
    expect(writes[0][1]).toEqual(expect.objectContaining({ body: expect.objectContaining({ confirm_move: false }) }));
    expect(writes[1][1]).toEqual(expect.objectContaining({ body: expect.objectContaining({ confirm_move: true }) }));
    expect(confirm).toHaveBeenCalledOnce();
    confirm.mockRestore();
  });

});
