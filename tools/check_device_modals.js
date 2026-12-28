// Offline smoke test: execute the page against markup-derived IDs and an in-memory API.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const read = file => fs.readFileSync(path.join(__dirname, '../static', file), 'utf8');
const html = read('pages/devices.html');
const tick = () => new Promise(resolve => setImmediate(resolve));

function element(tag = '') {
  const attrs = Object.fromEntries(Array.from(tag.matchAll(/([\w-]+)="([^"]*)"/g), m => [m[1], m[2]]));
  const classes = new Set(), events = {};
  return {
    id: attrs.id, hidden: /\bhidden(?:\s|>)/.test(tag), innerHTML: tag,
    classList: { add: c => classes.add(c), remove: c => classes.delete(c), contains: c => classes.has(c), toggle() {} },
    getAttribute: k => attrs[k], setAttribute(k, v) { attrs[k] = v; }, removeAttribute(k) { delete attrs[k]; },
    appendChild() {}, addEventListener(k, fn) { events[k] = fn; },
    click(e) { events.click(e); }, keydown(key) { events.keydown({ key }); }
  };
}

async function check(action) {
  const nodes = Array.from(html.matchAll(/<[^>]+\s(?:id|data-close-modal)="[^>]+>/g), m => element(m[0]));
  const $ = id => nodes.find(n => n.id === id);
  const document = Object.assign(element(), {
    getElementById: $, createElement: element,
    querySelectorAll: selector => selector === '[data-close-modal]' ? nodes.filter(n => n.getAttribute('data-close-modal')) : []
  });
  const devices = ['A', 'B', 'C'].map(id => ({ id, name: 'unit-' + id, enabled: true }));
  const requests = [], timers = [];
  const flush = () => timers.splice(0).forEach(fn => fn());
  const api = {
    list: data => data, errorMessage(error) { throw error; },
    configured(route, opts) {
      if (route === 'devices.list') return Promise.resolve(devices);
      return new Promise(resolve => requests.push({ route, opts, resolve }));
    }
  };
  const window = { addEventListener() {}, ScrcpyGateApi: api };
  vm.runInNewContext(read('shared/page-runtime.js'), {document, window});
  vm.runInNewContext(read('shared/devices-page.js'), {
    document, window,
    setTimeout: fn => timers.push(fn), requestAnimationFrame: fn => fn()
  });
  await tick();
  const select = id => $('devList').click({ target: { closest: () => ({ getAttribute: () => id }) } });
  const prefix = 'dev' + action, deleting = action === 'Delete';
  const open = () => $(deleting ? 'devDeleteBtn' : 'devToggleBtn').click();
  const modal = $(prefix + 'Modal'), mask = $(prefix + 'Mask'), confirm = $(prefix + 'ConfirmBtn');
  const visible = yes => {
    for (const n of [modal, mask]) {
      assert.equal(n.hidden, !yes);
      assert.equal(n.classList.contains('open'), yes);
    }
    assert.equal(modal.getAttribute('aria-hidden'), String(!yes));
  };
  const buttons = nodes.filter(n => n.getAttribute('data-close-modal') === modal.id);
  assert.equal(buttons.length, 2);
  for (const cancel of [...buttons.map(btn => () => btn.click()), () => mask.click(), () => document.keydown('Escape')]) {
    open(); visible(true); cancel(); confirm.click(); flush(); visible(false);
    assert.equal(requests.length, 0);
  }
  open(); mask.click(); open(); flush(); visible(true);
  assert.match($(prefix + 'Body').innerHTML, /unit-A/);
  select('B'); confirm.click(); confirm.click(); select('C');
  assert.equal(requests.length, 1);
  const { route, opts, resolve } = requests[0];
  assert.equal(route, deleting ? 'devices.delete' : 'devices.update');
  assert.equal(opts.method, deleting ? 'DELETE' : 'PATCH');
  assert.equal(opts.params.id, 'A');
  if (!deleting) assert.equal(opts.body.enabled, false);
  resolve({ devices: devices.map(d => ({ ...d, enabled: d.id !== 'A' })) });
  await tick(); flush(); visible(false);
  assert.equal($('devDetailName').textContent, 'unit-C');
  if (deleting) assert.doesNotMatch($('devList').innerHTML, /data-did="A"/);
  else {
    select('A'); open();
    assert.equal(requests[1].opts.body.enabled, true);
    requests[1].resolve({ devices }); await tick();
    open(); visible(true);
  }
}
Promise.all(['Delete', 'Disable'].map(check)).then(() => console.log('Device modal checks passed'));
