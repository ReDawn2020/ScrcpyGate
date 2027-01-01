import { mount, flushPromises } from '@vue/test-utils';
import { expect, it, vi } from 'vitest';
import Site from '../../src/settings/Site.vue';

async function screen(rdsSupported: boolean, externalAvailable = false) {
  const changes: Record<string,string>[] = [];
  vi.stubGlobal('fetch', async (url: string, options: RequestInit) => {
    if (url.includes('/video/runtime')) return Response.json({area:'site', revision:'s', values:{},fields:[],diagnostics:[]});
    if (!url.endsWith('/settings/rds')) return Response.json({settings:{accessLogEnabled:true},webEnabled:false,rdsSupported});
    if (options.method === 'PUT') {
      const body = JSON.parse(String(options.body));
      changes.push(body);
      if (body.action === 'enable')
        return Response.json({configured:true,enabled:true,state:'approval',fingerprint:'12ABC456'});
      if (body.action === 'external')
        return Response.json({configured:false,enabled:true,external:true,externalAvailable:true,state:'external'});
    }
    return Response.json({configured:false,enabled:false,state:'disabled',externalAvailable});
  });
  const page = mount(Site);
  await flushPromises();
  return {page,changes};
}
it('keeps the RDS UI off older servers',async()=>{
  const {page}=await screen(false);
  expect(page.find('.rds-card').exists()).toBe(false);
  page.unmount();
});
it('never puts a code in the retention form or status, displays approval and asks before disabling',async()=>{
  const {page,changes}=await screen(true);
  await page.get('.rds-card input[type="password"]').setValue('rds_test');
  await page.get('.rds-card [role=switch]').trigger('click');
  await flushPromises();
  expect(changes).toEqual([{action:'enable',code:'rds_test'}]);
  expect(page.text()).toContain('12ABC456');
  expect(page.html()).not.toContain('rds_test');
  await page.get('.rds-card [role=switch]').trigger('click');
  expect(changes).toHaveLength(1);
  await page.get('dialog footer .danger').trigger('click');
  await flushPromises();
  expect(changes.at(-1)).toEqual({action:'disable'});
  page.unmount();
});
it('lets the admin choose a detected RDC without a registration',async()=>{
  const {page,changes}=await screen(true,true);
  await page.get('[data-rdc="external"]').trigger('click');
  expect(page.find('.rds-card input[type="password"]').exists()).toBe(false);
  await page.get('.rds-card [role=switch]').trigger('click');
  await flushPromises();
  expect(changes).toEqual([{action:'external'}]);
  page.unmount();
});
