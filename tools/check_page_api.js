// Use the real route manifest and adapter: a local viewer handler must never
// intercept a device-wide admin command, even with a live socket in this tab.
'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');
const manifest = require('../server/internal/web/pages.json');
const source = name => fs.readFileSync(require.resolve('../static/shared/' + name + '.js'), 'utf8');

function fixture() {
  const requests = [];
  const document = Object.assign(new EventTarget(), {
    cookie: '', hidden: false, querySelector: () => null, getElementById: () => null,
  });
  const window = Object.assign(new EventTarget(), {
    document, location: new URL('https://fixture.invalid/mirror'), ScrcpyGateConfig: manifest,
    setTimeout, clearTimeout, setInterval, clearInterval, AbortController, performance,
    async fetch(url, options) {
      requests.push([options.method, new URL(url).pathname, options.body && JSON.parse(options.body)]);
      return Response.json({ok: true});
    },
  });
  const ctx = vm.createContext({window, document, URL, Headers, FormData, Blob, AbortController, CustomEvent, performance});
  for (const name of ['api', 'session', 'raw-v2', 'mirror-transport', 'v2-adapter']) vm.runInContext(source(name), ctx, {filename: name + '.js'});
  return {requests, api: window.ScrcpyGateApi, state: window.ScrcpyGateV2.state};
}

test('workbench drawers release both diagnostic subscriptions and respect required password changes', () => {
  const page = source('mirror-page');
  const node = () => {
    const classes = new Set();
    return {classList:{add:k=>classes.add(k),remove:k=>classes.delete(k),contains:k=>classes.has(k)},
      setAttribute(){}, removeAttribute(){}, focus(){}};
  };
  let subscriptions = 0, admin = false;
  const record = () => ({subscribe(){ subscriptions++; return () => subscriptions--; }});
  const noop = () => {};
  const ctx = vm.createContext({document:{body:node(),getElementById:node}, mirrorIsAdmin:()=>admin,
    rememberPanelOpener:noop, releasePanelFocus:noop, tlRenderAll:noop, tlRenderSession:noop, tlRenderRaw:noop,
    timelineApi:record, rawApi:record, tlUnsubscribe:null, tlRawUnsubscribe:null, tlArchiveDialog:node(),
    forcedPasswordChange:false, upPasswordForm:null, upCur:node(), upRenderIdentity:noop, upRenderExpiry:noop});
  for (const id of ['vp','tl','up','ap']) { ctx[id+'Panel']=node(); ctx[id+'Backdrop']=node(); }
  for (const name of ['dialogOpen','dialogClose','openWorkbenchDrawer','tlOpen','tlClose','tlSubscribeRaw','tlUnsubscribeRaw','upOpen','upClose']) {
    const start = page.indexOf('      function '+name+'(');
    assert.notEqual(start,-1,name);
    vm.runInContext(page.slice(start,page.indexOf('\n      }',start)+8),ctx);
  }
  ctx.tlOpen(); assert.equal(subscriptions,0);
  admin=true;
  ctx.tlOpen(); ctx.tlOpen(); assert.equal(subscriptions,2);
  ctx.forcedPasswordChange=true;
  ctx.upOpen(); ctx.upClose(); ctx.tlOpen();
  assert.equal(subscriptions,0);
  assert.ok(ctx.upPanel.classList.contains('open'));
  assert.ok(!ctx.tlBackdrop.classList.contains('open'));
});

test('admin stop and release POST to the selected device without touching this viewer', async () => {
  const {requests, api, state} = fixture();
  const socket = {readyState: 1, send: assert.fail};
  Object.assign(state, {controlSocket: socket, deviceId: 'A', controlOwnership: true});
  const params = {deviceId: 'B #2'};
  await api.configured('devices.stop', {params});
  await api.configured('devices.release', {params});
  assert.deepEqual(requests, [
    ['POST', '/api/devices/B%20%232/mirror/stop', undefined],
    ['POST', '/api/devices/B%20%232/control/release', undefined],
  ]);
  assert.equal(state.controlSocket, socket);
  assert.equal(state.controlOwnership, true);
  assert.equal(state.deviceId, 'A');
  assert.match(source('admin-page'), /configured\('devices\.stop'/);
  assert.match(source('devices-page'), /configured\('devices\.release'/);
  assert.match(source('devices-page'), /configured\('devices\.stop'/);
});

test('leaving a viewer uses only its own binding, never a device-wide fallback', async () => {
  const {requests, api, state} = fixture();
  assert.equal(manifest.endpoints['sessions.stop'], undefined);
  Object.assign(state, {deviceId: 'A', session: {client_id: 'mine'}, viewerToken: 'reservation'});
  await api.configured('sessions.stop', {params: {deviceId: 'B'}});
  assert.equal(state.deviceId, 'A');
  const pending = api.configured('sessions.stop', {params: {deviceId: 'A', admin: true, clientId: 'other'}});
  assert.equal(state.deviceId, null);
  state.deviceId = 'next';
  await pending;
  assert.equal(state.deviceId, 'next');
  await api.configured('sessions.stop', {params: {deviceId: 'next'}});
  assert.deepEqual(requests, [
    ['POST', '/api/devices/A/mirror/stop-self', {client_id: 'mine', viewer_token: 'reservation'}],
  ]);
});

// Keep shared defaults ahead of the page-specific overrides on every admin route.
test('admin pages share one stylesheet for navigation and theme tokens', () => {
  for (const [page,assets] of Object.entries(manifest.scripts)) {
    const css = assets.filter(a => a.includes('.css'));
    const shell = css.filter(a => a.includes('/admin-shell.css'));
    const admin = page !== 'login.html' && page !== 'mirror.html';
    assert.equal(shell.length, Number(admin), page);
    if (!admin) continue;
    const local = css.find(a => a.includes('/'+page.replace('.html','-page.css')));
    if (local) assert.ok(css.indexOf(shell[0]) < css.indexOf(local), page);
  }
});

// Go returns structured notices. Switching languages should not need a second inbox request.
test('the mirror inbox localizes live notices and sends numeric read IDs without V2', async () => {
  const calls = [];
  let lang = 'zh-CN', translate, click, markAll;
  const list = {querySelectorAll:() => [{
    addEventListener:(_, handler) => { click = handler; },
    getAttribute:name => name === 'data-notify-id' ? '42' : ''
  }]};
  const all = {addEventListener:(_, handler) => { markAll = handler; }};
  const document = {addEventListener() {}, getElementById:id => ({'notify-list':list,'notify-mark-all':all})[id]};
  const window = {ScrcpyGateConfig:manifest,ScrcpyGateI18n:{getLang:() => lang, on:fn => { translate = fn; }}};
  for (const name of ['api','session','page-runtime','mirror-notifications','audit-mapping']) {
    vm.runInNewContext(fs.readFileSync(require.resolve('../static/shared/'+name+'.js'),'utf8'),{window, document});
  }
  window.ScrcpyGateApi.request = async (path, options) => {
    calls.push([path, options.method, JSON.stringify(options.body)]);
    if (options.method === 'POST') return {unread:options.body.all ? 0 : 1};
    return {unread:2, items:[{id:42, kind:'device_unavailable', data:{device:'A<B'}, severity:'warning'}]};
  };
  await window.ScrcpyGateMirrorNotifications.create().load();
  assert.match(list.innerHTML,/设备「A&lt;B」已被停用或删除/);
  lang = 'en-US';
  translate();
  assert.match(list.innerHTML,/Device &quot;A&lt;B&quot; was disabled or removed/);
  click();
  await new Promise(setImmediate);
  assert.equal(all.disabled,false);
  markAll();
  await new Promise(setImmediate);
  assert.equal(all.disabled,true);
  assert.deepEqual(calls, [
    ['/api/notifications','GET',undefined],
    ['/api/notifications/read','POST','{"ids":[42]}'],
    ['/api/notifications/read','POST','{"all":true}']
  ]);
});

// A localized warning must not hide a failed event or rewrite the exported record.
test('audit labels follow the locale and the strongest event signal', () => {
  let lang = 'zh-CN';
  const window = {ScrcpyGateI18n:{getLang:() => lang}};
  for (const name of ['session','audit-mapping']) vm.runInNewContext(source(name), {window, document:{addEventListener() {}}});
  const labels = window.ScrcpyGateDashboard;
  const event = Object.freeze({action:'mirror_start',severity:'error',outcome:'success',reason:'device_offline'});
  assert.equal(labels.title(event),'设备离线');
  assert.equal(labels.resultClass(event),'fail');
  assert.equal(labels.resultLabel(event),'失败');
  lang = 'en-US';
  assert.equal(labels.title(event),'Device offline');
  assert.equal(labels.runtimeEventLabel('http.request'),'HTTP request');
  assert.equal(labels.resultClass({action:'login',outcome:'success'}),'success');
  assert.equal(labels.resultClass({severity:'warning',outcome:'success'}),'denied');
  assert.equal(event.outcome,'success');
});

// Shared UI helpers keep attribute values safe and expiry dates local across time zones.
test('shared UI escapes attributes and counts calendar days through local midnight', () => {
  const window = {}, document = {addEventListener() {}};
  for (const name of ['page-runtime','session']) {
    vm.runInNewContext(fs.readFileSync(require.resolve('../static/shared/'+name+'.js'),'utf8'), {window, document, Date});
  }
  const {escapeHtml} = window.ScrcpyGateUi;
  assert.equal(escapeHtml(`<&"'>`),'&lt;&amp;&quot;&#39;&gt;');
  assert.deepEqual([null,undefined,0,false].map(escapeHtml),['','','0','false']);
  const {timestampDate,fmtTs,dateStr,calendarDaysUntil,expiryEpoch} = window.ScrcpyGateSession;
  const end = new Date();
  end.setDate(end.getDate()+30);
  end.setHours(23,59,59,0);
  for (const value of [end, end.getTime(), String(end.getTime()/1000), fmtTs(end), dateStr(end)]) {
    assert.equal(calendarDaysUntil(value),30);
  }
  assert.equal(timestampDate(dateStr(end)).getHours(),0);
  assert.equal(timestampDate('99999999999999999'),null);
  assert.equal(calendarDaysUntil(''),null);
  assert.equal(calendarDaysUntil('invalid'),null);
  assert.equal(expiryEpoch('2026-03-08'),new Date(2026,2,8,23,59,59).getTime()/1000);
  assert.equal(expiryEpoch(''),null);
});

// Replacing a status must clear stale error styling without interpreting markup.
test('shared status messages are plain text and reset the previous tone', () => {
  const window = {}, node = {dataset:{}};
  const document = {addEventListener(){},getElementById:() => node};
  vm.runInNewContext(fs.readFileSync(require.resolve('../static/shared/page-runtime.js'),'utf8'), {window, document});
  const status = window.ScrcpyGateUi.setStatus.bind(null,'notice');
  status('<error>', 'error');
  assert.equal(node.textContent,'<error>');
  assert.equal(node.dataset.tone,'error');
  status('saved');
  assert.equal(node.dataset.tone,'');
});
