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
  for (const name of ['api', 'session', 'mirror-transport', 'v2-adapter']) vm.runInContext(source(name), ctx, {filename: name + '.js'});
  return {requests, api: window.ScrcpyGateApi, state: window.ScrcpyGateV2.state};
}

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
