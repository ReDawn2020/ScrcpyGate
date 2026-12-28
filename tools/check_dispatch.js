// Offline page entrypoints: real dispatcher, session and adapters, with only the DOM and HTTP mocked.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const {endpoints, scripts} = require('../server/internal/web/pages.json');
const flush = () => new Promise(resolve => setImmediate(resolve));

function client(page, reply = () => ({ok:true})) {
  const requests = [], storage = new Map();
  const meta = page === 'login' ? null : {content:'initial', setAttribute(key, value) { this[key] = value; }};
  const document = Object.assign(new EventTarget(), {
    visibilityState:'visible', querySelector: s => s === 'meta[name="csrf-token"]' ? meta : null,
    querySelectorAll: () => [], getElementById: () => null
  });
  const location = {origin:'http://fixture.test', protocol:'http:', pathname:'/' + page,
    replace(path) { this.href = path; }};
  const window = Object.assign(new EventTarget(), {
    document, location, performance, setTimeout, clearTimeout,
    localStorage:{getItem:key => storage.get(key), setItem:(key, value) => storage.set(key, value)},
    async fetch(url, options) {
      const {pathname, search} = new URL(url, location.origin);
      const request = {path:pathname + search, method:options.method || 'GET', headers:options.headers,
        body:options.body && JSON.parse(options.body)};
      requests.push(request);
      const result = await reply(request);
      return result instanceof Response ? result : Response.json(result);
    }
  });
  const context = vm.createContext({window, document, fetch:window.fetch, URL, Headers, Blob, FormData,
    performance, AbortController, CustomEvent, clearTimeout, setTimeout});
  const load = name => vm.runInContext(fs.readFileSync(require.resolve('../static/shared/' + name), 'utf8'), context, {filename:name});
  // The server injects configuration after the common scripts, before the page-specific ones.
  load('api.js');
  if (page !== 'login') load('session.js');
  window.ScrcpyGateConfig = {endpoints};
  for (const tag of scripts[page + '.html']) {
    const adapter = tag.match(/\/shared\/((?:raw-v2|mirror-transport|v2-adapter|alas-api|users-api)\.js)"/);
    if (adapter) load(adapter[1]);
  }
  return {api:window.ScrcpyGateApi, session:window.ScrcpyGateSession, window, document, requests, meta, storage, load};
}

test('device polls only signal ALAS on first load, principal switch or availability change', async () => {
  let enabled = false, username = 'first';
  const {api, session, window} = client('mirror', () => ({user:{username,role:'user'}, devices:[], alas_enabled:enabled}));
  const changes = [];
  window.addEventListener('scrcpygate:workbench-alas-availability', e => changes.push(e.detail.enabled));
  await session.start();
  const poll = () => api.configured('devices.list', {cache:false});
  await poll(); await poll();
  enabled = true;
  await poll(); await poll();
  username = 'next';
  await poll();
  assert.deepEqual(changes, [false, true, true]);
});

test('a failed snapshot connection does not fan out to legacy device APIs', async () => {
  const {api, requests} = client('mirror', () => { throw new TypeError('offline'); });
  await assert.rejects(api.configured('devices.list', {cache:false}));
  assert.deepEqual(requests.map(r => r.path), ['/api/workbench/snapshot']);
});

test('only a current workbench snapshot can change the cached principal', async () => {
  let user = {username:'owner', role:'admin'};
  const {api, session, window} = client('mirror', () => ({user, devices:[]}));
  const changes = [];
  window.addEventListener('scrcpygate:principal-changed', () => changes.push(session.current().username));
  const initial = await session.start();
  const snapshot = () => api.configured('devices.list', {query:{permission:'watch'}, cache:false});
  await snapshot();
  user = {username:'owner', role:'user'};
  await snapshot();
  assert.equal((await session.start()).isAdmin, false);
  session.syncPrincipal({username:'owner', role:'admin'}, initial);
  assert.equal(session.current().isAdmin, false);
  user = {username:'next', role:'user'};
  await session.start({force:true});
  assert.deepEqual(changes, ['owner', 'next']);
});

test('logs use direct routes without loading the workbench or dashboard adapter', async () => {
  const {api, requests} = client('logs');
  assert.doesNotMatch(scripts['logs.html'].join(' '), /v2-adapter|dashboard-state|admin-dashboard/);
  for (const [name, path, method] of [
    ['list','runtime-logs','GET'], ['audit','logs','GET'], ['audit.facets','logs/facets','GET'],
    ['audit.detail','logs/event%2F42','GET'], ['export','logs/export','POST'],
    ['integrity','logs/integrity-check','POST'], ['storage','logs/storage','GET'],
    ['cleanup','logs/cleanup','POST']
  ]) {
    await api.configured('logs.' + name, {params:{id:'event/42'}});
    assert.equal(requests.at(-1).path, '/api/admin/' + path);
    assert.equal(requests.at(-1).method, method);
  }
});

test('log export accepts ZIP bytes and legacy JSON without treating errors as downloads', async () => {
  const bytes = new Uint8Array([80,75,255,0]);
  const {api, window, requests} = client('logs', ({headers,method,path}) => {
    assert.equal(method, 'POST');
    assert.match(path, /^\/api\/admin\/logs\/export-full\?runtime_only=(true|false)$/);
    assert.equal(headers.get('X-CSRF-Token'), 'initial');
    assert.equal(headers.get('Accept'), 'application/zip');
    if (requests.length === 1) return new Response(bytes, {headers:{'Content-Type':'application/zip'}});
    if (requests.length === 2) return {encoding:'base64',content:Buffer.from(bytes).toString('base64')};
    return Response.json({error:'export_busy'}, {status:409});
  });
  window.atob = atob;
  const download = runtime_only => api.configured('logs.export.full', {query:{runtime_only}, body:{}, accept:'application/zip'});
  for (const runtime_only of [true, false]) {
    const blob = await download(runtime_only);
    assert.deepEqual(new Uint8Array(await blob.arrayBuffer()), bytes);
    assert.equal(blob.type, 'application/zip');
  }
  await assert.rejects(download(true), e => e.detail.status === 409);
});

test('a direct route cannot shadow a local operation, even through a legacy shortcut', async () => {
  const {api, requests} = client('site');
  assert.throws(() => api.register({first() {}, 'auth.logout'() {}}), {code:'API_ROUTE_CONFLICT'});
  assert.equal(api.isConfigured('first'), false, 'a failed batch must not register any handlers');
  let calls = 0;
  api.register({'keyboard.focus'() { calls++; throw Error('unavailable'); }});
  assert.throws(() => api.register({'keyboard.focus'() {}}), {code:'API_ROUTE_CONFLICT'});
  for (const method of ['configured','call','get','post','put','patch','del']) {
    const before = calls;
    const result = api[method]('keyboard.focus');
    assert.equal(calls, before + 1, 'handler must run in the gesture stack');
    await assert.rejects(result, /unavailable/);
  }
  for (const name of ['toString','sessions.create','sessions.action','sessions.stop','users.permissions']) {
    assert.equal(api.isConfigured(name), false);
    await assert.rejects(api.call(name), {code:'API_NOT_CONFIGURED'});
  }
  assert.equal(requests.length, 0);
});

test('direct pages need no player, and the login form still submits a custom first administrator', async () => {
  for (const page of ['login','site','mirror-admin','push','security']) {
    assert.doesNotMatch(scripts[page+'.html'].join(''), /v2-adapter|mirror-transport|audit-mapping/, page);
  }
  const {load, document, window, storage, requests} = client('login', ({path}) => {
    if (path === '/api/auth/challenge?status=1') return {setup_required:true, setup_code_required:true, http_verification:true};
    return {user:{username:'firstowner', role:'admin'}, csrf_token:'logged-in'};
  });
  const fields = {};
  const field = id => fields[id] ||= Object.assign(new EventTarget(), {value:'', style:{}, dataset:{},
    focus() {}, setAttribute() {}, removeAttribute() {}, classList:{toggle() {}}});
  document.getElementById = field;
  document.querySelector = selector => selector === 'main' ? field('main') : null;
  load('login-page.js');
  await flush();
  field('username').value = ' firstowner ';
  field('password').value = field('confirm-password').value = 'test-only';
  field('login-remember').checked = true;
  field('login-form').dispatchEvent(new Event('submit'));
  assert.equal(requests.length, 1, 'missing setup code must block submission');
  field('setup-code').value = ' test-code ';
  field('login-form').dispatchEvent(new Event('submit'));
  await flush();
  const [, login, me] = requests;
  assert.deepEqual([login.method,login.path,me.method,me.path], ['POST','/api/auth/login','GET','/api/me']);
  assert.deepEqual(login.body, {username:'firstowner', password:'test-only', remember:true,
    setup:true, confirm_password:'test-only', setup_code:'test-code'});
  const id = storage.get('scrcpygate-device-id');
  assert.match(id, /^b-[0-9a-z]{8,32}$/);
  assert.equal(login.headers.get('X-Device-Id'), id);
  assert.equal(me.headers.get('X-Device-Id'), id);
  assert.equal(me.headers.get('X-CSRF-Token'), 'logged-in');
  assert.equal(window.location.href, '/mirror');
});

test('security uses direct routes for guard, sessions, allowlists, access details and bans', async () => {
  const {api, requests} = client('security');
  const changes = {lockout_threshold: 10};
  await api.configured('login.guard.update', {body: changes});
  await api.configured('login.sessions.revoke', {params:{sessionId:'a/b'}});
  await api.configured('network.access');
  await api.configured('access.records', {query:{decision:'deny_network'}});
  await api.configured('ban.events', {params:{ip:'2001:db8::8'}});
  assert.deepEqual(requests.map(r => [r.method,r.path]), [
    ['PUT','/api/admin/login-guard'], ['DELETE','/api/admin/login-sessions/a%2Fb'],
    ['GET','/api/admin/network-access'], ['GET','/api/admin/access/records?decision=deny_network'],
    ['GET','/api/admin/ip-bans/2001%3Adb8%3A%3A8/events']
  ]);
  assert.deepEqual(requests[0].body, changes);
  assert.equal(requests[0].headers.get('X-CSRF-Token'), 'initial');
});

test('adapter-free session normalizes timestamps and roles and delegates only account logout', async () => {
  const {session, window, document, requests, meta} = client('push', () => ({csrf_token:'renewed',
    user:{username:'owner', role:'admin', last_login_at:1700000000, expires_at:1700000000000, last_login_ip:'127.0.0.1'}}));
  const user = await session.load();
  assert.equal(user.isAdmin, true);
  assert.equal(user.displayName, 'owner');
  assert.equal(user.lastLoginIp, '127.0.0.1');
  assert.equal(user.lastLoginAt, session.fmtTs(1700000000000));
  assert.equal(user.expiresAt, session.dateStr(1700000000));
  assert.equal(meta.content, 'renewed');
  function click(selector) {
    const event = new Event('click', {cancelable:true});
    Object.defineProperty(event, 'target', {value:{closest: list => list.split(/,\s*/).includes(selector)}});
    document.dispatchEvent(event);
    return event.defaultPrevented;
  }
  assert.equal(click('.menu-item.danger'), false);
  assert.equal(click('.menu-panel .menu-item.danger'), true);
  await flush();
  assert.equal(requests.length, 2);
  assert.equal(requests[1].path, '/api/auth/logout');
  assert.equal(requests[1].headers.get('X-CSRF-Token'), 'renewed');
  assert.equal(window.location.href, '/login');
});

test('direct requests coalesce, cache and invalidate reads; background refresh pauses and backs off', async () => {
  let limited = false;
  const {api, document, requests} = client('site', () => limited ? Response.json({}, {status:429}) : {ok:true});
  const snapshot = () => api.configured('workbench.snapshot', {background:true});
  await Promise.all([snapshot(), api.get('workbench.snapshot')]);
  await snapshot();
  assert.equal(requests.length, 1);
  document.visibilityState = 'hidden';
  await assert.rejects(snapshot(), {code:'BACKGROUND_PAUSED'});
  await api.call('network.access.update', {method:'GET', body:{}, background:true});
  assert.equal(requests[1].method, 'PUT', 'background hints must not rewrite mutations');
  document.visibilityState = 'visible';
  limited = true;
  await assert.rejects(snapshot(), {code:'RATE_LIMITED'});
  await assert.rejects(snapshot(), {code:'BACKGROUND_BACKOFF'});
  assert.equal(requests.length, 3);
  limited = false;
  api.clearBackground('/api/workbench/snapshot');
  await snapshot();
  await api.del('account.sessions.revoke', {params:{sessionId:'one/two'}});
  assert.equal(requests[4].path, '/api/security/sessions/one%2Ftwo');
});

test('an ALAS heartbeat preserves the last overview while hidden or backing off', async () => {
  let limited = false;
  const {api, document, window, requests} = client('alas', () => limited ? Response.json({}, {status:429}) : {
    users:[{username:'owner', role:'admin'}], devices:[], assignments:[{username:'owner', config_name:'first'}]
  });
  const heartbeat = () => api.configured('alas.overview', {background:true});
  const refresh = () => api.call('alas.overview', {query:{refresh:true}});
  const data = await refresh();
  const {state} = window.ScrcpyGateV2;
  const previous = state.alasRelationsMap;
  assert.equal(previous[data.relations[0].id].configName, 'first');
  document.visibilityState = 'hidden';
  await assert.rejects(heartbeat(), {code:'BACKGROUND_PAUSED'});
  document.visibilityState = 'visible';
  limited = true;
  await assert.rejects(heartbeat(), {code:'RATE_LIMITED'});
  await assert.rejects(heartbeat(), {code:'BACKGROUND_BACKOFF'});
  assert.equal(state.alasRelationsMap, previous);
  assert.equal(requests.length, 2);
  limited = false;
  assert.equal((await refresh()).users[0].username, 'owner', 'manual refresh must still reach the server');
  assert.equal(requests[2].path, '/api/admin/alas?overview=1&refresh=1');
});

test('only the workbench installs the player, local diagnostic buffers and control handlers', async () => {
  for (const file of Object.keys(scripts)) {
    const page = file.replace(/\.html$/, '');
    const {api, window, requests} = client(page);
    const mirror = page === 'mirror';
    assert.equal(!!window.ScrcpyGateMirrorTransport, mirror, page);
    assert.equal(!!window.ScrcpyGateV2?.videoRecordRaw, mirror, page);
    assert.equal(!!window.ScrcpyGateV2?.state.videoRecord, mirror, page);
    for (const name of ['sessions.create','sessions.stop','sessions.viewer.start','sessions.viewer.stop',
      'sessions.control.acquire','sessions.control.release','sessions.action','mirror.fullscreen']) {
      assert.equal(api.isConfigured(name), mirror, page + ': ' + name);
      if (!mirror) await assert.rejects(api.configured(name), {code:'API_NOT_CONFIGURED'});
    }
    assert.equal(requests.length, 0);
  }
});

test('the workbench offers a device switch instead of unsupported access and renewal requests', () => {
  const {api} = client('mirror');
  for (const name of ['permissions.request','devices.permission.request','account.renewal.request','users.renewal.request']) {
    assert.equal(api.isConfigured(name), false, name);
  }
  const page = fs.readFileSync(require.resolve('../static/pages/mirror.html'), 'utf8');
  assert.doesNotMatch(page, /id="(?:noperm-apply|expired-renew)"/);
  assert.match(page, /data-cstate="noperm"[^]*?id="noperm-pick"/);
});

test('mirror keyboard stays synchronous but checks control ownership, selected device and admin role', async () => {
  const {api, window, session, requests} = client('mirror', () => ({user:{username:'viewer', role:'user'}}));
  assert.equal((await session.load()).isAdmin, false);
  const {state, browserDeviceId} = window.ScrcpyGateV2;
  assert.equal(browserDeviceId(), api.browserDeviceId());
  let focused = false;
  window.ScrcpyInput = class { setKeyboardInputMode() {} openKeyboard() { focused = true; } };
  Object.assign(state, {controlSocketDevice:'A', controlSocket:{readyState:1}, videoEl:{parentNode:{}}});
  const keyboard = deviceId => api.post('sessions.action', {body:{action:'keyboard', enabled:true, deviceId}});
  await assert.rejects(keyboard('A'));
  state.controlOwnership = true;
  await assert.rejects(keyboard('B'));
  assert.equal(focused, false);
  const result = keyboard('A');
  assert.equal(focused, true);
  await result;
  await assert.rejects(api.call('sessions.action', {body:{action:'stop-device-stream', deviceId:'A'}}));
  assert.equal(requests.length, 1, 'only the session lookup should reach HTTP');
});

test('only users loads account maintenance; device grants work without either large factory', async () => {
  for (const file of Object.keys(scripts)) {
    const page = file.replace(/\.html$/, '');
    const {api, window} = client(page);
    const native = ['mirror','admin','users','alas'].includes(page);
    assert.equal(!!window.ScrcpyGateUsersApi, page === 'users', page);
    assert.equal(api.isConfigured('users.permissions'), page === 'users', page);
    assert.equal(!!window.ScrcpyGateAlasApi, native, page);
    assert.equal(api.isConfigured('alas.overview'), native, page);
  }
  const {api, requests} = client('devices');
  await api.configured('alas.permissions.catalog');
  await api.configured('alas.catalog');
  await api.put('devices.permissions.update', {body:{username:'viewer',device_id:'A',enabled:true,can_view:true,can_control:false}});
  await api.put('alas.permissions.save', {body:{userId:'viewer',deviceId:'A',configId:'三 号',confirmMove:true}});
  assert.deepEqual(requests.map(r => [r.method,r.path]), [
    ['GET','/api/admin/alas/permissions'], ['GET','/api/admin/alas/configs'],
    ['PUT','/api/admin/permissions'], ['PUT','/api/admin/alas/permissions']
  ]);
  assert.deepEqual(requests[2].body, {username:'viewer', device_id:'A', enabled:true, can_view:true, can_control:false});
  assert.deepEqual(requests[3].body, {username:'viewer', config_name:'三 号', device_id:'A', enabled:true,
    can_run:false, can_edit:false, grant_view:false, confirm_move:true});
});

test('ALAS grants retry only the confirmed target, bulk edits omit devices and unlink names one instance', async () => {
  const {api, requests} = client('alas', ({body}) => {
    if (body.device_id && !body.confirm_move) return Response.json({detail:{code:'alas_binding_move_confirm'}}, {status:409});
    return {ok:true, push_setup:{reason:'manual_config_preserved'}};
  });
  const save = body => api.configured('alas.permissions.save', {body});
  const binding = {userId:'viewer',configId:'三 号',deviceId:'A',canEdit:false,canRun:true};
  let move;
  await assert.rejects(save(binding), e => !!(move = e.move));
  assert.equal(requests.length, 1);
  binding.deviceId = 'B';
  assert.equal((await move.retry()).push_setup.reason, 'manual_config_preserved');
  assert.deepEqual(requests[1].body, {...requests[0].body,confirm_move:true});
  await save({userId:'viewer',relations:[{configId:'三 号',canRun:true,isDefault:true}]});
  assert.equal('device_id' in requests[2].body, false);
  await save({userId:'viewer',configId:'三 号',enabled:false});
  assert.deepEqual(requests[3].body, {username:'viewer',config_name:'三 号',enabled:false});
  await assert.rejects(save({userId:'viewer',enabled:false}));
  assert.equal(requests.length, 4);
});

test('ReDawn and permission updates still use the transforming handlers', async () => {
  const {api, requests} = client('users');
  await api.put('users.permissions', {params:{id:'new user'}, body:{devicePermissions:[{deviceId:'A'}], configIds:[], deviceIdsBaseline:[], configIdsBaseline:[]}});
  assert.equal(requests.at(-1).path, '/api/admin/users/new%20user/permissions');
  assert.deepEqual(requests.at(-1).body, {device_permissions:[{device_id:'A',can_view:true,can_control:false}], alas_assignments:[]});
  const alas = client('alas');
  await alas.api.configured('alas.setup', {body:{mode:'redawn',action:'skip'}});
  await alas.api.configured('alas.redawnVisibility.update', {body:{username:'viewer',rules:[]}});
  assert.deepEqual(alas.requests.map(r => [r.path,r.method]), [
    ['/api/admin/alas/setup','POST'], ['/api/admin/alas/redawn-visibility','PUT']
  ]);
});

test('users list keeps the full admin catalog and joins duplicate display names only by ID', async () => {
  const payloads = {
    '/api/admin/permissions': {
      users:[{username:'viewer', role:'user', alas_visible:0}],
      devices:[{id:'internal-1',public_id:'A',name:'same'}, {id:'internal-2',public_id:'B',name:'same'}],
      permissions:[{username:'viewer',device_id:'internal-2',can_view:true,can_control:false}]
    },
    '/api/admin/alas/permissions': {assignments:[{username:'viewer',config_name:'old',device_id:'B',can_edit:true}]},
    '/api/admin/alas/configs': {configs:['new']}
  };
  const {api,requests} = client('users', ({path}) => payloads[path] || {});
  const list = await api.configured('users.list');
  assert.deepEqual(requests.map(r => r.path).sort(), Object.keys(payloads).sort());
  assert.deepEqual(Array.from(list.devices, d => d.id), ['A','B']);
  assert.deepEqual(Array.from(list.configs, c => c.id), ['new','old']);
  assert.deepEqual(Array.from(list.users[0].deviceIds), ['B']);
  assert.equal(list.users[0].configs[0].canEdit, true);
  assert.equal(list.users[0].alasVisible, false);
});

test('account mutations preserve push reports and leave a single final refresh to the page', async () => {
  const warning = {reason:'manual_config_preserved'};
  const {api,requests,window} = client('users', ({method}) => method === 'DELETE' ? {push_cleanup:warning} : {push_setup:warning});
  const params = {id:'new user'};
  await api.configured('users.save', {body:{username:params.id, expires_at:window.ScrcpyGateSession.expiryEpoch('2031-01-31')}});
  const updated = await api.put('users.save', {body:{username:params.id,enabled:false}});
  const removed = await api.del('users.delete', {params,body:{}});
  assert.equal(updated.push_setup.reason, warning.reason);
  assert.equal(removed.push_cleanup.reason, warning.reason);
  assert.deepEqual(requests.map(r => [r.method,r.path]), [
    ['PUT','/api/admin/users'], ['PUT','/api/admin/users'], ['DELETE','/api/admin/users/new%20user']
  ]);
  assert.equal(requests[0].body.expires_at, new Date(2031,0,31,23,59,59).getTime()/1000);
  assert.equal(requests[1].body.enabled, false);
});

test('matrix write keeps concurrent grants, never adds unassigned rows and needs no instance catalog', async () => {
  const {api,requests} = client('users', ({path}) => {
    if (path === '/api/admin/alas/permissions') return {assignments:[
      {username:'viewer',config_name:'old'},
      {username:'viewer',config_name:'new',device_id:'C',is_default:true,can_edit:true}
    ]};
    if (path === '/api/admin/permissions') return {permissions:[
      {username:'viewer',device_id:'1',public_device_id:'A',assigned:true,can_view:true},
      {username:'viewer',device_id:'2',public_device_id:'B',assigned:false,can_view:false},
      {username:'viewer',device_id:'3',public_device_id:'C',assigned:true,can_view:true,can_control:true}
    ]};
    return {ok:true};
  });
  const params = {id:'viewer'};
  await api.put('users.permissions', {params,body:{devicePermissions:[],deviceIdsBaseline:['A'],configIds:[],configIdsBaseline:['old']}});
  assert.deepEqual(requests.map(r => r.path), ['/api/admin/alas/permissions','/api/admin/permissions','/api/admin/users/viewer/permissions']);
  assert.deepEqual(requests.at(-1).body, {
    device_permissions:[{device_id:'C',can_view:true,can_control:true}],
    alas_assignments:[{config_name:'new',device_id:'C',can_run:false,can_edit:true,is_default:true}]
  });
  assert.equal((await api.put('users.permissions', {params,body:{}})).ok, true);
  await assert.rejects(api.put('users.permissions', {params,body:{configIds:[]}}), /请重新打开/);
  assert.equal(requests.length, 3, 'empty edit cannot revoke grants');
});
