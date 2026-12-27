// Offline: node --test tools/check_network_panel.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(require.resolve('../static/shared/network-panel.js'), 'utf8');
const html = fs.readFileSync(require.resolve('../static/pages/security.html'), 'utf8');
const tick = () => new Promise(resolve => setImmediate(resolve));

function panel(overrides = {}) {
  const ui = {};
  for (const [tag, name] of html.matchAll(/<[^>]+\sid="network(\w+)"[^>]*>/g)) {
    ui[name] = Object.assign(new EventTarget(), {
      dataset: {}, hidden: /\bhidden\b/.test(tag), disabled: /\bdisabled\b/.test(tag),
      checked: false, value: '', focus() { this.focused = true; },
      fire(type) { this.dispatchEvent(new Event(type, {cancelable: true})); },
      select(value) { this.value = value; this.fire('change'); }
    });
  }
  const http = html.match(/<select\b[^>]*\bid="networkHttpScope"[^>]*>([\s\S]*?)<\/select>/)[1];
  ui.HttpScope.options = Array.from(http.matchAll(/value="(\w+)"/g), ([, value]) => ({value}));
  const lists = Array.from(html.matchAll(/data-network-list="(\w+)"/g), ([, networkList]) => ({dataset: {networkList}}));
  ui.Lists.querySelectorAll = selector => selector === '[data-network-list]' ? lists : [];
  const state = {
    revision: 3, configured: false, scope: 'public', http_scope: 'local', allowlist: [],
    scheme: 'http', source_ip: '::1', source_scope: 'local', secure_cookie: false, trust_proxy: false,
    allowlists: {hosts: ['<literal>', 'gate.test'], alas_cidrs: ['127.0.0.0/8']}, ...overrides
  };
  const requests = [];
  const window = {
    ScrcpyGateSecurity: {confirm: async () => true},
    ScrcpyGateApi: {configured(route, options) {
      return new Promise((resolve, reject) => requests.push({route, options, resolve, reject}));
    }}
  };
  vm.runInNewContext(source, {window, document: {getElementById: id => ui[id.replace(/^network/, '')]}});
  const open = window.ScrcpyGateNetwork.ensureLoaded;
  async function load() { open(); requests.at(-1).resolve(state); await tick(); }
  return {ui, lists, state, requests, open, load, submit: () => ui.Form.fire('submit')};
}

test('loads on demand, retries failed reads and renders allowlists as text', async () => {
  const {ui, lists, requests, state, open, submit} = panel();
  assert.equal(requests.length, 0);
  open(); open();
  assert.equal(requests.length, 1);
  assert.equal(requests[0].route, 'network.access');
  requests[0].reject(new Error('private detail'));
  await tick();
  assert.equal(ui.Status.dataset.tone, 'error');
  assert.doesNotMatch(ui.Status.textContent, /private detail/);
  assert.ok(ui.Save.disabled && !ui.Refresh.disabled);
  submit();
  assert.equal(requests.length, 1);
  ui.Refresh.fire('click');
  assert.equal(requests[1].route, 'network.access');
  requests[1].resolve(state);
  await tick();
  open();
  assert.equal(requests.length, 2);
  assert.ok(!ui.Compatibility.hidden && !ui.Lists.hidden);
  assert.equal(ui.SourceIp.textContent, '::1');
  assert.deepEqual(lists.map(item => item.dataset.networkList).sort(),
    ['alas_cidrs', 'alas_hosts', 'geo_cidrs', 'hosts', 'notification_hosts', 'origins', 'proxy_ips']);
  for (const [key, values] of Object.entries(state.allowlists)) {
    assert.equal(lists.find(item => item.dataset.networkList === key).textContent, values.join('\n'));
  }
});

test('caps HTTP, requires fresh consent per risky save and submits only editable fields', async () => {
  const {ui, requests, load, submit, state} = panel();
  await load();
  ui.HttpScope.select('public');
  assert.ok(!ui.Risk.hidden && ui.Save.disabled);
  submit();
  ui.ConfirmHttp.checked = true;
  ui.ConfirmHttp.fire('change');
  ui.Scope.select('lan');
  assert.equal(ui.HttpScope.value, 'lan');
  assert.ok(ui.HttpScope.options.find(o => o.value === 'public').disabled);
  assert.ok(!ui.ConfirmHttp.checked && ui.Save.disabled && !ui.Risk.hidden);
  submit();
  assert.equal(requests.length, 1);
  ui.Allowlist.value = '::1, 192.168.0.0/24\n\n 10.0.0.1 ';
  ui.Allowlist.fire('input');
  ui.ConfirmHttp.checked = true;
  ui.ConfirmHttp.fire('change');
  assert.ok(!ui.Save.disabled);
  submit(); submit();
  assert.equal(requests.length, 2);
  const put = requests[1];
  assert.equal(put.route, 'network.access.update');
  assert.deepEqual(structuredClone(put.options), {method: 'PUT', body: {
    revision: 3, scope: 'lan', http_scope: 'lan', allowlist: ['::1', '192.168.0.0/24', '10.0.0.1'], confirm_http: true
  }});
  put.resolve({...state, scope: 'lan', http_scope: 'lan', allowlist: put.options.body.allowlist, revision: 4, configured: true});
  await tick();
  assert.equal(ui.Status.dataset.tone, 'ok');
  assert.ok(ui.Compatibility.hidden && !ui.ConfirmHttp.checked && ui.Save.disabled);
  ui.Scope.select('local');
  assert.equal(ui.HttpScope.value, 'local');
  assert.ok(ui.Risk.hidden && !ui.Save.disabled);
  ui.Allowlist.value = '';
  submit();
  assert.equal(requests[2].options.body.revision, 4);
  assert.equal(requests[2].options.body.confirm_http, false);
  assert.equal(requests[2].options.body.allowlist.length, 0);
  requests[2].reject({detail: {status: 409, payload: {code: 'self_lockout'}}});
  await tick();
  assert.equal(ui.Status.dataset.tone, 'error');
});

test('Secure Cookie forces HTTPS-only and blocks saving from HTTP', async () => {
  for (const scheme of ['http', 'https']) {
    const {ui, requests, state, load, submit} = panel({secure_cookie: true, scheme, http_scope: 'public'});
    await load();
    assert.ok(ui.HttpScope.disabled && ui.Risk.hidden);
    assert.equal(ui.HttpScope.value, 'none');
    assert.equal(ui.Save.disabled, scheme === 'http');
    submit();
    assert.equal(requests.length, scheme === 'http' ? 1 : 2);
    if (scheme === 'https') {
      assert.equal(requests[1].options.body.http_scope, 'none');
      requests[1].resolve({...state, configured: true, http_scope: 'none'});
      await tick();
      assert.equal(ui.Status.dataset.tone, 'ok');
    }
  }
});

test('rejects oversized lists, preserves rejected drafts and blocks stale revisions until refresh', async () => {
  const {ui, requests, state, load, submit} = panel();
  await load();
  ui.Allowlist.value = '::1\n'.repeat(257);
  submit();
  assert.ok(ui.Allowlist.focused && requests.length === 1);
  ui.Allowlist.value = '192.0.2.1';
  const messages = new Set();
  for (const code of ['invalid', 'self_lockout', 'http_confirmation_required', 'secure_cookie_required', 'revision_conflict']) {
    submit();
    requests.at(-1).reject({detail: {status: code === 'invalid' ? 400 : 409, payload: {code, message: 'private detail'}}});
    await tick();
    assert.equal(ui.Status.dataset.tone, 'error');
    assert.doesNotMatch(ui.Status.textContent, /private detail/);
    assert.equal(ui.Allowlist.value, '192.0.2.1');
    messages.add(ui.Status.textContent);
  }
  assert.equal(messages.size, 5);
  assert.ok(ui.Save.disabled);
  submit();
  assert.equal(requests.length, 6);
  ui.Refresh.fire('click');
  await tick();
  requests[6].resolve({...state, revision: 7});
  await tick();
  assert.ok(!ui.Save.disabled);
  submit();
  assert.equal(requests[7].options.body.revision, 7);
  requests[7].resolve({...state, configured: true, revision: 8});
  await tick();
  assert.equal(ui.Status.dataset.tone, 'ok');
});
