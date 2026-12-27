(function () {
  'use strict';

  function byId(id) { return document.getElementById(id); }
  var form = byId('networkForm');
  var fields = byId('networkFields');
  var scope = byId('networkScope');
  var http = byId('networkHttpScope');
  var allowlist = byId('networkAllowlist');
  var confirmHttp = byId('networkConfirmHttp');
  var refresh = byId('networkRefresh');
  var save = byId('networkSave');
  var status = byId('networkStatus');
  var lists = byId('networkLists');
  var levels = ['none', 'local', 'lan', 'public'];
  var snapshot = null;
  var busy = false;
  var conflict = false;

  function report(message, tone) {
    status.textContent = message;
    status.dataset.tone = tone || '';
  }

  function entries() {
    return allowlist.value.split(/[,，\r\n]/).map(function (item) { return item.trim(); }).filter(Boolean);
  }

  function dirty() {
    return snapshot && (scope.value !== snapshot.scope || http.value !== (snapshot.secure_cookie ? 'none' : snapshot.http_scope) ||
      entries().join('\n') !== snapshot.allowlist.join('\n'));
  }

  function sync() {
    refresh.disabled = busy;
    fields.disabled = busy || !snapshot;
    if (!snapshot) { save.disabled = true; return; }
    var limit = snapshot.secure_cookie ? 0 : levels.indexOf(scope.value);
    for (var option of http.options) option.disabled = levels.indexOf(option.value) > limit;
    if (levels.indexOf(http.value) > limit) http.value = levels[limit];
    http.disabled = snapshot.secure_cookie;
    var risky = http.value === 'lan' || http.value === 'public';
    byId('networkRisk').hidden = !risky;
    confirmHttp.required = risky;
    save.disabled = busy || conflict || (snapshot.secure_cookie && snapshot.scheme !== 'https') || (risky && !confirmHttp.checked);
  }

  function render(data) {
    if (!data || !Number.isSafeInteger(data.revision) || typeof data.configured !== 'boolean' ||
        typeof data.secure_cookie !== 'boolean' || levels.indexOf(data.scope) < 1 || !levels.includes(data.http_scope) ||
        !['http', 'https'].includes(data.scheme) || levels.indexOf(data.source_scope) < 1 ||
        !Array.isArray(data.allowlist) || !data.allowlists) throw new Error('Invalid network settings');
    snapshot = data;
    conflict = false;
    scope.value = data.scope;
    http.value = data.http_scope;
    allowlist.value = data.allowlist.join('\n');
    confirmHttp.checked = false;
    byId('networkCompatibility').hidden = data.configured;
    byId('networkSourceIp').textContent = data.source_ip || '—';
    byId('networkSourceScope').textContent = { local: '本机', lan: '局域网', public: '公网' }[data.source_scope] || '—';
    byId('networkScheme').textContent = data.scheme.toUpperCase();
    byId('networkHttpHint').textContent = data.secure_cookie ? '已启用安全 Cookie，无法放行 HTTP。请通过 HTTPS 保存。'
      : 'HTTP 范围不能超过访问范围，其他获准来源必须使用 HTTPS。';
    byId('networkSecureCookie').textContent = data.secure_cookie ? '已启用' : '未启用';
    byId('networkTrustProxy').textContent = data.trust_proxy ? '已启用' : '未启用';
    lists.querySelectorAll('[data-network-list]').forEach(function (node) {
      var values = data.allowlists[node.dataset.networkList];
      node.textContent = Array.isArray(values) && values.length ? values.join('\n') : '—';
    });
    fields.hidden = lists.hidden = false;
  }

  function saveError(error) {
    var detail = error && error.detail;
    var code = detail && detail.payload && detail.payload.code;
    if (code === 'self_lockout') return '新设置会阻止当前连接。请检查访问范围、HTTP 范围和来源白名单。';
    if (code === 'http_confirmation_required') return '请先确认 HTTP 明文传输风险。';
    if (code === 'secure_cookie_required') return '已启用安全 Cookie，无法放行 HTTP。请通过 HTTPS 保存。';
    if (code === 'revision_conflict') {
      conflict = true;
      return '网络设置已更改，请刷新后再编辑。';
    }
    if (detail && detail.status === 400) return '请检查访问范围和白名单中的 IP 或 CIDR。';
    return '无法确认保存结果，请刷新核对。';
  }

  async function request(body) {
    if (busy) return;
    busy = true;
    sync();
    report(body ? '保存中…' : '刷新中…');
    try {
      var api = window.ScrcpyGateApi;
      var data = body ? await api.configured('network.access.update', { method: 'PUT', body: body })
        : await api.configured('network.access');
      render(data);
      report(body ? '已保存并立即生效' : '设置只在点击保存后生效。', body ? 'ok' : '');
    } catch (error) {
      report(body ? saveError(error) : '网络设置加载失败，请点击「刷新」重试。', 'error');
    } finally {
      busy = false;
      sync();
    }
  }

  function changed(event) {
    if (event.target === scope || event.target === http) confirmHttp.checked = false;
    sync();
    if (!conflict) report(dirty() ? '有未保存的修改' : '设置只在点击保存后生效。');
  }
  scope.addEventListener('change', changed);
  http.addEventListener('change', changed);
  allowlist.addEventListener('input', changed);
  confirmHttp.addEventListener('change', changed);
  refresh.addEventListener('click', async function () {
    if (dirty() && !await window.ScrcpyGateSecurity.confirm({ title: '刷新', message: '放弃未保存的修改？', accept: '刷新' })) return;
    request();
  });
  form.addEventListener('submit', function (event) {
    event.preventDefault();
    sync();
    if (save.disabled) return;
    var values = entries();
    if (values.length > 256) {
      report('来源白名单最多可填 256 项。', 'error');
      allowlist.focus();
      return;
    }
    var body = { revision: snapshot.revision, scope: scope.value, http_scope: http.value,
      allowlist: values, confirm_http: confirmHttp.required && confirmHttp.checked };
    confirmHttp.checked = false;
    request(body);
  });
  window.ScrcpyGateNetwork = { ensureLoaded: function () { if (!snapshot) request(); } };
})();
