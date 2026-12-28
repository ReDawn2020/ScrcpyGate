import { mount, flushPromises } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import Push from '../../src/admin/Push.vue';

it('isolates channel drafts and includes only active provider fields in a save', async () => {
  const config = {
    provider: 'custom',
    configured: true,
    events: [],
    samples: { test: { title: 'Test', message: 'body' } },
    method: 'POST',
    template_custom: true,
  };
  const fetcher = vi.fn(async (url: string, options: RequestInit) => {
    if (url.endsWith('/push')) return Response.json(config);
    return Response.json({ configs: ['Blue'], items: [] });
  });
  vi.stubGlobal('fetch', fetcher);
  const page = mount(Push);
  await flushPromises();
  const provider = page.get('select[name="channel"]');
  expect(provider.findAll('option')).toHaveLength(2);
  await page.get('input[name="qq"]').setValue('123456');
  await page.findAll('form')[1].trigger('submit');
  await flushPromises();
  const test = fetcher.mock.calls.find(([url]) => url.endsWith('/push/test'))!;
  expect(JSON.parse(String(test[1].body))).toEqual({ qq: '123456', event: 'test' });
  await page.get('input[type="url"]').setValue('https://example.org/first');
  await provider.setValue('gocqhttp');
  await page.get('input[type="url"]').setValue('http://napcat:3000');
  await page.get('input[type="password"]').setValue('draft');
  await provider.setValue('custom');
  expect(page.get<HTMLInputElement>('input[type="url"]').element.value).toBe('https://example.org/first');
  await provider.setValue('gocqhttp');
  expect(page.get('button[type="submit"][name="test"]').attributes('disabled')).toBeDefined();
  await page.get('form').trigger('submit');
  await flushPromises();
  const put = fetcher.mock.calls.find(([, options]) => options.method === 'PUT')!;
  expect(JSON.parse(String(put[1].body))).not.toHaveProperty('params');
  expect(JSON.parse(String(put[1].body))).toMatchObject({
    provider: 'gocqhttp',
    token: 'draft',
    url: 'http://napcat:3000',
    template: null,
  });
  page.unmount();
});
