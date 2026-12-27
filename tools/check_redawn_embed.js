// Offline: node --test tools/check_redawn_embed.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(require.resolve('../static/shared/redawn-embed.js'), 'utf8');
const endpoint = 'wss://gate.test/alas/embed/proxy/api/v1/ws?channel=control';

function panel(admin, lang) {
  const result = {reloads: 0, retries: 0, messages: []};
  const location = {protocol: 'https:', origin: 'https://gate.test', hash: '#/i/alpha/overview',
    reload() { result.reloads++; }};
  const history = {state: {}, pushState() {}, replaceState(state) { this.state = state; }};
  const window = Object.assign(new EventTarget(), {
    __REDawnGate: {admin, config: 'alpha', visible_tasks: []}, WebSocket: EventTarget, fetch() {},
    parent: {postMessage(message) { result.messages.push(message.type); }}
  });
  let ready;
  class MutationObserver {
    constructor(callback) { ready ??= callback; }
    observe() {}
    disconnect() {}
  }
  const document = {
    baseURI: location.origin + '/alas/embed/proxy/', documentElement: {lang, dataset: {}},
    addEventListener() {}, head: {append() {}},
    createElement(tag) { return Object.assign(new EventTarget(), {tag, dataset: {}, setAttribute() {}}); },
    body: {replaceChildren(notice, action) { Object.assign(result, {notice, action}); ready(); }},
    querySelector(selector) { return selector.includes('[data-gate-notice]') && result.notice.dataset.gateNotice === ''; }
  };
  vm.runInNewContext(source, {window, document, history, location, MutationObserver, URL});
  result.close = (code, url = endpoint) => {
    const socket = new window.WebSocket(new URL(url));
    // The native bundle installs its retry handler after constructing the socket.
    socket.addEventListener('close', () => result.retries++);
    socket.dispatchEvent(Object.assign(new Event('close'), {code, reason: 'private upstream detail'}));
  };
  return result;
}

test('4502 pauses retries, signals ready and offers a manual refresh without close details', () => {
  for (const admin of [false, true]) {
    const p = panel(admin, admin ? 'en-US' : 'zh-CN');
    p.close(4502);
    assert.equal(p.retries, 0);
    assert.equal(p.reloads, 0);
    assert.deepEqual(p.messages, ['scrcpygate:alas-ready']);
    assert.doesNotMatch(p.notice.textContent, /private upstream detail/);
    assert.match(p.notice.textContent, admin ? /authentication failed/ : /请联系管理员/);
    assert.equal(p.action.tag, 'button');
    assert.equal(p.action.textContent, admin ? 'Refresh panel' : '刷新面板');
    p.action.dispatchEvent(new Event('click'));
    assert.equal(p.reloads, 1);
  }
});

test('only native panel closures are intercepted; disconnects retry and 4403 reloads', () => {
  const p = panel(false, 'en-US');
  p.close(4502, endpoint.replace('gate.test', 'other.test'));
  p.close(4502, 'wss://gate.test/other');
  p.close(1006);
  assert.equal(p.retries, 3);
  assert.equal(p.notice, undefined);
  assert.equal(p.reloads, 0);
  p.close(4403);
  assert.equal(p.retries, 3);
  assert.equal(p.reloads, 1);
});
