import { mount, flushPromises } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import Users from '../../src/resources/Users.vue';

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('../../src/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  request,
}));

const operator = { username: 'operator', role: 'user', enabled: true, expires_at: null, alas_visible: true };
const permissions = { users: [operator], devices: [], permissions: [] };

describe('Users', () => {
  beforeEach(() => { request.mockReset(); });

  it('loads users from the server and saves account role changes', async () => {
    request.mockImplementation((path: string, options?: { method?: string }) => {
      if (path === '/api/admin/users' && options?.method === 'PUT') return Promise.resolve({ users: [] });
      if (path === '/api/admin/permissions') return Promise.resolve(permissions);
      return Promise.resolve({ assignments: [] });
    });
    const wrapper = mount(Users);
    expect(request.mock.calls.map(([path]) => path)).toEqual([
      '/api/admin/permissions', '/api/admin/alas/permissions', '/api/admin/alas/configs',
    ]);
    await flushPromises();
    expect(wrapper.text()).toContain('operator');
    await wrapper.get('button[data-action="edit"]').trigger('click');
    await wrapper.get('select[name="role"]').setValue('admin');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(request.mock.calls.find((call) => call[0] === '/api/admin/users' && call[1]?.method === 'PUT')).toEqual([
      '/api/admin/users',
      expect.objectContaining({
        method: 'PUT',
        body: expect.objectContaining({ username: 'operator', role: 'admin' }),
      }),
    ]);
  });

  it('shows accounts and device permissions when the optional ALAS service is unavailable', async () => {
    request.mockImplementation((path: string) => {
      if (path === '/api/admin/permissions')
        return Promise.resolve({
          users: [operator],
          devices: [{ device_id: 'phone', name: 'Phone', enabled: true }],
          permissions: [],
        });
      if (path === '/api/admin/alas/permissions') return Promise.resolve({ assignments: [] });
      return Promise.resolve({
        configs: [],
        runtime_configs: [],
        bound_configs: [],
        error: 'ALAS is not configured',
      });
    });
    const wrapper = mount(Users);
    await flushPromises();
    expect(wrapper.text()).toContain('operator');
    await wrapper
      .findAll('button')
      .find((button) => button.text().includes('权限'))!
      .trigger('click');
    await flushPromises();
    expect(wrapper.text()).toContain('Phone');
    expect(wrapper.get('dialog').text()).toContain('ALAS 配置');
  });

  it('does not preselect device-only mappings and reuses their device on an explicit grant', async () => {
    request.mockImplementation(async (path: string) => {
      if (path === '/api/admin/alas/permissions') return {
        assignments: [{ username: '', device_only: true, config_name: 'farm', device_id: 'phone' }],
      };
      if (path === '/api/admin/alas/config-matches') return {
        matches: [{ state: 'matched', device_id: 'other', config_name: 'farm' }],
      };
      return {
        users: [{ username: 'operator', role: 'user', enabled: true }], permissions: [],
        devices: [{ device_id: 'phone', name: 'Phone' }, { device_id: 'other', name: 'Other' }],
      };
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.get('button.primary').trigger('click');
    await flushPromises();
    const row = wrapper.findAll('dialog .grant-row').find(item => item.text().includes('farm'))!;
    expect((row.get('input').element as HTMLInputElement).checked).toBe(false);
    await row.get('input').setValue(true);
    expect((row.get('select').element as HTMLSelectElement).value).toBe('phone');
    expect(row.get('select').attributes('disabled')).toBeDefined();
    expect((row.findAll('input')[1].element as HTMLInputElement).checked).toBe(false);
    wrapper.unmount();
  });

  it('discards permission edits when canceled and keeps the original snapshot on reopen', async () => {
    const rows = {
      username: 'operator',
      device_id: 'phone',
      public_device_id: 'phone',
      assigned: false,
      can_view: false,
      can_control: false,
      device_enabled: true,
      effective: false,
    };
    request.mockImplementation((path: string, options?: { method?: string }) => {
      if (path === '/api/admin/permissions')
        return Promise.resolve({
          users: [operator],
          devices: [{ device_id: 'phone', name: 'Phone', enabled: true }],
          permissions: [{ ...rows }],
        });
      if (path === '/api/admin/alas/permissions')
        return Promise.resolve({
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
        });
      if (path === '/api/admin/alas/configs') return Promise.resolve({ configs: ['farm', 'unbound'] });
      return Promise.resolve({});
    });
    const wrapper = mount(Users);
    await flushPromises();
    const open = () =>
      wrapper
        .findAll('button')
        .find((button) => button.text().includes('权限'))!
        .trigger('click');
    await open();
    await flushPromises();
    const dialog = wrapper.get('dialog');
    await dialog.find('input[type="checkbox"]').setValue(true);
    const unbound = dialog.findAll('.grant-row').find((row) => row.text().includes('unbound'))!;
    await unbound.get('input[type="checkbox"]').setValue(true);
    await dialog
      .findAll('button')
      .find((button) => button.text().includes('取消'))!
      .trigger('click');
    await open();
    await flushPromises();
    const reopened = wrapper.get('dialog');
    expect((reopened.find('input[type="checkbox"]').element as HTMLInputElement).checked).toBe(false);
    const reopenedUnbound = reopened.findAll('.grant-row').find((row) => row.text().includes('unbound'))!;
    expect((reopenedUnbound.get('input[type="checkbox"]').element as HTMLInputElement).checked).toBe(false);
    expect(
      request.mock.calls.some(
        ([path, options]) => path === '/api/admin/users/operator/permissions' && options?.method === 'PUT',
      ),
    ).toBe(false);
  });

  it('creates an explicitly permanent account with a single default and public device grants', async () => {
    request.mockImplementation(async (path: string) => {
      if (path === '/api/admin/users') return { users: [] };
      if (path === '/api/admin/permissions') return {
        users: [],
        devices: [{ device_id: 'internal', public_id: 'public', name: 'Phone' }], permissions: [],
      };
      if (path === '/api/admin/alas/permissions') return { assignments: [] };
      if (path === '/api/admin/alas/configs') return { configs: ['farm', 'other'] };
      if (path === '/api/admin/alas/config-matches') return {
        matches: ['farm', 'other'].map(config_name => ({ config_name, device_id: 'public', state: 'matched' })),
      };
      return {};
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.get('button.primary').trigger('click');
    await flushPromises();
    await wrapper.get('input[autocomplete=username]').setValue('newuser');
    await wrapper.get('input[autocomplete=new-password]').setValue('long-test-password');
    await wrapper.get('#user-form').trigger('submit');
    expect(wrapper.get('dialog [role=alert]').text()).toContain('到期时间');
    await wrapper.findAll('#user-form > .check input')[3].setValue(true);
    for (const row of wrapper.findAll('.grant-row')) await row.get('input').setValue(true);
    await wrapper.findAll('input[type=radio]')[1].setValue();
    await wrapper.get('#user-form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/users', expect.objectContaining({ body: expect.objectContaining({ expires_at: null }) }));
    expect(request).toHaveBeenCalledWith('/api/admin/users/newuser/permissions', { method: 'PUT', body: {
      device_permissions: [{ device_id: 'public', can_view: true, can_control: false }],
      alas_assignments: [
        expect.objectContaining({ config_name: 'farm', device_id: 'public', is_default: false }),
        expect.objectContaining({ config_name: 'other', device_id: 'public', is_default: true }),
      ],
    } });
  });

  it('edits expiry as local datetime and sends Unix seconds', async () => {
    request.mockImplementation((path: string, options?: { method?: string }) => {
      if (path === '/api/admin/users' && options?.method === 'PUT') return Promise.resolve({ users: [] });
      if (path === '/api/admin/permissions')
        return Promise.resolve({
          ...permissions, users: [{ ...operator, expires_at: 1700000000 }],
        });
      return Promise.resolve({ assignments: [] });
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.get('button[data-action="edit"]').trigger('click');
    const expiry = wrapper.get('input[type="datetime-local"]');
    const initial = new Date(1700000000 * 1000 - new Date(1700000000 * 1000).getTimezoneOffset() * 60_000)
      .toISOString()
      .slice(0, 19);
    expect((expiry.element as HTMLInputElement).value).toBe(initial);
    await expiry.setValue('2030-05-06T07:08');
    await wrapper.get('#user-form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenCalledWith(
      '/api/admin/users',
      expect.objectContaining({
        body: expect.objectContaining({
          expires_at: Math.floor(new Date('2030-05-06T07:08').valueOf() / 1000),
        }),
      }),
    );
  });

  it('omits assignments on a failed read instead of clearing them in the matrix', async () => {
    request.mockImplementation(async (path: string) => {
      if (path === '/api/admin/permissions') return {
        users: [{ username: 'u', role: 'user', enabled: true }],
        devices: [{ device_id: 'internal', public_id: 'public', name: 'Phone' }],
        permissions: [{ username: 'u', device_id: 'internal', public_device_id: 'public', can_view: true, can_control: false }],
      };
      if (path === '/api/admin/alas/permissions') throw new Error('unavailable');
      return {};
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.findAll('button').find(button => button.text() === '权限')!.trigger('click');
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/users/u/permissions', {
      method: 'PUT', body: { device_permissions: [{ device_id: 'public', can_view: true, can_control: false }] },
    });
  });

  it.each(['device', 'binding'])('refuses a stale draft after a concurrent %s grant', async (kind) => {
    let changed = false;
    request.mockImplementation(async (path: string) => {
      if (path === '/api/admin/permissions') return {
        ...permissions,
        devices: [{ device_id: 'phone', name: 'Phone' }],
        permissions: changed && kind === 'device' ? [{ username: 'operator', device_id: 'other', can_view: true }] : [],
      };
      if (path === '/api/admin/alas/permissions') return {
        assignments: changed && kind === 'binding' ? [{ username: 'operator', config_name: 'new' }] : [],
      };
      return {};
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.findAll('button').find(button => button.text() === '权限')!.trigger('click');
    await wrapper.get('dialog input').setValue(true);
    changed = true;
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(wrapper.get('dialog [role=alert]').text()).toContain('权限已变更');
    expect(request.mock.calls.some(([, options]) => options?.method === 'PUT')).toBe(false);
  });

  it('keeps read-only rights on reselect and move, ignoring unrelated account changes', async () => {
    const binding = { username: 'operator', config_name: 'farm', device_id: 'a', can_run: false, can_edit: false, is_default: true };
    let changed = false;
    request.mockImplementation(async (path: string) => {
      if (path === '/api/admin/permissions') return {
        ...permissions,
        devices: ['a', 'b'].map(device_id => ({ device_id, name: device_id })),
        permissions: ['a', 'b'].map(device_id => ({ username: 'operator', device_id, can_view: true })),
      };
      if (path === '/api/admin/alas/permissions') return {
        assignments: changed ? [binding, { ...binding, username: 'someone' }] : [binding],
      };
      return {};
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.findAll('button').find(button => button.text() === '权限')!.trigger('click');
    const row = wrapper.findAll('.grant-row').find(item => item.text().includes('farm'))!;
    await row.get('input').setValue(false);
    await row.get('input').setValue(true);
    await row.get('select').setValue('b');
    changed = true;
    await wrapper.get('dialog button.primary').trigger('click');
    await flushPromises();
    expect(request).toHaveBeenCalledWith('/api/admin/users/operator/permissions', {
      method: 'PUT', body: expect.objectContaining({ alas_assignments: [
        expect.objectContaining({ device_id: 'b', can_run: false, can_edit: false, is_default: true }),
      ] }),
    });
  });

  it('normalizes integer account flags from the Go API before editing and saving', async () => {
    request.mockImplementation((path: string, options?: { method?: string }) => {
      if (path === '/api/admin/users' && options?.method === 'PUT') return Promise.resolve({ users: [] });
      if (path === '/api/admin/permissions')
        return Promise.resolve({
          ...permissions, users: [{ ...operator, must_change_password: 1, password_reminder_pending: 0 }],
        });
      return Promise.resolve({ assignments: [] });
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper.get('button[data-action="edit"]').trigger('click');
    const mustChange = wrapper.findAll('input[type="checkbox"]')[1];
    expect((mustChange.element as HTMLInputElement).checked).toBe(true);
    await wrapper.get('#user-form').trigger('submit');
    await flushPromises();
    expect(request).toHaveBeenCalledWith(
      '/api/admin/users',
      expect.objectContaining({ body: expect.objectContaining({ must_change_password: true }) }),
    );
  });

  it('keeps a typed duplicate username in account creation mode', async () => {
    request.mockImplementation((path: string) =>
      path === '/api/admin/permissions' ? Promise.resolve(permissions) : Promise.resolve({ assignments: [] }),
    );
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper
      .findAll('button')
      .find((button) => button.text().includes('添加用户'))!
      .trigger('click');
    await wrapper.get('input[autocomplete="username"]').setValue('operator');
    expect(wrapper.get('dialog').text()).toContain('添加账户');
    expect((wrapper.get('input[autocomplete="username"]').element as HTMLInputElement).disabled).toBe(false);
    expect((wrapper.get('input[autocomplete="new-password"]').element as HTMLInputElement).required).toBe(true);
    await wrapper.get('input[autocomplete="new-password"]').setValue('a-long-password');
    await wrapper.get('#user-form').trigger('submit');
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain('该用户名已存在');
    expect(request.mock.calls.some(([path, options]) => path === '/api/admin/users' && options?.method === 'PUT')).toBe(
      false,
    );
  });

  it('confirms deletion with the administrator password expected by the server', async () => {
    request.mockImplementation((path: string, options?: { method?: string }) => {
      if (path === '/api/admin/users/operator' && options?.method === 'DELETE') return new Promise(() => {});
      if (path === '/api/admin/permissions') return Promise.resolve(permissions);
      return Promise.resolve({ assignments: [] });
    });
    const wrapper = mount(Users);
    await flushPromises();
    await wrapper
      .findAll('button')
      .find((button) => button.text().includes('删除'))!
      .trigger('click');
    await flushPromises();
    await wrapper.get('dialog input[type="password"]').setValue('admin-pass');
    await wrapper
      .findAll('dialog button')
      .find((button) => button.text().includes('确认删除'))!
      .trigger('click');
    await flushPromises();
    expect(wrapper.get('dialog .danger').attributes('disabled')).toBeDefined();
    expect(wrapper.get('dialog .danger').text()).toContain('删除中');
    wrapper.unmount();
    expect(request).toHaveBeenCalledWith(
      '/api/admin/users/operator',
      expect.objectContaining({ method: 'DELETE', body: { current_password: 'admin-pass' } }),
    );
  });
});
