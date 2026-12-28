'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const {endpoints} = require('../server/internal/web/pages.json');
const {video} = require('../server/internal/api/catalog.json');

function preset(id, bitrate, builtin = true) {
  return {id, display_name: id, builtin, enabled: true, editable: true, readonly: false,
    width: 1280, height: 720, fps: 30, bitrate_mbps: bitrate,
    fullscreen_only: false, projection_allowed: true, fullscreen_allowed: true};
}

function quality(fields = {}) {
  return {...video, ok: true, defaults: {profile: 'balanced'}, effective: {profile: 'balanced'},
    default_preset_id: 'balanced', max_size_limit: 1280, max_session_minutes: 90,
    control_idle_minutes: 7, viewer_focus_enabled: true, viewer_warning_seconds: 0,
    viewer_stop_settings_synced: true, viewer_hidden_stop_minutes: 8,
    preset_catalog: [preset('balanced', 3), preset('smooth', 1)], ...fields};
}

function browser(role, document = {addEventListener() {}}) {
  const window = {ScrcpyGateConfig: {endpoints}, addEventListener() {}, ScrcpyGateRuntimeSettings: {isDirty: () => false}};
  const context = vm.createContext({window, document, location: {hash: ''}});
  const run = name => vm.runInContext(fs.readFileSync(require.resolve(`../static/shared/${name}.js`), 'utf8'), context, {filename: name});
  for (const name of ['api', 'session', 'v2-adapter']) run(name);
  window.ScrcpyGateSession.current = () => ({roleKey: role});
  const api = window.ScrcpyGateApi, calls = [], responses = [];
  api.request = async (path, opts) => {
    calls.push({route: `${opts.method} ${path}`, body: opts.body});
    return responses.shift();
  };
  return {api, calls, responses, run, state: window.ScrcpyGateV2.state};
}

test('workbench reads only personal preferences even for administrators', async () => {
  for (const role of ['admin', 'user']) {
    const {api, calls, responses} = browser(role);
    const full = {...preset('full', 100, false), fullscreen_only: true, projection_allowed: false};
    responses.push(quality({effective: {profile: 'smooth'}, preset_catalog: [preset('smooth', 1), full]}));
    const result = await api.configured('quality.config');
    assert.equal(result.selectedPresetId, 'smooth');
    assert.equal(result.defaultPreset, 'balanced');
    assert.equal(result.customPresets[0].projectionAllowed, false);
    assert.equal(result.customPresets[0].fullscreenOnly, true);
    assert.deepEqual(calls.map(c => c.route), ['GET /api/video/preferences']);
  }
});

test('device quality keeps the viewer binding and ignores a result after switching devices', async () => {
  const {api, calls, responses, state} = browser('admin');
  const opts = {body: {deviceId: 'a/b', presetId: 'smooth'}};
  state.deviceId = 'a/b';
  state.session = {client_id: 'viewer'};
  const applied = {effective: {profile: 'smooth'}, deferred: true};
  responses.push(applied, quality());
  const result = await api.configured('quality.update', opts);
  assert.equal(result.selectedPresetId, 'smooth');
  assert.equal(result.deferred, true);
  assert.equal(calls[0].body.client_id, 'viewer');
  responses.push(applied);
  const pending = api.configured('quality.update', opts);
  state.deviceId = 'another';
  assert.equal((await pending).stale, true);
  const put = 'PUT /api/devices/a%2Fb/mirror/settings';
  assert.deepEqual(calls.map(c => c.route), [put, 'GET /api/video/preferences', put]);
});

// Run the page's real event bindings as well as the adapter: either layer can issue an extra GET.
function editorDocument() {
  const nodes = new Map();
  function element() {
    const listeners = {};
    return {
      children: [], validity: {valid: true}, classList: {add() {}, remove() {}, toggle() {}},
      setAttribute() {}, removeAttribute() {}, getAttribute() { return null; },
      querySelector() { return null; }, querySelectorAll() { return []; },
      get innerHTML() { return this.html || this.textContent || ''; },
      set innerHTML(html) { this.html = html; this.children = []; },
      appendChild(child) { this.children.push(child); },
      addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
      fire(type, target = this) { for (const fn of listeners[type]) fn.call(this, {target}); }
    };
  }
  const html = fs.readFileSync(require.resolve('../static/pages/quality.html'), 'utf8');
  for (const [tag, id] of html.matchAll(/<[^>]*\sid="([^"]+)"[^>]*>/g)) {
    if (id !== 'toast-root') nodes.set(id, Object.assign(element(), {type: /type="checkbox"/.test(tag) ? 'checkbox' : 'number'}));
  }
  return {...element(), createElement: element, getElementById: id => nodes.get(id), querySelector: element};
}

test('each editor action uses its fresh response, leaving live status and client refresh independent', async () => {
  const doc = editorDocument(), $ = doc.getElementById;
  const {run, calls, responses} = browser('admin', doc);
  const settled = () => new Promise(resolve => setImmediate(resolve));
  const status = {status: {clientCount: 4, mode: 'protocol'}, clients: []};
  responses.push(quality(), status);
  run('page-runtime');
  run('quality-page');
  await settled();
  assert.deepEqual(calls.splice(0).map(c => c.route), ['GET /api/admin/video', 'GET /api/admin/video/status']);
  assert.equal($('inp-session-limit').value, '90');
  assert.equal($('session-limits').hidden, true);
  assert.equal($('inp-bitrate').max, '100');
  async function click(id, route, response) {
    responses.push(response);
    $(id).fire('click');
    await settled();
    assert.deepEqual(calls.map(c => c.route), [route]);
    return calls.pop().body;
  }
  $('inp-bitrate').value = '100';
  $('inp-bitrate').fire('input');
  const changed = quality({max_session_minutes: 120, preset_catalog: [preset('balanced', 100)]});
  await click('btn-save', 'PUT /api/admin/video', {ok: false, detail: 'invalid video settings'});
  assert.equal($('change-count').textContent, '1', 'failed save must not discard the draft');
  const body = await click('btn-save', 'PUT /api/admin/video', changed);
  assert.equal(body.presets.balanced.video_bit_rate, 100000000);
  assert.equal(body.control_idle_minutes, 7);
  assert.equal(body.viewer_warning_seconds, 0);
  assert.equal(body.viewer_stop_settings_synced, true);
  assert.equal(body.max_session_minutes, 90);
  for (const key of ['unwatched_seconds', 'disconnect_seconds', 'auto_stop_minutes']) assert.ok(!(key in body));
  assert.equal($('inp-session-limit').value, '2');
  assert.equal($('sel-session-unit').value, 'h');
  assert.equal($('change-count').textContent, '0');
  $('btn-reset').fire('click');
  await click('btn-confirm-reset', 'POST /api/admin/video/presets/balanced/reset', quality());
  assert.equal($('inp-bitrate').value, 3);
  $('btn-add-preset').fire('click');
  $('add-name').value = 'desk';
  const custom = rate => quality({preset_catalog: [preset('balanced', 3), preset('desk', rate, false)]});
  await click('btn-confirm-add', 'POST /api/admin/video/presets', custom(8));
  assert.equal($('custom-preset-count').textContent, '1');
  function open(op) {
    const targets = {'.preset-item': {getAttribute: () => 'desk'}, '[data-op]': {getAttribute: () => op}};
    $('custom-preset-list').fire('click', {closest: sel => targets[sel]});
  }
  open('edit');
  $('edit-bitrate').value = '100';
  const edit = await click('btn-confirm-edit', 'PUT /api/admin/video/presets/desk', custom(100));
  assert.equal(edit.bitrate, 100);
  assert.match($('custom-preset-list').innerHTML, /100 Mbps/);
  open('del');
  await click('btn-confirm-del', 'DELETE /api/admin/video/presets/desk', quality());
  assert.equal($('custom-preset-count').textContent, '0');
  assert.equal($('m-client-count').textContent, '4');
  assert.equal($('m-mode').textContent, 'protocol');
  await click('btn-client-detail', 'GET /api/admin/video/status', {clients: [{username: 'client-now'}]});
  assert.match($('client-list').innerHTML, /client-now/);
});
