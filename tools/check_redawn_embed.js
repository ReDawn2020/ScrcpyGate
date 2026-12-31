// Offline: node --test tools/check_redawn_embed.js
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(require.resolve('../server/internal/api/native/redawn-embed.js'), 'utf8');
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
    querySelector(selector) {
      return selector.split(', ').some(part => result.mounted?.includes(part)) ||
        (selector.includes('[data-gate-notice]') && result.notice?.dataset.gateNotice === '');
    }
  };
  vm.runInNewContext(source, {window, document, history, location, MutationObserver, URL});
  result.render = (...mounted) => { result.mounted = mounted; ready(); };
  result.close = (code, url = endpoint) => {
    const socket = new window.WebSocket(new URL(url));
    // The native bundle installs its retry handler after constructing the socket.
    socket.addEventListener('close', () => result.retries++);
    socket.dispatchEvent(Object.assign(new Event('close'), {code, reason: 'private upstream detail'}));
  };
  return result;
}

test('wide and compact ReDawnUI signal readiness only after an instance is selected', () => {
  for (const admin of [true, false]) {
    for (const marker of ['.instance-tab.current', '.instance-picker-trigger > i[aria-hidden="true"]',
                          '#main-content [data-apu-component="overview"]']) {
      const p = panel(admin, 'zh-CN');
      p.render('#root', '.app-shell', '#main-content', '.instance-picker', '.instance-picker-trigger');
      assert.deepEqual(p.messages, []);
      p.render(marker);
      assert.deepEqual(p.messages, ['scrcpygate:alas-ready'], marker);
    }
  }
});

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

// Use the exported markup, not a second dictionary of the shell's data attributes.
function shell(lang, frameId) {
  const html = fs.readFileSync(require.resolve(`../server/internal/alas/panel/shell-${lang}.html`), 'utf8');
  assert.equal(html.match(/<script\b/g)?.length, 1);
  assert.match(html, /<script src="\/static\/assets\/alas-shell\.js\?v=[a-f0-9]+"><\/script>/);
  const p = {reloads: 0, meta: {}, posts: [], storage: new Map([['scrcpygate-theme', 'light']])};
  function element(dataset = {}) {
    return Object.assign(new EventTarget(), {dataset, setAttribute(name, value) { this[name] = value; },
      classList: {add() {}, remove() {}, toggle() {}}});
  }
  for (const [, id, attrs] of html.matchAll(/\bid="([^"]+)"([^>]*)>/g)) {
    p[id] = element(Object.fromEntries([...attrs.matchAll(/data-(\w+)="([^"]*)"/g)].map(m => m.slice(1))));
  }
  p.locales = [...html.matchAll(/data-locale-value="([^"]+)"/g)].map(m => element({localeValue: m[1]}));
  p.localeMenu.querySelectorAll = () => p.locales;
  p.localeSelect.parentElement = element();
  p.alasFrame.getAttribute = () => 'https://panel.test/alas/gateway?ticket=one';
  p.alasFrame.contentWindow = {postMessage(msg, origin) { p.posts.push([msg.type, origin]); }};
  p.document = Object.assign(new EventTarget(), {body: {classList: new Set()}, documentElement: Object.assign(element(), {lang}),
    querySelector: () => p.meta, getElementById: id => p[id]});
  p.window = Object.assign(new EventTarget(), {
    frameElement: frameId ? {id: frameId} : null,
    location: {origin: 'https://gate.test', href: 'https://gate.test/alas/embed/', reload() { p.reloads++; }},
    localStorage: {getItem: key => p.storage.get(key), setItem: (key, value) => p.storage.set(key, value)},
    matchMedia: () => ({matches: true}), setTimeout(fn) { p.timeout = fn; return 1; },
    setInterval() { return 2; }, clearInterval() {}, clearTimeout() {}
  });
  const script = fs.readFileSync(require.resolve('../frontend/public/assets/alas-shell.js'), 'utf8');
  vm.runInNewContext(script, {window: p.window, document: p.document, URL});
  assert.equal(p.meta.content, '#f6f7f9'); // set before DOMContentLoaded
  p.document.dispatchEvent(new Event('DOMContentLoaded'));
  return p;
}

test('only workbench frames suppress the shell navigation and keep retry available', () => {
  for (const lang of ['en-US', 'zh-CN']) {
    for (const id of [null, 'other-frame', 'alas-inline-frame', 'alas-float-frame']) {
      const p = shell(lang, id);
      assert.equal(p.document.body.classList.has('in-workbench'), id === 'alas-inline-frame' || id === 'alas-float-frame');
      p.timeout();
      assert.equal(p.stateActions.hidden, false);
      p.retryFrame.dispatchEvent(new Event('click'));
      assert.equal(p.reloads, 1);
    }
  }
});

test('shell follows Gate theme changes without overriding an explicit system preference', () => {
  const p = shell('en-US');
  function change(key, newValue) {
    p.storage.set(key, newValue);
    p.window.dispatchEvent(Object.assign(new Event('storage'), {key, newValue}));
  }
  change('scrcpygate-theme', 'dark');
  assert.equal(p.meta.content, '#111315');
  change('scrcpygate:theme', 'system');
  assert.equal(p.meta.content, '#f6f7f9');
  assert.equal(p.document.documentElement.dataset.theme, 'system');
  assert.equal(p.reloads, 0);
});

test('isolated shell accepts ready only from its own frame and origin, in both locales', () => {
  for (const lang of ['en-US', 'zh-CN']) {
    const p = shell(lang);
    const ready = (source, origin) => p.window.dispatchEvent(Object.assign(new Event('message'), {
      source, origin, data: {type: 'scrcpygate:alas-ready'}
    }));
    assert.deepEqual(p.posts, [['scrcpygate:alas-ready-request', 'https://panel.test']]);
    ready({}, 'https://panel.test');
    ready(p.alasFrame.contentWindow, 'https://other.test');
    assert.equal(p.loadStatus.dataset.state, 'loading');
    p.timeout();
    assert.equal(p.stateTitle.textContent, lang === 'en-US' ? 'ALAS load timed out' : 'ALAS 加载超时');
    assert.ok(p.stateDetail.textContent);
    assert.equal(p.stateActions.hidden, false);
    ready(p.alasFrame.contentWindow, 'https://panel.test');
    assert.equal(p.loadStatus.textContent, lang === 'en-US' ? 'Connected' : '已连接');
    assert.equal(p.alasFrame['aria-busy'], 'false');
    const other = lang === 'en-US' ? 'zh-CN' : 'en-US';
    p.locales.find(item => item.dataset.localeValue === other).dispatchEvent(new Event('click'));
    assert.equal(p.storage.get('scrcpygate:locale'), other);
    assert.ok(p.document.cookie.startsWith(`scrcpygate_locale=${other};`));
    assert.equal(p.reloads, 1);
  }
});
