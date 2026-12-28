'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

test('ALAS editor loads a single projection and forces only explicit refreshes', async () => {
  const manifest = require('../server/internal/web/pages.json');
  const window = {ScrcpyGateConfig: manifest, addEventListener() {}};
  const context = vm.createContext({window, document: new EventTarget()});
  const script = name => vm.runInContext(fs.readFileSync(require.resolve('../static/shared/' + name), 'utf8'), context);
  script('api.js');
  script('session.js');
  for (const tag of manifest.scripts['alas.html']) {
    const adapter = tag.match(/\/shared\/((?:alas-api|v2-adapter)\.js)"/);
    if (adapter) script(adapter[1]);
  }
  const requests = [];
  const api = window.ScrcpyGateApi;
  const load = query => api.configured('alas.overview', {query});
  api.request = async (path, opts) => {
    requests.push([path, opts.query.overview, opts.query.refresh, opts.force]);
    return {
      settings: {mode: 'redawn', enabled: true, token_set: true},
      status: {connection_state: 'connected', runtime_configs: ['甲', '乙'], config_statuses: [{config: '甲', status: 'running', task: 'Test'}]},
      users: [{username: 'admin', role: 'admin'}, {username: 'viewer', role: 'user', device_ids: ['dev_a'], is_active: false, expiration_state: 'expired'}],
      devices: [{device_id: 'dev_a', name: 'A', adb_state: 'online'}, {device_id: 'dev_b', enabled: false}],
      assignments: [{username: 'viewer', device_id: 'dev_a', config_name: '甲', can_run: false}]
    };
  };
  const result = await load();
  assert.equal(result.users[0].deviceIds, null);
  assert.equal(result.users[1].status, 'expired');
  assert.deepEqual(result.users[1].deviceIds, ['dev_a']);
  assert.equal(result.devices[0].online, true);
  assert.equal(result.devices[1].status, 'disabled');
  assert.equal(result.configs[0].task, 'Test');
  assert.equal(result.configs[1].bound, false);
  assert.equal(result.relations[0].canRun, false);
  await load({refresh: true});
  assert.deepEqual(requests, [['/api/admin/alas', '1', undefined, false], ['/api/admin/alas', '1', '1', true]]);
});
