import { mount, flushPromises } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import Site from '../../src/settings/Site.vue';

it('saves site record retention while keeping the runtime site editor separate', async () => {
  const settings = {
    accessLogEnabled: true,
    accessRetentionDays: 7,
    expiryReminderDays: 3,
    logRetentionDays: 30,
    runtimeRetentionDays: 30,
  };
  const fetcher = vi.fn(async (url: string, options: RequestInit) =>
    url.includes('/video/runtime')
      ? Response.json({ area: 'site', revision: 's', values: {}, fields: [], diagnostics: [] })
      : Response.json({ settings, version: '1.1.0', timezone: 'UTC', serverTime: 1 }),
  );
  vi.stubGlobal('fetch', fetcher);
  const page = mount(Site);
  await flushPromises();
  await page.get('select').setValue('15');
  await page.get('form').trigger('submit');
  await flushPromises();
  const [, options] = fetcher.mock.calls.find(
    ([url, options]) => url.endsWith('/api/admin/settings') && options.method === 'PUT',
  )!;
  expect(JSON.parse(String(options.body))).toMatchObject({ accessRetentionDays: 15, logRetentionDays: 30 });
  expect(page.find('[role="switch"][aria-label="网页分发"]').exists()).toBe(false);
  page.unmount();
});

async function webPage(initial: boolean, reject = false) {
  const changes: unknown[] = [];
  const fake = async (url: string, options: RequestInit) => {
    if (url.includes('/video/runtime'))
      return Response.json({ area: 'site', revision: 's', values: {}, fields: [], diagnostics: [] });
    if (url.endsWith('/api/admin/settings/web') && options.method === 'PUT') {
      const body = JSON.parse(String(options.body));
      changes.push(body);
      if (reject) return Response.json({detail: 'admin required'}, {status: 403});
      return Response.json({enabled: body.enabled});
    }
    return Response.json({settings: {accessRetentionDays: 7, accessLogEnabled: true}, webEnabled: initial});
  };
  vi.stubGlobal('fetch', fake);
  const page = mount(Site);
  await flushPromises();
  return { page, changes };
}

it('confirms stopping page delivery, cancel leaves it active and preserves unrelated edits', async () => {
  const {page, changes} = await webPage(true);
  await page.get('select').setValue('15');
  const toggle = page.get('[role="switch"][aria-label="网页分发"]');
  expect(toggle.attributes('aria-checked')).toBe('true');
  await toggle.trigger('click');
  expect(page.get('dialog').text()).toContain('SG远程');
  expect(changes).toEqual([]);
  await page.get('dialog footer button').trigger('click');
  expect(changes).toEqual([]);
  expect(page.find('dialog').exists()).toBe(false);
  await toggle.trigger('click');
  await page.get('dialog footer .danger').trigger('click');
  await flushPromises();
  expect(changes).toEqual([{enabled: false}]);
  expect(toggle.attributes('aria-checked')).toBe('false');
  expect((page.get('select').element as HTMLSelectElement).value).toBe('15');
  page.unmount();
});

it('lets the installed administrator turn web delivery back on in one step', async () => {
  vi.stubGlobal('RedawnClient', {panel:true, admin:true});
  const {page, changes} = await webPage(false);
  const toggle = page.get('[role="switch"][aria-label="网页分发"]');
  expect(toggle.attributes('aria-checked')).toBe('false');
  await toggle.trigger('click');
  await flushPromises();
  expect(changes).toEqual([{enabled: true}]);
  expect(toggle.attributes('aria-checked')).toBe('true');
  page.unmount();
});

it('keeps the last confirmed web state on permissions failure', async () => {
  const {page} = await webPage(false, true);
  const toggle = page.get('[role="switch"][aria-label="网页分发"]');
  await toggle.trigger('click');
  await flushPromises();
  expect(toggle.attributes('aria-checked')).toBe('false');
  expect(page.find('[role="alert"]').exists()).toBe(true);
  page.unmount();
});
