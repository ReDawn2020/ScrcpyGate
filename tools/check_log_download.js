'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const test = require('node:test');
const vm = require('node:vm');
const { endpoints } = require('../server/internal/web/pages.json');
const source = name => fs.readFileSync(require.resolve('../static/' + name), 'utf8');
const settled = () => new Promise(resolve => setImmediate(resolve));

// Exercise the real shared client without the V2 adapter, a live server or a browser.
function client() {
  const calls = [], downloads = [], timers = [], revoked = [];
  const fields = {};
  for (const [, id] of source('pages/security.html').matchAll(/id="(vis-[^"]+)"/g)) {
    fields[id] = Object.assign(new EventTarget(), {
      value: '', getAttribute(key) { return this[key]; }, setAttribute(key, value) { this[key] = value; }
    });
  }
  const document = Object.assign(new EventTarget(), {
    cookie: 'csrf_token=local-test',
    querySelector: selector => selector === '.vis-card' ? {} : null,
    getElementById: id => fields[id],
    createElement: () => ({ click() { downloads.push(this); }, remove() { this.removed = true; } }),
    body: { appendChild() {} }
  });
  class LocalURL extends URL {
    static createObjectURL(blob) { LocalURL.blob = blob; return 'blob:local'; }
    static revokeObjectURL(url) { revoked.push(url); }
  }
  const record = { source_ip: '192.0.2.12', account: ' =1+1', decision: 'deny_network', status: 403, route_template: '/a<test>' };
  const window = {
    ScrcpyGateConfig: { endpoints }, location: new URL('https://example.test/security'),
    setTimeout(fn, delay) { timers.push({ fn, delay }); },
    async fetch(url, options) {
      const { pathname, searchParams } = new URL(url);
      calls.push({ pathname, query: Object.fromEntries(searchParams), ...options });
      if (pathname.endsWith('/records')) return Response.json({
        items: [record], enabled: false, retention_days: 7, page: { has_more: true, next_before_id: 42 }
      });
      if (pathname.endsWith('/export')) return Response.json({ records: [record], truncated: true });
      return Response.json({ ok: true });
    }
  };
  const context = vm.createContext({ window, document, URL: LocalURL, Headers, FormData, Blob });
  vm.runInContext(source('shared/api.js'), context);
  return { api: window.ScrcpyGateApi, context, calls, fields, downloads, timers, revoked, LocalURL };
}

test('CSV quotes delimiters, line breaks and object fields and neutralizes spreadsheet formulas', () => {
  const { api } = client();
  const csv = api.toCsv(['account', 'path'], [{ account: '  =1+1', path: '/a,"b"' }, { account: null, path: 'a\nb' }]);
  assert.equal(csv, '\ufeffaccount,path\r\n\'  =1+1,"/a,""b"""\r\n,"a\nb"');
  for (const text of ['=x', ' +x', '-x', '@x', '\tcmd', '\rtest', '\ncmd']) {
    assert.match(api.toCsv(['raw'], [{ raw: text }]), /^\ufeffraw\r\n"?'/);
  }
  assert.equal(api.toCsv(['metadata'], [{ metadata: { a: 1 } }]), '\ufeffmetadata\r\n"{""a"":1}"');
});

test('downloads use only a local Blob URL and revoke it after removing the link', () => {
  const { api, downloads, timers, revoked } = client();
  api.saveBlob(new Blob(['test']), 'logs.txt');
  assert.equal(downloads[0].href, 'blob:local');
  assert.equal(downloads[0].download, 'logs.txt');
  assert.equal(downloads[0].removed, true);
  assert.deepEqual(revoked, []);
  assert.ok(timers[0].delay > 0);
  timers[0].fn();
  assert.deepEqual(revoked, ['blob:local']);
  assert.doesNotMatch(source('shared/logs-page.js'), /downloadUrl|safeDownloadUrl|window\.open\(/);
});

test('direct ban and access settings routes retain methods, CSRF and IP encoding', async () => {
  const { api, calls } = client();
  const params = { ip: '2001:db8::1' };
  for (const name of ['access.settings.update', 'ban.list', 'ban.create', 'ban.lift', 'ban.events']) {
    await api.configured(name, { params });
  }
  assert.deepEqual(calls.map(c => [c.pathname, c.method]), [
    ['/api/admin/settings', 'PUT'], ['/api/admin/ip-bans', 'GET'], ['/api/admin/ip-bans', 'POST'],
    ['/api/admin/ip-bans/2001%3Adb8%3A%3A1', 'DELETE'], ['/api/admin/ip-bans/2001%3Adb8%3A%3A1/events', 'GET']
  ]);
  assert.ok(calls.every(c => c.headers.get('X-CSRF-Token') === 'local-test'));
  for (const name of ['access.summary', 'access.hints', 'access.status', 'alerts.list', 'alerts.resolve']) {
    assert.equal(api.isConfigured(name), false);
  }
});

test('access export applies all filters without paging and displays the network decision and truncation', async () => {
  const { context, fields, calls, downloads, LocalURL } = client();
  vm.runInContext(source('shared/page-runtime.js'), context);
  vm.runInContext(source('shared/access-log-panel.js'), context);
  await settled();
  assert.equal(fields['vis-enabled']['aria-checked'], 'false');
  assert.equal(fields['vis-retention'].value, '7');
  const dispatch = (id, type = 'click') => fields['vis-' + id].dispatchEvent(new Event(type));
  for (const [key, value] of Object.entries({ ip: '192.0.2.12', window: '3600', status: '4xx', code: '403',
    decision: 'deny_network', ban: 'clear', identity: 'anonymous', kind: 'api' })) {
    fields['vis-filter-' + key].value = value;
    dispatch('filter-' + key, 'input');
  }
  fields['vis-filter-admin-poll'].checked = true;
  dispatch('apply');
  await settled();
  const { query } = calls.at(-1);
  assert.equal(query.to_ts - query.from_ts, 3600);
  assert.equal(query.decision, 'deny_network');
  assert.equal(query.ban_state, 'clear');
  assert.equal(query.identity, 'anonymous');
  assert.equal(query.kind, 'api');
  assert.equal(query.status_class, '4xx');
  assert.equal(query.status, '403');
  assert.equal(query.source_ip, '192.0.2.12');
  assert.equal(query.include_admin_poll, '1');
  assert.match(fields['vis-ip-rows'].innerHTML, /网络访问限制/);
  assert.match(fields['vis-ip-rows'].innerHTML, /&lt;test&gt;/);
  dispatch('more');
  await settled();
  assert.equal(calls.at(-1).query.before_id, '42');
  const { limit, ...filters } = query;
  assert.equal(limit, '50');
  for (const format of ['csv', 'json']) {
    dispatch(format);
    await settled();
    const request = calls.at(-1);
    assert.equal(request.pathname, '/api/admin/access/export');
    assert.equal(request.method, 'POST');
    assert.deepEqual(Object.fromEntries(new URLSearchParams(JSON.parse(request.body))), filters);
    assert.equal(downloads.at(-1).download, 'scrcpygate-access.' + format);
    const text = await LocalURL.blob.text();
    if (format === 'csv') assert.match(text, /' =1\+1/);
    else assert.equal(JSON.parse(text).truncated, true);
    assert.match(fields['vis-status'].textContent, /上限/);
  }
});
