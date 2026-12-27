// Offline browser compatibility checks, using only the built-in local benchmark.
'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const {createHash, webcrypto} = require('node:crypto');
const solver = fs.readFileSync(require.resolve('../static/shared/pow-solver.js'), 'utf8');
const vendor = fs.readFileSync(require.resolve('../static/vendor/sha256.min.js'));

function browser(protocol, native = false) {
  const loads = [];
  const context = vm.createContext({TextEncoder, performance, location: {protocol},
    crypto: native ? webcrypto : {getRandomValues: webcrypto.getRandomValues.bind(webcrypto)},
    importScripts(path) {
      assert.equal(path, '/static/vendor/sha256.min.js');
      loads.push(path);
      vm.runInContext(vendor.toString(), context);
    }});
  context.self = context;
  vm.runInContext(solver, context);
  return {api: context.ScrcpyGatePow, loads};
}

test('no compatibility library without explicit HTTP consent, including HTTPS without Web Crypto', async () => {
  for (const protocol of ['http:', 'https:']) {
    const {api, loads} = browser(protocol);
    await assert.rejects(api.benchmark(), /webcrypto_unavailable/);
    await assert.rejects(api.benchmark({allowHttp: 'true'}), /webcrypto_unavailable/);
    if (protocol === 'https:') await assert.rejects(api.benchmark({allowHttp: true}), /webcrypto_unavailable/);
    assert.equal(loads.length, 0);
  }
});

test('pinned browser digest works offline and never replaces available Web Crypto', async () => {
  assert.equal(createHash('sha256').update(vendor).digest('hex'),
    '4b53da9acab6a5d4010107be2025002fe1a22da64804dd5200b46895cb899219');
  for (const native of [true, false]) {
    const {api, loads} = browser('http:', native);
    const result = await api.benchmark({allowHttp: true});
    assert.equal(result.hashes, 4096);
    assert.equal(loads.length, native ? 0 : 1);
    if (!native) await assert.rejects(api.benchmark(), /webcrypto_unavailable/);
  }
});
