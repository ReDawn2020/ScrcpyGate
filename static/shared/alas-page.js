/* Extracted from static/pages/alas.html. */
(function () {
      'use strict';
      var dashboard = window.ScrcpyGateDashboard || {};

      /* ===== 数据模型 ===== */
      var DEVICES = [];
      var USERS = [];
      var CONFIGS = [];
      var RELS = [];
      var FEATURE_GROUPS = [];
      var featuresLoaded = false;

      /* ===== 全局状态 ===== */
      var serviceEnabled = false;
      var serviceKnown = false;
      var activeMode = 'redawn';
      var defaultAlasUrl = 'http://127.0.0.1:22267';
      var savedUrls = { redawn: defaultAlasUrl, gyre: defaultAlasUrl };
      var drawerFields = { mode: 'alasMode', url: 'alasRuntimeUrl', secret: 'alasTokenInput', urlLabel: 'alasUrlLabel', secretLabel: 'alasSecretLabel', hint: 'alasWebuiHint' };
      var setupFields = { mode: 'setupMode', url: 'setupUrl', secret: 'setupSecret', urlLabel: 'setupUrlLabel', secretLabel: 'setupSecretLabel', hint: 'setupWebuiHint' };
      var draftCheck = null, checkSequence = 0;
      var connState = 'unchecked'; /* unchecked / connected / timeout / unreachable / token-missing */
      var lastCheckText = '—';
      var tokenConfigured = false;
      var tokenKnown = false;
      // 服务端 ALAS Token 加密密钥状态（{configured, valid, source}）；
      // 旧服务端不带该字段时为 null，页面不做提示。
      var tokenKeyState = null;
      // 隐藏清单（写死在服务端）的列表顺序，与后端 RULE_KEYS 一致
      var RULE_ORDER = ['labels', 'route_markers', 'field_prefixes', 'settings_markers', 'settings_tasks'];
      var workbenchAlasVisible = true;
      var syncState = 'loading'; /* loading / empty / error / ready */
      var syncTimeText = '—';
      var dataState = 'loading';
      var dataErrorText = '';
      var alasExternalUrl = '';
      var currentView = 'users';
      var selectedUserId = null;
      var selectedCfgId = null;
      var userFilter = 'all';
      var userQuery = '';
      var cfgQuery = '';
      var linkMode = 'add'; /* add / edit */
      var linkRelId = null;
      var linkPresetUser = null;
      var linkPresetCfg = null;
      var linkGrantContext = '';

      /* ===== 工具函数 ===== */
      function $(id) { return document.getElementById(id); }
      function esc(s) {
        return String(s == null ? '' : s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
      }
      function icon(name) { return '<i data-lucide="' + name + '"></i>'; }
      function refreshIcons() { if (window.lucide) { lucide.createIcons(); } }
      function nowTime() {
        var d = new Date();
        function p(n) { return (n < 10 ? '0' : '') + n; }
        return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
      }
      function daysUntil(expiryStr) {
        var t = new Date(expiryStr + 'T00:00:00').getTime();
        var now = new Date(); now.setHours(0, 0, 0, 0);
        return Math.round((t - now.getTime()) / 86400000);
      }
      function userById(id) { for (var i = 0; i < USERS.length; i++) { if (USERS[i].id === id) return USERS[i]; } return null; }
      function cfgById(id) { for (var i = 0; i < CONFIGS.length; i++) { if (CONFIGS[i].id === id) return CONFIGS[i]; } return null; }
      function devById(id) { for (var i = 0; i < DEVICES.length; i++) { if (DEVICES[i].id === id) return DEVICES[i]; } return null; }
      function cfgRels(cfgId) { return RELS.filter(function (r) { return r.cfgId === cfgId; }); }
      function userRels(userId) { return RELS.filter(function (r) { return r.userId === userId; }); }
      function resourceStatus(value) {
        if (value && typeof value === 'object') {
          if (typeof value.online === 'boolean') return value.online ? 'online' : 'offline';
          value = value.status || value.state || value.health;
        }
        var state = String(value == null ? '' : value).trim().toLowerCase();
        if (['online', 'healthy', 'connected', 'running', 'ready', 'ok'].indexOf(state) >= 0) return 'online';
        if (['offline', 'unreachable', 'disconnected', 'error', 'disabled', 'failed'].indexOf(state) >= 0) return 'offline';
        return 'unknown';
      }
      function userInit(u) { return esc(u.name.substring(0, 1).toUpperCase()); }
      function tr(s) { return window.ScrcpyGateI18n ? window.ScrcpyGateI18n.t(String(s == null ? '' : s)) : String(s == null ? '' : s); }
      function statusText(value, fallbackZh, fallbackEn) {
        return dashboard.statusLabel ? dashboard.statusLabel(value, fallbackZh, fallbackEn) : tr(fallbackZh || value || '未检查');
      }
      function allowedExternalOrigins() {
        var cfg = window.ScrcpyGateConfig || {};
        var out = [];
        ['allowedAlasOrigins', 'allowedExternalOrigins'].forEach(function (key) {
          var value = cfg[key];
          if (typeof value === 'string') { value = [value]; }
          if (Array.isArray(value)) { out = out.concat(value); }
        });
        return out.map(function (origin) {
          try { return new URL(String(origin), window.location.origin).origin; } catch (e) { return ''; }
        }).filter(Boolean);
      }
      function safeExternalUrl(raw) {
        var value = String(raw == null ? '' : raw).trim();
        if (!value || value === '#') return '';
        try {
          var url = new URL(value, window.location.origin);
          if (url.protocol !== 'http:' && url.protocol !== 'https:') return '';
          if (url.origin === window.location.origin) return url.pathname + url.search + url.hash;
          return allowedExternalOrigins().indexOf(url.origin) >= 0 ? url.href : '';
        } catch (e) {
          return '';
        }
      }
      function setExternalLink(el, raw) {
        if (!el) return;
        var href = safeExternalUrl(raw);
        el.href = href || '#';
        el.setAttribute('aria-disabled', href ? 'false' : 'true');
        el.classList.toggle('disabled', !href);
      }
      function setLoading(btn, on, label) {
        if (!btn) return;
        if (on) {
          if (!btn.getAttribute('data-alas-orig')) { btn.setAttribute('data-alas-orig', btn.innerHTML); }
          btn.classList.add('loading');
          btn.innerHTML = '<span class="alas-spinner"></span>' + (label ? esc(tr(label)) : esc(tr('处理中…')));
        } else {
          btn.classList.remove('loading');
          var orig = btn.getAttribute('data-alas-orig');
          if (orig) { btn.innerHTML = orig; btn.removeAttribute('data-alas-orig'); }
        }
      }
      function toast(msg, type) {
        var wrap = $('alasToastWrap');
        if (!wrap) return;
        var t = document.createElement('div');
        t.className = 'alas-toast ' + (type || 'info');
        t.innerHTML = icon(type === 'success' ? 'circle-check' : (type === 'error' ? 'circle-x' : 'info')) + '<span>' + esc(tr(msg)) + '</span>';
        wrap.appendChild(t);
        refreshIcons();
        requestAnimationFrame(function () { t.classList.add('show'); });
        setTimeout(function () {
          t.classList.add('out');
          setTimeout(function () { if (t.parentNode) { t.parentNode.removeChild(t); } }, 260);
        }, 3000);
      }
      function confirmModal(opts) {
        var modal = $('alasConfirmModal'), mask = $('alasModalMask'), okBtn = $('alasConfirmOk'), cancelBtn = $('alasConfirmCancel');
        $('alasConfirmTitle').textContent = tr(opts.title || '确认操作');
        var body = $('alasConfirmBody');
        body.textContent = '';
        if (opts.bodyNode) {
          body.appendChild(opts.bodyNode);
        } else {
          body.textContent = tr(opts.body || '');
        }
        okBtn.className = 'btn-primary' + (opts.danger ? ' danger' : '');
        okBtn.innerHTML = icon('check') + '<span>' + esc(tr(opts.okText || '确认')) + '</span>';
        okBtn.removeAttribute('data-alas-orig');
        okBtn.onclick = function () {
          if (opts.onConfirm) { opts.onConfirm(function () { closeModal(); }, function (on) { setLoading(okBtn, on, '处理中…'); }); }
          else { closeModal(); }
        };
        cancelBtn.onclick = closeModal;
        modal.classList.add('open');
        mask.classList.add('open');
        modal.setAttribute('aria-hidden', 'false');
        modal.hidden = false;
        mask.hidden = false;
        refreshIcons();
      }
      function closeModal() {
        var modal = $('alasConfirmModal'), mask = $('alasModalMask');
        modal.classList.remove('open');
        mask.classList.remove('open');
        setTimeout(function () {
          modal.hidden = true;
          mask.hidden = true;
          modal.setAttribute('aria-hidden', 'true');
        }, 190);
      }
      var drawerOpeners = {};
      function openDrawer(id) {
        var maskId = id === 'alasConnDrawer' ? 'alasConnMask' : 'alasLinkMask';
        if (!$(id).classList.contains('open')) drawerOpeners[id] = document.activeElement;
        $(id).classList.add('open');
        $(maskId).classList.add('open');
        $(id).setAttribute('aria-hidden', 'false');
        $(id).removeAttribute('inert');
        $(maskId).hidden = false;
        var first = $(id).querySelector('button');
        if (first) first.focus({ preventScroll: true });
      }
      function closeDrawer(id) {
        var maskId = id === 'alasConnDrawer' ? 'alasConnMask' : 'alasLinkMask';
        if (id === 'alasConnDrawer') {
          $('alasTokenInput').value = '';
          checkSequence++;
        }
        if ($(id).contains(document.activeElement)) {
          var opener = drawerOpeners[id];
          if (opener && opener.isConnected && !opener.disabled && !opener.closest('[inert]')) opener.focus({ preventScroll: true });
          if ($(id).contains(document.activeElement)) document.activeElement.blur();
        }
        $(id).classList.remove('open');
        $(maskId).classList.remove('open');
        $(id).setAttribute('aria-hidden', 'true');
        $(id).setAttribute('inert', '');
        setTimeout(function () { if (!$(maskId).classList.contains('open')) $(maskId).hidden = true; }, 190);
      }
       function apiError(error) { return tr(window.ScrcpyGateApi ? window.ScrcpyGateApi.errorMessage(error) : '数据服务不可用'); }
       /* 改绑到另一台设备＝移动：服务端先回 409（结构化 detail），
          取出来交给二次确认，确认后带 confirmMove 重试。 */
       function alasMoveConfirm(error) {
         var payload = error && error.detail && error.detail.payload;
         var detail = payload && payload.detail;
         if (detail && typeof detail === 'object' && detail.code === 'alas_binding_move_confirm') return detail;
         return null;
       }
       function apiList(payload) { return window.ScrcpyGateApi ? window.ScrcpyGateApi.list(payload) : []; }
       function unwrapData(payload) {
         if (!payload || typeof payload !== 'object') { return {}; }
         return payload.data && typeof payload.data === 'object' && !Array.isArray(payload.data) ? payload.data : payload;
       }
       function guardService(endpoint) {
         if (!serviceEnabled) { toast('ALAS 服务未启用', 'error'); return false; }
         if (endpoint && !window.ScrcpyGateApi.isConfigured(endpoint)) { toast('接口尚未配置：' + endpoint, 'error'); return false; }
         return true;
       }

       function normalizeAlasUser(u) {
         u = u || {};
         return { id: String(u.id || u.userId || u.username || ''), username: String(u.username || u.id || u.userId || ''), name: String(u.name || u.displayName || u.username || u.email || u.id || '未命名用户'), role: String(u.role || 'user'), status: String(u.status || (u.disabled ? 'disabled' : 'active')), expiry: u.expiry || u.expiresAt || '', deviceIds: u.deviceIds === null ? null : (Array.isArray(u.deviceIds) ? u.deviceIds.map(String) : []) };
       }
       function normalizeAlasDevice(d) {
         d = d || {};
         var status = resourceStatus(d);
         return { id: String(d.id || d.deviceId || d.serial || ''), name: String(d.name || d.displayName || d.model || d.serial || d.id || '未命名设备'), model: String(d.model || d.product || '—'), connectionLabel: d.connectionLabel, status: status, online: status === 'online' ? true : (status === 'offline' ? false : null) };
       }
       function normalizeAlasConfig(c) {
         c = c || {};
         return { id: String(c.id || c.configId || c.name || ''), name: String(c.name || c.displayName || c.id || '未命名配置'), task: String(c.task || c.taskName || '—'), inRuntime: c.inRuntime !== false, device: c.device || c.deviceId || null, bound: c.bound !== false, runtime: String(c.runtime || c.status || 'unknown').trim().toLowerCase(), stopReason: c.stopReason || null, updatedAt: c.updatedAt || c.updated_at || '—', openUrl: c.openUrl || c.url || '' };
       }
       function normalizeAlasRel(r) {
         r = r || {};
         return { id: String(r.id || r.relationId || ''), userId: String(r.userId || r.user_id || ''), cfgId: String(r.cfgId || r.configId || r.config_id || ''), device: r.device || r.deviceId || null, def: !!(r.def || r.default || r.isDefault), run: r.run !== false && r.canRun !== false, edit: !!(r.edit || r.canEdit), updatedAt: r.updatedAt || r.updated_at || '—' };
       }
       function applyOverview(payload) {
         var d = unwrapData(payload);
         var users = d.users || d.accounts || apiList(d.userList);
         var devices = d.devices || apiList(d.deviceList);
         var configs = d.configs || d.configurations || apiList(d.configList);
         var relations = d.relations || d.rels || d.assignments || apiList(d.relationList);
         USERS = (Array.isArray(users) ? users : []).map(normalizeAlasUser).filter(function (u) { return u.id; });
         DEVICES = (Array.isArray(devices) ? devices : []).map(normalizeAlasDevice).filter(function (x) { return x.id; });
         CONFIGS = (Array.isArray(configs) ? configs : []).map(normalizeAlasConfig).filter(function (c) { return c.id; });
         RELS = (Array.isArray(relations) ? relations : []).map(normalizeAlasRel).filter(function (r) { return r.id && r.userId && r.cfgId; });
         activeMode = d.mode === 'gyre' ? 'gyre' : 'redawn';
         savedUrls = { redawn: d.redawnUrl || defaultAlasUrl, gyre: d.gyreUrl || defaultAlasUrl };
         if (d.runtimeUrl || d.runtimeURL) savedUrls[activeMode] = d.runtimeUrl || d.runtimeURL;
         var serviceValue = d.serviceEnabled !== undefined ? d.serviceEnabled : d.enabled;
         serviceKnown = typeof serviceValue === 'boolean';
         serviceEnabled = serviceKnown && serviceValue;
         connState = d.connection && (d.connection.state || d.connection.status) || (d.runtimeConnected === true ? 'connected' : 'unchecked');
          var tokenValue = d.tokenConfigured !== undefined ? d.tokenConfigured : d.hasToken;
          tokenKnown = typeof tokenValue === 'boolean';
          tokenConfigured = tokenKnown && tokenValue;
          workbenchAlasVisible = d.workbenchAlasVisible !== false && d.workbench_alas_visible !== false;
          tokenKeyState = d.tokenKey || d.token_key || null;
         lastCheckText = d.lastCheckAt || d.lastCheckText || '—';
         syncTimeText = d.syncedAt || d.syncTime || '—';
         alasExternalUrl = safeExternalUrl(d.openUrl !== undefined ? d.openUrl : (d.externalUrl || d.alasUrl));
         if (!$('alasConnDrawer').classList.contains('open')) resetDrawerFields();
         dataState = 'ready';
         syncState = CONFIGS.length ? 'ready' : 'empty';
         if (selectedUserId && !userById(selectedUserId)) { selectedUserId = null; }
         if (selectedCfgId && !cfgById(selectedCfgId)) { selectedCfgId = null; }
         if (!selectedUserId && USERS.length) { selectedUserId = USERS[0].id; }
         if (!selectedCfgId && CONFIGS.length) { selectedCfgId = CONFIGS[0].id; }
         $('alasCfgOpenAlas').href = '#';
         renderAll();
       }
       var overviewRequest = null;
       var alasLastRefreshAt = 0;
       // Only the explicit administrator action may create device bindings.
       var autoBindState = 'idle';
       function maybeAutoBind() {
         if (autoBindState !== 'idle') { return; }
         if (!window.ScrcpyGateApi.isConfigured('alas.autoBind')) { return; }
         if (!serviceEnabled || !tokenConfigured) { return; }
         autoBindState = 'running';
         window.ScrcpyGateApi.configured('alas.autoBind', { method: 'POST', body: {} }).then(function (payload) {
           var d = unwrapData(payload) || {};
           autoBindState = 'done';
           if (!d.ok) { toast('读取 ALAS 配置失败', 'error'); return; }
           var created = d.created || [];
           var skipped = d.skipped || [];
           if (created.length) {
             toast('已按 ALAS 配置里的 ADB 地址自动绑定 ' + created.length + ' 个配置', 'success');
             // 等本轮 overview 请求收尾（overviewRequest 在 finally 里才清空）再重新拉，否则会被去重。
             window.setTimeout(function () { loadOverview(false).catch(function () {}); }, 0);
             return;
           }
           var conflicts = skipped.filter(function (item) {
             return item && (item.reason === 'device_conflict' || item.reason === 'ambiguous');
           });
           if (conflicts.length) {
             toast('有 ' + conflicts.length + ' 个配置需要人工确认（关联设备不一致或匹配不唯一）', 'info');
           } else toast('没有可新增的匹配，请核对设备和配置', 'info');
         }).catch(function () { autoBindState = 'done'; toast('读取 ALAS 配置失败', 'error'); });
       }
       function loadOverview(showMessage, autoRefresh) {
         var background = dataState === 'ready' && (USERS.length || DEVICES.length || CONFIGS.length || RELS.length);
         if (overviewRequest) return overviewRequest;
         if (!background) {
           dataState = 'loading'; syncState = 'loading'; renderAll();
         }
         alasLastRefreshAt = Date.now();
         overviewRequest = window.ScrcpyGateApi.configured('alas.overview', { query: { include: 'users,devices,configs,relations', refresh: !autoRefresh }, background: !!(autoRefresh && background) }).then(function (payload) {
           applyOverview(payload);
           if (serviceEnabled) startAlasHeartbeat(); else stopAlasHeartbeat();
           if (showMessage) { toast('ALAS 数据已刷新', 'success'); }
           return payload;
         }).catch(function (error) {
           dataErrorText = apiError(error);
           if (background) {
             // 后台心跳失败不清空当前数据，也不切换骨架屏；保留最后一次可用状态。
             dataState = 'ready';
             syncState = CONFIGS.length ? 'ready' : 'error';
             if (showMessage) toast(dataErrorText, 'error');
             return Promise.reject(error);
           }
           dataState = 'error'; syncState = 'error';
           USERS = []; DEVICES = []; CONFIGS = []; RELS = []; selectedUserId = null; selectedCfgId = null; serviceEnabled = false; serviceKnown = false; tokenConfigured = false; tokenKnown = false; tokenKeyState = null; alasExternalUrl = '';
           renderAll();
           toast(dataErrorText, 'error');
           throw error;
         }).finally(function () { overviewRequest = null; });
         return overviewRequest;
       }

      /* ===== 统计与渲染 ===== */
      function computeStats() {
        var userIds = {}, cfgIds = {}, conflictIds = Object.create(null), runtimeCount = 0, i;
        for (i = 0; i < RELS.length; i++) { userIds[RELS[i].userId] = 1; cfgIds[RELS[i].cfgId] = 1; }
        for (i = 0; i < CONFIGS.length; i++) {
          if (CONFIGS[i].inRuntime) { runtimeCount++; }
          if (new Set(cfgRels(CONFIGS[i].id).map(function (r) { return r.device; }).filter(Boolean)).size > 1) { conflictIds[CONFIGS[i].id] = 1; }
        }
        return {
          runtime: runtimeCount,
          users: Object.keys(userIds).length,
          allocated: Object.keys(cfgIds).length,
          conflicts: Object.keys(conflictIds).length,
          conflictsList: CONFIGS.filter(function (c) { return conflictIds[c.id] === 1; })
        };
      }
       function connChipState(state, mode) {
         var native = (mode || activeMode) === 'redawn';
         var map = {
           unchecked: { cls: 'alas-none', text: statusText('unknown') },
           connected: { cls: 'online', text: statusText('connected') },
           timeout: { cls: 'offline', text: statusText('timeout') },
           unreachable: { cls: 'offline', text: statusText('unreachable') },
           token_missing: { cls: 'offline', text: native ? tr('需要 WebUI 密码') : statusText('token_missing') },
           token_invalid: { cls: 'offline', text: native ? tr('WebUI 密码无效') : statusText('token_invalid') },
           token_error: { cls: 'offline', text: native ? tr('凭据解密失败') : tr('Token 解密失败') },
           unprotected: { cls: 'offline', text: tr('未启用认证') },
           invalid_response: { cls: 'offline', text: tr('响应无效') },
           error: { cls: 'offline', text: statusText('error') },
           invalid_url: { cls: 'alas-none', text: tr('地址无效') },
           http_error: { cls: 'offline', text: statusText('http_error') }
         };
        return map[(state || connState).replace('token-missing', 'token_missing')] || map.unchecked;
      }
       function renderConnectionStatus() {
         var mode = $('alasMode').value;
         var native = mode === 'redawn';
         var saved = mode === activeMode && $('alasRuntimeUrl').value.trim() === savedUrls[mode];
         var configured = saved && tokenConfigured;
         var tokenChip = $('alasTokenChip');
         tokenChip.className = 'inline-chip ' + (configured ? 'online' : 'alas-none');
         tokenChip.textContent = !tokenKnown ? statusText('unknown') : native
           ? tr(configured ? '连接已验证' : '尚未验证') : tr(configured ? '已配置' : '缺失');
         $('alasTokenClearBtn').hidden = !configured;
         $('alasTokenKeyWarning').hidden = !(tokenKeyState && tokenKeyState.valid === false && (!native || $('alasTokenInput').value));
         var result = draftCheck || { state: saved ? connState : 'unchecked', checkedAt: saved ? lastCheckText : '—' };
         var chip = connChipState(result.state, mode);
         $('alasLastCheckText').textContent = result.checkedAt;
         $('alasConnResultChip').className = 'inline-chip ' + chip.cls;
         $('alasConnResultChip').textContent = chip.text;
         $('alasMatchBtn').hidden = !saved || !configured || !serviceEnabled;
       }
       function renderStats() {
         var s = computeStats();
         var c = connChipState();
         /* 状态条 */
         var dot = $('alasStatusDot');
         $('alasStatusMode').textContent = activeMode === 'redawn' ? 'ReDawn · WebUI' : 'Gyre · Runtime';
         setExternalLink($('alasOpenPageBtn'), alasExternalUrl);
         $('alasOpenPageBtn').hidden = !alasExternalUrl || (serviceKnown && !serviceEnabled);
         $('alasDownloadBtn').hidden = activeMode !== 'gyre';
         $('alasConnBtn').disabled = !serviceKnown;
         $('alasCreateBtn').hidden = activeMode !== 'redawn' || !serviceKnown;
         $('alasCreateBtn').disabled = !serviceEnabled || !tokenConfigured;
         $('alasNativeFeatures').hidden = activeMode !== 'redawn';
         $('alasGyreFeatures').hidden = $('alasVisibilityCard').hidden = activeMode === 'redawn';
         $('alasFeaturesTitle').textContent = tr(activeMode === 'redawn' ? '任务可见性' : '隐藏范围');
         $('alasTabFeaturesBadge').hidden = activeMode === 'redawn';
        dot.className = 'alas-status-dot ' + (c.cls === 'online' ? 'ok' : (c.cls === 'alas-none' ? '' : 'bad'));
         $('alasStatusRuntime').textContent = dataState === 'error' ? statusText('unreachable', '不可用', 'Unavailable') : (dataState === 'loading' ? tr('加载中…') : c.text);
         $('alasStatusService').textContent = dataState === 'ready' ? (serviceKnown ? (serviceEnabled ? tr('已启用') : statusText('disabled')) : statusText('unknown')) : tr('未加载');
        $('alasStatusConfigs').textContent = CONFIGS.length + ' 个配置';
        $('alasStatusConflict').textContent = s.conflicts + ' 个归属冲突';
        $('alasStatusConflictWrap').classList.toggle('warning', s.conflicts > 0);
         $('alasStatusSync').textContent = syncTimeText === '从未' ? tr('从未') : syncTimeText;
        /* 视图徽标 */
        $('alasTabUsersBadge').textContent = USERS.length;
        $('alasTabConfigsBadge').textContent = CONFIGS.length;
         $('alasUsersTotal').textContent = dataState === 'error' ? tr('数据服务不可用') : (dataState === 'loading' ? tr('正在加载…') : USERS.length + ' ' + tr('个可授权账户'));
        /* 冲突警告条 */
        var banner = $('alasConflictBanner');
        banner.hidden = s.conflicts === 0;
        $('alasConflictBannerText').textContent = tr('发现 ') + s.conflicts + ' ' + tr('条配置归属冲突');
        /* 连接抽屉内状态 */
         renderConnectionStatus();
        var svcChip = $('alasServiceChip');
         if (svcChip) {
           svcChip.className = 'chip ' + (!serviceKnown ? 'info' : (serviceEnabled ? 'ok' : 'warn'));
          svcChip.textContent = !serviceKnown ? statusText('unknown') : (serviceEnabled ? tr('当前已启用') : statusText('disabled'));
         }
         var workbenchChip = $('alasWorkbenchChip');
         if (workbenchChip) {
           workbenchChip.className = 'chip ' + (workbenchAlasVisible ? 'ok' : 'warn');
           workbenchChip.textContent = workbenchAlasVisible ? tr('工作台显示') : tr('工作台已隐藏');
         }
         $('alasSyncBtn').disabled = !serviceEnabled || !window.ScrcpyGateApi.isConfigured('alas.overview');
          $('alasCheckConnBtn').disabled = $('alasCheckConnBtn').classList.contains('loading') || !window.ScrcpyGateApi.isConfigured('alas.connection.check');
         $('alasRefreshAllBtn').disabled = !window.ScrcpyGateApi.isConfigured('alas.overview');
         $('alasAddRelBtn').disabled = !window.ScrcpyGateApi.isConfigured('alas.relations.create');
         $('alasSavePermBtn').disabled = !serviceEnabled || !window.ScrcpyGateApi.isConfigured('alas.relations.update');
         $('alasCfgRefreshState').disabled = !serviceEnabled || !window.ScrcpyGateApi.isConfigured('alas.config.status');
       }
       function userStatusChip(u) {
          if (u.status === 'disabled') { return { cls: 'danger', text: statusText('disabled') }; }
          if (u.status === 'expired') { return { cls: 'danger', text: statusText('expired') }; }
          if (!u.expiry) { return { cls: 'ok', text: statusText('normal') }; }
          var d = daysUntil(u.expiry);
         if (d < 0) { return { cls: 'danger', text: statusText('expired') }; }
         if (d <= 30) { return { cls: 'warn', text: tr('剩 ' + d + ' 天') }; }
         return { cls: 'ok', text: statusText('normal') };
       }
       function renderUsers() {
         var list = $('alasUserList');
         if (dataState === 'loading') { list.innerHTML = '<div class="alas-list-empty">正在加载用户数据…</div>'; return; }
         if (dataState === 'error') { list.innerHTML = '<div class="alas-list-empty">' + esc(dataErrorText || '数据服务不可用') + '</div>'; return; }
        var out = '', i;
        var q = userQuery.toLowerCase();
        var conflictIds = computeStats().conflictsList.map(function (c) { return c.id; });
        for (i = 0; i < USERS.length; i++) {
          var u = USERS[i];
          var rels = userRels(u.id);
          var linked = rels.length > 0;
          if (userFilter === 'linked' && !linked) { continue; }
          if (userFilter === 'unlinked' && linked) { continue; }
          if (userFilter === 'conflict') {
            var inConflict = false;
            for (var k = 0; k < rels.length; k++) { if (conflictIds.indexOf(rels[k].cfgId) >= 0) { inConflict = true; break; } }
            if (!inConflict) { continue; }
          }
          if (q && (u.name.toLowerCase().indexOf(q) === -1) && (u.role.indexOf(q) === -1)) { continue; }
          var st = userStatusChip(u);
          var sel = selectedUserId === u.id ? ' active' : '';
          var roleTxt = u.role === 'admin' ? '管理员' : '普通用户';
           var expiryTxt = u.role === 'admin' ? '长期有效' : (u.expiry ? (st.text === '正常' || st.text === '已停用' ? '到期 ' + u.expiry : st.text + ' ' + u.expiry) : st.text);
          out += '<button class="alas-list-button' + sel + '" type="button" aria-pressed="' + (selectedUserId === u.id) + '" aria-controls="alasUserDetail" data-uid="' + esc(u.id) + '">'
            + '<span class="alas-list-avatar">' + userInit(u) + '</span>'
            + '<span class="alas-list-main"><strong data-i18n-skip>' + esc(u.name) + '</strong><span>' + esc(roleTxt + ' · ' + expiryTxt) + '</span></span>'
            + '<span class="alas-list-meta">' + (rels.length ? rels.length + ' 个配置' : '未关联') + '</span>'
            + '</button>';
        }
         if (!out) {
           out = '<div class="alas-list-empty">' + icon('search-x') + '<div>' + (USERS.length ? '没有匹配的用户' : '暂无用户数据') + '</div></div>';
        }
        list.innerHTML = out;
        refreshIcons();
      }
      function restoreListFocus(listId, attribute, value) {
        var buttons = $(listId).querySelectorAll('.alas-list-button');
        for (var i = 0; i < buttons.length; i++) {
          if (buttons[i].getAttribute(attribute) === value) {
            buttons[i].focus({ preventScroll: true });
            return;
          }
        }
      }
      function runtimeText(value) {
        var state = String(value || '').toLowerCase();
         if (state === 'running') { return statusText('running'); }
         if (state === 'updating') { return tr('更新中'); }
         if (state === 'starting' || state === 'stopping') { return tr('状态同步中'); }
        if (state === 'connected' || state === 'online') { return statusText('connected'); }
        if (state === 'stopped' || state === 'idle') { return statusText('stopped'); }
        if (state === 'error') { return statusText('error'); }
        if (state === 'unreachable' || state === 'disconnected') { return statusText('unreachable'); }
        if (state === 'disabled' || state === 'unconfigured') { return statusText(state); }
        return statusText('unknown');
      }
      function renderRelList() {
        if (!selectedUserId) { return; }
        var list = $('alasRelList');
        var u = userById(selectedUserId);
        var rels = userRels(selectedUserId);
        // 管理员自动获得全部 Runtime 配置权限。自动绑定（按 ALAS 配置里的 ADB 地址）落下的
        // 关联是真实绑定行：先列出它们（可编辑/可解除），剩下的 Runtime 配置仍按「自动授权」展示。
        if (u && u.role === 'admin') {
          var autoCfg = CONFIGS.filter(function (c) { return c.inRuntime; });
          var boundIds = {};
          rels.forEach(function (r) { boundIds[r.cfgId] = true; });
          var remaining = autoCfg.filter(function (c) { return !boundIds[c.id]; });
          $('alasRelCount').textContent = rels.length + ' 个已绑定 · ' + remaining.length + ' 个自动授权';
          var out = '';
          for (var i = 0; i < rels.length; i++) { out += relRowHtml(rels[i]); }
          out += remaining.map(function (c) {
            return '<div class="alas-assignment-row">'
              + '<div class="alas-assignment-main"><strong data-i18n-skip>' + esc(c.name) + '</strong><span>自动授权 · 无需关联</span></div>'
              + '<div class="alas-assignment-main"><strong>' + runtimeText(c.runtime) + '</strong><span>运行状态</span></div>'
              + '<div class="alas-permissions"><span class="chip info">管理员权限</span></div>'
              + '</div>';
          }).join('');
          list.innerHTML = out || '<div class="alas-rel-empty">暂无 ALAS 配置</div>';
          refreshIcons();
          return;
        }
        $('alasRelCount').textContent = rels.length + ' 个配置';
        if (!rels.length) {
          list.innerHTML = '<div class="alas-rel-empty">该用户暂无关联的 ALAS 配置</div>';
          return;
        }
        var html = '';
        for (var j = 0; j < rels.length; j++) { html += relRowHtml(rels[j]); }
        list.innerHTML = html;
        refreshIcons();
      }
      /* 单条关联行：管理员与普通用户共用（管理员行因此也能编辑/解除）。 */
      function relRowHtml(r) {
        var cfg = cfgById(r.cfgId);
        if (!cfg) { return ''; }
        var dev = devById(r.device);
        var conflictIds = computeStats().conflictsList.map(function (c) { return c.id; });
        var isConflict = conflictIds.indexOf(r.cfgId) >= 0;
        var subTxt = (r.def ? '默认配置' : '普通配置') + (isConflict ? ' · 归属冲突' : '');
        return '<div class="alas-assignment-row" data-rid="' + esc(r.id) + '">'
          + '<div class="alas-assignment-main"><strong data-i18n-skip>' + esc(cfg.name) + '</strong><span>' + esc(subTxt) + '</span></div>'
          + '<div class="alas-assignment-main"><strong data-i18n-skip>' + esc(dev ? dev.name : '设备未绑定') + '</strong><span>绑定设备</span></div>'
          + '<div class="alas-assignment-main"><strong>' + runtimeText(cfg.runtime) + '</strong><span>运行状态</span></div>'
          + '<div class="alas-permissions">'
          + '<span class="chip ' + (r.run ? 'ok' : '') + '">' + (r.run ? '允许运行' : '仅查看') + '</span>'
          + '<span class="chip ' + (r.edit ? 'info' : '') + '">' + (r.edit ? '允许编辑' : '不可编辑') + '</span>'
          + '</div>'
          + '<div class="alas-row-actions">'
          + '<button class="alas-row-action" type="button" data-rel-edit-btn="' + esc(r.id) + '" title="编辑关联" aria-label="编辑关联">' + icon('pencil') + '</button>'
          + '<button class="alas-row-action danger" type="button" data-rel-del-btn="' + esc(r.id) + '" title="解除关联" aria-label="解除关联">' + icon('trash-2') + '</button>'
          + '</div></div>';
      }
       function renderUserDetail() {
         $('alasExpiredNote').hidden = true;
         $('alasUserRulesBtn').hidden = true;
         if (!selectedUserId || !userById(selectedUserId)) {
           $('alasUserDetailAvatar').textContent = '—'; $('alasUserDetailName').textContent = tr('请选择用户'); $('alasUserDetailMeta').textContent = dataState === 'error' ? tr('数据服务不可用') : tr('暂无可显示的用户'); $('alasRelList').innerHTML = '<div class="alas-rel-empty">' + esc(tr('暂无配置关联')) + '</div>'; $('alasRelCount').textContent = '0 ' + tr('个配置'); $('alasAddRelBtn').disabled = true; return;
         }
        var u = userById(selectedUserId);
        $('alasUserDetailAvatar').textContent = userInit(u);
        $('alasUserDetailName').textContent = u.name;
        var st = userStatusChip(u);
        var rels = userRels(u.id);
        var roleTxt = u.role === 'admin' ? '管理员' : '普通用户';
         var expiryTxt = u.role === 'admin' ? '长期有效' : (u.expiry ? (st.text === '正常' || st.text === '已停用' ? '到期 ' + u.expiry : st.text + ' · ' + u.expiry) : st.text);
        $('alasUserDetailMeta').textContent = roleTxt + ' · ' + expiryTxt + ' · ' + rels.length + ' 个配置';
        $('alasAdminNote').hidden = u.role !== 'admin';
        $('alasAddRelBtn').hidden = u.role === 'admin';
        $('alasUserRulesBtn').hidden = activeMode !== 'redawn' || u.role !== 'user';
        var showExpiryNotice = u.role !== 'admin' && u.status === 'expired' && rels.length > 0;
        $('alasExpiredNote').hidden = !showExpiryNotice;
        $('alasExpiredNoteText').textContent = showExpiryNotice ? tr(activeMode === 'redawn' ? '账户已到期，原生实例不会自动停止，请检查运行状态。' : '账户已到期，请检查已关联的 ALAS 配置运行状态') : '';
        var conflictIds = computeStats().conflictsList.map(function (c) { return c.id; });
        var hasConflict = false, conflictCfgName = '';
        for (var i = 0; i < rels.length; i++) {
          if (conflictIds.indexOf(rels[i].cfgId) >= 0) {
            hasConflict = true;
            var c0 = cfgById(rels[i].cfgId);
            conflictCfgName = c0 ? c0.name : '';
            break;
          }
        }
        $('alasUserAlert').hidden = !hasConflict;
        if (hasConflict) {
          $('alasUserAlertText').textContent = '「' + conflictCfgName + '」存在历史归属冲突';
        }
        renderRelList();
        refreshIcons();
      }
       function renderConfigs() {
         var list = $('alasCfgList');
        var out = '', i;
        var q = cfgQuery.toLowerCase();
        if (syncState === 'loading') {
          var sk = '';
          for (i = 0; i < 3; i++) {
            sk += '<div class="alas-list-empty" style="padding:18px 12px"><span class="alas-skeleton alas-skeleton-line" style="display:inline-block;width:70%"></span></div>';
          }
          list.innerHTML = sk;
          return;
        }
         if (syncState === 'error') {
           list.innerHTML = '<div class="alas-error-bar">' + icon('alert-triangle') + '<span>' + esc(dataErrorText || '配置目录同步失败，请重试') + '</span><button class="row-btn" type="button" id="alasCfgRetryBtn">' + icon('rotate-cw') + '<span>重试</span></button></div>';
          refreshIcons();
          var rb = $('alasCfgRetryBtn');
          if (rb) { rb.onclick = function () { if (!guardService('alas.overview')) { return; } runSync(); }; }
          return;
        }
        if (syncState === 'empty') {
          var needsSetup = serviceKnown && !serviceEnabled;
          if (needsSetup || connChipState().cls !== 'online') {
            list.innerHTML = '<div class="alas-sync-state">' + icon('plug') + '<div>' + esc(tr(needsSetup ? 'ALAS 服务未启用' : 'ALAS 服务未连接'))
              + '</div><button type="button" class="btn-ghost" id="alas-empty-connect">' + esc(tr('连接设置')) + '</button></div>';
            $('alas-empty-connect').onclick = function () { $('alasConnBtn').click(); };
          } else if (activeMode === 'redawn' && tokenConfigured) {
            list.innerHTML = '<div class="alas-sync-state">' + icon('folder-open') + '<div>' + esc(tr('连接已验证')) + '</div><small>' + esc(tr('暂无实例，点击右上角“新建实例”开始。')) + '</small></div>';
          } else {
            list.innerHTML = '<div class="alas-sync-state">' + icon('folder-open') + '<div>暂无 ALAS 配置</div><small>点击右上角刷新目录重试</small></div>';
          }
          refreshIcons();
          return;
        }
        var shown = 0;
        for (i = 0; i < CONFIGS.length; i++) {
          var cfg = CONFIGS[i];
          if (q && cfg.name.toLowerCase().indexOf(q) === -1) { continue; }
          shown++;
          var rels = cfgRels(cfg.id);
          var sel = selectedCfgId === cfg.id ? ' active' : '';
          var ownerTxt = rels.length ? (rels.length > 1 ? '多人共享' : (userById(rels[0].userId) ? userById(rels[0].userId).name : '—')) : '未分配';
          var devTxt = devById(cfg.device) ? devById(cfg.device).name : '设备未绑定';
          var runCls = cfg.runtime === 'running' ? 'ok' : (cfg.runtime === 'error' || cfg.runtime === 'unreachable' ? 'warn' : (cfg.runtime === 'unknown' ? 'unknown' : ''));
          var runTxt = runtimeText(cfg.runtime);
          var linkedOnly = !cfg.inRuntime && rels.length > 0;
          out += '<button class="alas-list-button' + sel + '" type="button" aria-pressed="' + (selectedCfgId === cfg.id) + '" aria-controls="alasCfgDetail" data-cid="' + esc(cfg.id) + '">'
            + '<span class="alas-list-main"><strong><span data-i18n-skip>' + esc(cfg.name) + '</span>' + (linkedOnly ? ' <small style="color:var(--admin-faint);font-weight:400">· 仅关联记录</small>' : '') + '</strong>'
            + '<span>' + esc(ownerTxt + ' · ' + devTxt) + '</span></span>'
            + '<span class="chip ' + runCls + '">' + runTxt + '</span>'
            + '</button>';
        }
        if (!shown) {
           out = '<div class="alas-list-empty">' + icon('search-x') + '<div>' + (CONFIGS.length ? '没有匹配的配置' : '暂无配置数据') + '</div></div>';
        }
        list.innerHTML = out;
        refreshIcons();
      }
      function stopReasonText(cfg) {
        if (!cfg.stopReason) { return ''; }
        if (cfg.stopReason === 'expired') { return activeMode === 'redawn' ? '账户已到期' : '停止原因：账户到期，ALAS 自动停止'; }
        if (cfg.stopReason === 'permission') { return '停止原因：权限不足'; }
        if (cfg.stopReason === 'device') { return '停止原因：绑定设备失效'; }
        return String(cfg.stopReason);
      }
       function renderCfgDetail() {
         var native = activeMode === 'redawn';
         $('alasCfgNote').textContent = tr(native ? '手动停止由 ALAS 收尾。巡检仅报告异常，账户到期不会自动停止实例。' : '配置内容由 ALAS 页面管理');
         $('alasCfgAssignBtn').hidden = true;
         $('alasCopyBtn').hidden = true;
         if (!selectedCfgId || !cfgById(selectedCfgId)) { $('alasCfgDetailName').textContent = tr('请选择配置'); $('alasCfgDetailChips').innerHTML = ''; ['alasCfgOwner','alasCfgDevice','alasCfgDefault','alasCfgRun','alasCfgEdit','alasCfgError','alasCfgRunTask'].forEach(function (id) { $(id).textContent = '—'; }); $('alasCfgOpenAlas').href = '#'; $('alasCfgPrimaryBtn').disabled = true; return; }
        var cfg = cfgById(selectedCfgId);
        $('alasCfgDetailName').textContent = cfg.name;
        var rels = cfgRels(cfg.id);
        var dev = devById(cfg.device);
        function permissionSummary(key, yes, no) {
          if (!rels.length) return '未设置';
          var count = rels.filter(function (r) { return r[key]; }).length;
          return count === rels.length ? yes : (count ? count + ' / ' + rels.length : no);
        }
        $('alasCfgOwner').textContent = rels.map(function (r) {
          var user = userById(r.userId);
          return user ? user.name : r.userId;
        }).join('、') || '未分配';
        $('alasCfgDevice').textContent = dev ? dev.name : '未绑定';
        $('alasCfgDefault').textContent = permissionSummary('def', '是', '否');
        $('alasCfgRun').textContent = permissionSummary('run', '允许', '不允许');
        $('alasCfgEdit').textContent = permissionSummary('edit', '允许', '不允许');
        var errText = stopReasonText(cfg);
        var errEl = $('alasCfgError');
        errEl.textContent = errText || '无错误';
        errEl.classList.toggle('err', !!errText);
        /* 头部 chips：运行状态 + Runtime 状态 */
        var runCls = cfg.runtime === 'running' ? 'ok' : (cfg.runtime === 'error' ? 'warn' : (cfg.runtime === 'unknown' ? 'unknown' : ''));
        var runTxt = runtimeText(cfg.runtime);
        $('alasCfgDetailChips').innerHTML =
          '<span class="chip ' + runCls + '">' + runTxt + '</span>'
          + '<span class="chip ' + (cfg.inRuntime ? 'info' : 'cyan') + '">' + (cfg.inRuntime ? (activeMode === 'redawn' ? '原生实例' : '已进入 Runtime') : '仅关联记录') + '</span>'
          + (rels.length > 1 ? '<span class="chip info">多人共享</span>' : '');
         $('alasCfgRunTask').textContent = cfg.task || '—';
        var assignBtn = $('alasCfgAssignBtn');
        if (assignBtn) { assignBtn.hidden = !cfg.inRuntime; }
        $('alasCopyBtn').hidden = !native || !cfg.inRuntime;
        $('alasCopyBtn').disabled = $('alasCreateBtn').disabled;
        setExternalLink($('alasCfgOpenAlas'), safeExternalUrl(cfg.openUrl) || alasExternalUrl);
        var btn = $('alasCfgPrimaryBtn');
        btn.disabled = !serviceEnabled || !window.ScrcpyGateApi.isConfigured('alas.config.action') ||
          (native && (!cfg.inRuntime || ['running', 'stopped', 'idle', 'error'].indexOf(cfg.runtime) < 0));
        if (cfg.runtime === 'running') {
          btn.className = 'btn-primary danger';
          btn.innerHTML = icon('square') + '<span>停止配置</span>';
        } else if (cfg.runtime === 'error' && !native) {
          btn.className = 'btn-primary danger';
          btn.innerHTML = icon('rotate-cw') + '<span>重启异常配置</span>';
        } else {
          btn.className = 'btn-primary';
          btn.innerHTML = icon('play') + '<span>启动配置</span>';
        }
        btn.removeAttribute('data-alas-orig');
        refreshIcons();
      }
      function renderAll() {
        renderStats();
        renderUsers();
        renderUserDetail();
        renderConfigs();
        renderCfgDetail();
        if (currentView === 'features') renderFeatureView();
      }
      /* ===== 视图切换 ===== */
      function switchView(v) {
        currentView = v;
        var tabs = document.querySelectorAll('.alas-tab');
        for (var i = 0; i < tabs.length; i++) {
          var on = tabs[i].getAttribute('data-view') === v;
          tabs[i].classList.toggle('active', on);
          tabs[i].setAttribute('aria-selected', on ? 'true' : 'false');
        }
        $('alasViewUsers').hidden = v !== 'users';
        $('alasViewConfigs').hidden = v !== 'configs';
        var featuresView = $('alasViewFeatures');
        if (featuresView) { featuresView.hidden = v !== 'features'; }
        if (v === 'users') { renderUsers(); renderUserDetail(); }
        if (v === 'configs') { renderConfigs(); if (selectedCfgId) { renderCfgDetail(); } }
        if (v === 'features') renderFeatureView();
      }
       /* ===== ReDawn 任务可见性 =====
          目录和草稿独立于 overview。心跳只更新可选账户，不重建表单或替换 revision。 */
       var rulesEditor = { username: '', revision: '', groups: [], busy: false, dirty: false, error: '', conflict: false };
       function renderFeatureView() {
         if (activeMode === 'gyre') { loadFeatures(); renderFeatures(); loadVisibility(); return; }
         var e = rulesEditor, scope = $('alasRulesScope');
         var options = '<option value="">' + esc(tr('全局默认')) + '</option>';
         USERS.forEach(function (u) {
           if (u.role === 'user') options += '<option value="' + esc(u.username) + '">' + esc(u.username) + '</option>';
         });
         if (e.username && !rulesUserAvailable()) {
           options += '<option value="' + esc(e.username) + '" disabled>' + esc(e.username) + '</option>';
         }
         if (scope.innerHTML !== options) scope.innerHTML = options;
         scope.value = e.username;
         if (!e.revision && !e.busy && !e.error && rulesConnected() && rulesUserAvailable()) requestRules(false);
         else updateRulesControls();
       }
       function rulesConnected() {
         return activeMode === 'redawn' && dataState === 'ready' && serviceEnabled && tokenConfigured;
       }
       function rulesUserAvailable() {
         return !rulesEditor.username || USERS.some(function (u) { return u.role === 'user' && u.username === rulesEditor.username; });
       }
       function updateRulesControls() {
         var e = rulesEditor, ready = rulesConnected() && rulesUserAvailable(), editable = !e.busy && !!e.revision;
         var blocked = dataState === 'loading' ? '正在加载…' : (!rulesConnected() ? '请先启用并验证 ReDawnUI 连接' : '该账户已不是普通用户，请切换适用范围。');
         $('alasRulesScope').disabled = e.busy || dataState !== 'ready';
         $('alasUserRulesBtn').disabled = e.busy;
         $('alasRulesRefresh').disabled = e.busy || !ready;
         $('alasRulesSearch').disabled = $('alasRulesExpand').disabled = $('alasRulesCollapse').disabled = !editable;
         $('alasRulesSave').disabled = !editable || !ready || !e.dirty || e.conflict;
         $('alasRulesCancel').disabled = !editable || !e.dirty;
         $('alasRulesReset').disabled = !editable || !ready || !e.groups.some(function (g) { return g.items.some(function (t) { return t.draft !== null; }); });
         $('alasRulesList').toggleAttribute('inert', e.busy || !ready);
         $('alasRulesList').setAttribute('aria-busy', String(e.busy));
         $('alasRulesHint').textContent = tr(e.username ? '跟随：使用全局设置。显示或隐藏只对当前用户生效。' : '默认：使用系统预设。用户单独设置的任务不受全局更改影响。');
         var message = e.revision ? (e.busy ? '保存中…' : (!ready ? blocked : e.error || (e.dirty ? '有未保存的更改' : '无未保存变更'))) : '';
         $('alasRulesStatus').textContent = tr(message);
         $('alasRulesStatus').classList.toggle('is-warning', e.dirty || !ready || !!e.error);
         if (!e.revision) {
           $('alasRulesCount').textContent = '';
           $('alasRulesEmpty').hidden = false;
           $('alasRulesEmpty').textContent = tr(e.busy ? '正在加载…' : (!ready ? blocked : e.error || '暂无任务'));
         }
       }
       function requestRules(save) {
         var e = rulesEditor;
         if (e.busy || !rulesConnected() || !rulesUserAvailable()) return;
         var username = e.username, request;
         if (save) {
           if (!e.revision || !e.dirty || e.conflict) return;
           // 仅发送本层明确设置的布尔值，不能把继承所得的 enabled 写回去。
           var rules = Object.create(null);
           e.groups.forEach(function (g) {
             g.items.forEach(function (item) { if (item.draft !== null) rules[item.id] = item.draft; });
           });
           request = window.ScrcpyGateApi.configured('alas.redawnVisibility.update', { body: { username: username, revision: e.revision, rules: rules } });
         } else {
           request = window.ScrcpyGateApi.configured('alas.redawnVisibility', { query: { username: username } });
         }
         e.busy = true;
         e.error = '';
         updateRulesControls();
         request.then(function (payload) {
           var d = unwrapData(payload);
           if (d.mode !== 'redawn' || d.username !== username || typeof d.revision !== 'string' || !d.revision || !Array.isArray(d.groups)) throw new Error(tr('任务目录无效，请刷新后重试。'));
           d.groups.forEach(function (g) {
             g.items.forEach(function (item) {
               if (!item.id || (item.override !== null && typeof item.override !== 'boolean')) throw new Error(tr('任务目录无效，请刷新后重试。'));
               item.draft = item.override;
             });
           });
           e.groups = d.groups;
           e.revision = d.revision;
           e.conflict = false;
           buildRulesList();
           if (save) toast('任务可见性已保存', 'success');
         }).catch(function (error) {
           var status = error.detail && error.detail.status;
           e.conflict = save && status === 409;
           if (status === 409) e.error = '可见性或连接已更改，请刷新后重试。';
           else if (status === 502) e.error = '无法读取 ReDawnUI 任务目录，请检查连接和版本';
           else if (status === 503) e.error = '任务可见性暂不可用，请检查连接后重试。';
           else e.error = apiError(error);
           if (save) toast(e.error, 'error');
         }).finally(function () {
           e.busy = false;
           updateRulesControls();
         });
       }
       function openRules(username, refresh) {
         var e = rulesEditor;
         if (e.busy || activeMode !== 'redawn') return;
         if (!refresh && username === e.username) { switchView('features'); return; }
         function reload() {
           if (username !== e.username) $('alasRulesSearch').value = '';
           e.username = username;
           e.groups = [];
           e.revision = e.error = '';
           e.dirty = e.conflict = false;
           $('alasRulesList').textContent = '';
           switchView('features');
         }
         if (!e.dirty) { reload(); return; }
         confirmModal({ title: '放弃未保存的更改？', body: '继续将丢弃当前范围内未保存的任务可见性更改。', okText: '放弃更改', danger: true,
           onConfirm: function (close) { close(); reload(); } });
       }
       function buildRulesList() {
         var list = $('alasRulesList'), open = new Set();
         list.querySelectorAll('details[open]').forEach(function (el) { open.add(el.dataset.group); });
         // 原生目录提供中文名称和稳定的英文 ID。英文界面优先显示 ID，保留名称以便对照和搜索。
         var english = document.documentElement.lang === 'en-US';
         var inherit = tr(rulesEditor.username ? '跟随' : '默认');
         var opts = '<option value="">' + esc(inherit) + '</option><option value="true">' + esc(tr('显示')) + '</option><option value="false">' + esc(tr('隐藏')) + '</option>';
         list.innerHTML = rulesEditor.groups.map(function (g, i) {
           var rows = g.items.map(function (item, j) {
             var id = 'alasRule-' + i + '-' + j;
             var name = english ? item.id : item.label || item.id, alias = english ? item.label : item.id;
             return '<div class="alas-feature-item" data-task="' + esc(item.id) + '">' +
               '<label class="alas-feature-label" for="' + id + '">' + esc(name) +
               (alias && alias !== name ? '<small>' + esc(alias) + '</small>' : '') + '</label>' +
               '<span class="alas-feature-state" id="' + id + '-state"></span>' +
               '<select class="alas-input alas-select" id="' + id + '" aria-describedby="' + id + '-state">' + opts + '</select></div>';
           }).join('');
           var groupLabel = g.id === '_extra' ? tr('其他任务') : (english ? g.id : g.label || g.id);
           return '<details class="alas-feature-group" data-group="' + esc(g.id) + '"' + (open.has(g.id) || (!i && !list.children.length) ? ' open' : '') + '>' +
             '<summary class="alas-feature-group-head"><i class="alas-feature-caret" data-lucide="chevron-right" aria-hidden="true"></i>' +
             '<span class="alas-feature-group-label">' + esc(groupLabel) + '</span><span class="alas-feature-group-count"></span></summary>' +
             '<div class="alas-feature-items"><div class="alas-rules-actions alas-rules-bulk"><span></span>' +
             '<button type="button" class="text-link" data-bulk="true">' + esc(tr('全部显示')) + '</button>' +
             '<button type="button" class="text-link" data-bulk="false">' + esc(tr('全部隐藏')) + '</button>' +
             '<button type="button" class="text-link" data-bulk="">' + esc(tr('恢复默认')) + '</button></div>' + rows + '</div></details>';
         }).join('');
         rulesEditor.groups.forEach(function (g, i) {
           g.el = list.children[i];
           var rows = g.el.querySelectorAll('.alas-feature-item');
           g.items.forEach(function (item, j) { item.el = rows[j]; });
         });
         syncRulesList(true);
         refreshIcons();
       }
       function syncRulesList(filterChanged) {
         var e = rulesEditor, query = $('alasRulesSearch').value.trim().toLowerCase();
         var visible = 0, total = 0, matches = 0;
         e.dirty = false;
         function matchesQuery(entry) { return (entry.id + ' ' + entry.label).toLowerCase().includes(query); }
         e.groups.forEach(function (g) {
           var matchGroup = matchesQuery(g) || g.el.querySelector('.alas-feature-group-label').textContent.toLowerCase().includes(query), on = 0, count = 0;
           g.items.forEach(function (item) {
             var row = item.el, inherited = e.username ? item.global_visible : item.default_visible;
             var enabled = item.draft === item.override ? item.enabled : (item.draft === null ? inherited : item.draft);
             row.hidden = !matchGroup && !matchesQuery(item);
             row.querySelector('select').value = item.draft === null ? '' : String(item.draft);
             row.dataset.state = enabled ? 'visible' : 'hidden';
             row.querySelector('.alas-feature-state').textContent = tr(enabled ? '可见' : '已隐藏');
             row.classList.toggle('is-changed', item.draft !== item.override);
             if (item.draft !== item.override) e.dirty = true;
             if (enabled) visible++;
             total++;
             if (!row.hidden) { count++; if (enabled) on++; }
           });
           matches += count;
           g.el.hidden = !count;
           if (filterChanged && query && count) g.el.open = true;
           g.el.dataset.state = !on ? 'none' : (on === count ? 'all' : 'partial');
           g.el.querySelector('.alas-feature-group-count').textContent = tr('可见') + ' ' + on + ' / ' + count;
           g.el.querySelector('.alas-rules-bulk span').textContent = tr(query ? '仅匹配项' : '本组任务');
         });
         $('alasRulesCount').textContent = tr('可见') + ' ' + visible + ' / ' + total;
         $('alasRulesEmpty').hidden = !!matches;
         $('alasRulesEmpty').textContent = tr(query ? '没有匹配的任务' : '暂无任务');
         updateRulesControls();
       }
       function changeRules(value, target) {
         var e = rulesEditor;
         if (e.busy || !e.revision) return;
         e.groups.forEach(function (g) {
           g.items.forEach(function (item) {
             if (target === item.el || (target === g.el && !item.el.hidden)) item.draft = value === '' ? null : value === 'true';
             if (target === 'reset') item.draft = null;
             if (target === 'cancel') item.draft = item.override;
           });
         });
         if (!e.conflict) e.error = '';
         syncRulesList(false);
       }

       /* ===== Gyre 隐藏范围（只读） ===== */
      function syncFeatureGroup(groupEl) {
        if (!groupEl) { return; }
        var items = groupEl.querySelectorAll('[data-feature-state]');
        var on = 0;
        for (var i = 0; i < items.length; i++) {
          if (items[i].getAttribute('data-visible') === 'true') { on++; }
        }
        var count = groupEl.querySelector('[data-feature-group-count]');
        if (count) { count.textContent = on + ' / ' + items.length; }
        groupEl.setAttribute('data-state', on === 0 ? 'none' : (on === items.length ? 'all' : 'partial'));
      }
      function syncFeatureGroups() {
        var groups = document.querySelectorAll('#alasFeatureList [data-feature-group]');
        for (var i = 0; i < groups.length; i++) { syncFeatureGroup(groups[i]); }
        var total = 0; var on = 0;
        var all = document.querySelectorAll('#alasFeatureList [data-feature-state]');
        for (var j = 0; j < all.length; j++) {
          total++;
          if (all[j].getAttribute('data-visible') === 'true') { on++; }
        }
        var count = $('alasFeatureCount');
        if (count) { count.textContent = on + ' / ' + total + ' ' + tr('项对普通用户可见'); }
        var badge = $('alasTabFeaturesBadge');
        if (badge) { badge.textContent = String(total ? total - on : 0); }
      }
      function renderFeatures() {
        var list = $('alasFeatureList');
        if (!list) { return; }
        if (!FEATURE_GROUPS.length) {
          list.innerHTML = '<div class="alas-empty-hint"><i data-lucide="toggle-left"></i><span>' + esc(tr('开关目录为空')) + '</span></div>';
        } else {
          var html = '';
          for (var i = 0; i < FEATURE_GROUPS.length; i++) {
            var group = FEATURE_GROUPS[i];
            var items = group.items || [];
            var on = 0;
            var itemHtml = '';
            for (var j = 0; j < items.length; j++) {
              var item = items[j];
              if (item.enabled) { on++; }
              var sharedHint = tr('与其它分组同名；按任务标记可精确区分，文字回退时会一起隐藏');
              itemHtml += '<div class="alas-feature-item" data-feature-id="' + esc(item.id || '') + '" data-state="' + (item.enabled ? 'visible' : 'hidden') + '">' +
                '<span class="alas-feature-label" data-i18n-skip>' + esc(item.label || '') +
                (item.shared ? '<i class="alas-feature-shared" data-lucide="info" title="' + esc(sharedHint) + '" aria-label="' + esc(sharedHint) + '"></i>' : '') +
                '</span>' +
                '<span class="alas-feature-state" data-feature-state data-visible="' + (item.enabled ? 'true' : 'false') + '">' + esc(item.enabled ? tr('可见') : tr('已隐藏')) + '</span>' +
                '</div>';
            }
            var state = on === 0 ? 'none' : (on === items.length ? 'all' : 'partial');
            // 默认全部收起：9 组 68 项一眼看不完；计数胶囊显示「可见 / 总数」。
            html += '<details class="alas-feature-group" data-feature-group data-state="' + state + '">' +
              '<summary class="alas-feature-group-head">' +
                '<i data-lucide="chevron-right" class="alas-feature-caret" aria-hidden="true"></i>' +
                '<span class="alas-feature-group-label" data-i18n-skip>' + esc(group.label || '') + '</span>' +
                '<span class="alas-feature-group-count" data-feature-group-count>' + on + ' / ' + items.length + '</span>' +
              '</summary>' +
              '<div class="alas-feature-items">' + itemHtml + '</div>' +
            '</details>';
          }
          list.innerHTML = html;
        }
        syncFeatureGroups();
        refreshIcons();
      }
      function loadFeatures() {
        if (featuresLoaded || !window.ScrcpyGateApi.isConfigured('alas.features')) { return; }
        featuresLoaded = true;
        window.ScrcpyGateApi.configured('alas.features').then(function (payload) {
          applyFeatures(payload);
        }).catch(function (error) {
          featuresLoaded = false;
          toast(apiError(error), 'error');
        });
      }
      function applyFeatures(payload) {
        var d = unwrapData(payload) || {};
        FEATURE_GROUPS = (d.groups || []).map(function (group) {
          return {
            id: group.id || '',
            label: group.label || '',
            partial: group.partial === true,
            items: (group.items || []).map(function (item) {
              return { id: item.id || '', label: item.label || '', shared: item.shared === true, enabled: item.enabled !== false };
            })
          };
        });
        renderFeatures();
      }
      /* ===== 管理员工具与后台页（写死的隐藏清单，只读展示） ===== */
      var visibilityLoaded = false;
      var visibilityCatalog = null;
      var visibilityRules = null;
      /* 与后端 alas_visibility._compact 一致：只留字母/数字（含中文），转小写。 */
      function visibilityCompact(value) {
        return String(value == null ? '' : value).replace(/[^\p{L}\p{N}]/gu, '').toLowerCase();
      }
      function visibilityEntryTokens(entry, key) {
        return ((entry.tokens || {})[key] || []).map(visibilityCompact);
      }
      function visibilityEntryState(entry) {
        var total = 0;
        var on = 0;
        RULE_ORDER.forEach(function (key) {
          var tokens = visibilityEntryTokens(entry, key);
          if (!tokens.length) { return; }
          var current = ((visibilityRules || {})[key] || []).map(visibilityCompact);
          total += tokens.length;
          tokens.forEach(function (token) { if (current.indexOf(token) >= 0) { on += 1; } });
        });
        if (!total) { return 'none'; }
        if (on === total) { return 'all'; }
        return on === 0 ? 'none' : 'partial';
      }
      function renderVisibility(snapshot) {
        if (!snapshot) { return; }
        visibilityCatalog = { groups: snapshot.entry_groups || [], entries: snapshot.entries || [] };
        visibilityRules = snapshot.rules || {};
        renderVisibilityEntries();
      }
      function renderVisibilityEntries() {
        var host = $('alasVisibilityEntries');
        if (!host || !visibilityCatalog) { return; }
        var groups = visibilityCatalog.groups || [];
        var entries = visibilityCatalog.entries || [];
        if (!entries.length) { host.innerHTML = ''; return; }
        var html = '';
        groups.forEach(function (group) {
          var members = entries.filter(function (entry) { return entry.group === group.id; });
          if (!members.length) { return; }
          html += '<div class="alas-visibility-group" data-visibility-group="' + esc(group.id) + '">' +
            '<div class="alas-visibility-group-head"><b>' + esc(tr(group.label)) + '</b>' +
            '<small>' + esc(tr(group.hint)) + '</small>' +
            '<span class="alas-visibility-group-count" data-visibility-group-count></span></div>';
          members.forEach(function (entry) {
            html += '<div class="alas-visibility-entry" data-visibility-entry="' + esc(entry.id) + '">' +
              '<span class="alas-visibility-entry-copy"><b>' + esc(tr(entry.label)) + '</b>' +
              '<small>' + esc(tr(entry.hint)) + '</small></span>' +
              '<span class="alas-feature-state" data-visibility-state></span>' +
              '</div>';
          });
          html += '</div>';
        });
        host.innerHTML = html;
        syncVisibilityEntryStates();
      }
      function syncVisibilityEntryStates() {
        var host = $('alasVisibilityEntries');
        if (!host || !visibilityCatalog) { return; }
        var entries = visibilityCatalog.entries || [];
        entries.forEach(function (entry) {
          var row = host.querySelector('[data-visibility-entry="' + entry.id + '"]');
          if (!row) { return; }
          var state = visibilityEntryState(entry);
          var chip = row.querySelector('[data-visibility-state]');
          if (chip) { chip.textContent = state === 'none' ? tr('可见') : tr('受限'); }
          row.setAttribute('data-state', state);
        });
        (visibilityCatalog.groups || []).forEach(function (group) {
          var card = host.querySelector('[data-visibility-group="' + group.id + '"]');
          if (!card) { return; }
          var members = entries.filter(function (entry) { return entry.group === group.id; });
          var restricted = members.filter(function (entry) { return visibilityEntryState(entry) !== 'none'; }).length;
          var count = card.querySelector('[data-visibility-group-count]');
          if (count) { count.textContent = restricted + ' / ' + members.length; }
          card.setAttribute('data-state', restricted === 0 ? 'none' : (restricted === members.length ? 'all' : 'partial'));
        });
      }
      function loadVisibility() {
        if (visibilityLoaded || !window.ScrcpyGateApi.isConfigured('alas.visibility')) { return; }
        visibilityLoaded = true;
        window.ScrcpyGateApi.configured('alas.visibility').then(function (payload) {
          renderVisibility(unwrapData(payload) || null);
        }).catch(function (error) {
          visibilityLoaded = false;
          toast(apiError(error), 'error');
        });
      }

      /* ===== 关联抽屉 ===== */
      function fillSelect(sel, opts, val) {
        var html = '';
        for (var i = 0; i < opts.length; i++) {
          html += '<option value="' + esc(opts[i].value) + '"' + (opts[i].value === val ? ' selected' : '') + '>' + esc(opts[i].label) + '</option>';
        }
        sel.innerHTML = html;
      }
      function userHasDeviceView(userId, deviceId) {
        var user = userById(userId);
        if (!user || !deviceId) return false;
        if (user.role === 'admin' || user.deviceIds === null) return true;
        return (user.deviceIds || []).indexOf(String(deviceId)) >= 0;
      }
      function sharedDeviceConflict(configId, userId, deviceId) {
        return !!deviceId && cfgRels(configId).some(function (r) {
          return r.userId !== userId && r.device && String(r.device) !== String(deviceId);
        });
      }
      function syncLinkForm() {
        var userId = $('alasLinkUser').value;
        var deviceId = $('alasLinkDevice').value;
        var configId = $('alasLinkConfig').value;
        var user = userById(userId);
        var device = devById(deviceId);
        var config = cfgById(configId);
        var complete = !!(user && device && config);
        $('alasLinkSummary').hidden = !complete;
        if (complete) {
          $('alasLinkSummaryText').textContent = user.name + ' 将通过 ' + device.name + ' 使用 ' + config.name;
        }
        var needsView = !!(user && device) && !userHasDeviceView(userId, deviceId);
        var grantContext = userId + ':' + deviceId;
        if (grantContext !== linkGrantContext) {
          $('alasLinkGrantView').checked = needsView;
          linkGrantContext = grantContext;
        }
        $('alasLinkViewNotice').hidden = !needsView;
        if (needsView) $('alasLinkViewText').textContent = user.name + ' 尚不能观看 ' + device.name + '，建议随关联一并授予。';
        var sharedConflict = config && sharedDeviceConflict(config.id, userId, deviceId);
        var deviceConflict = !!(config && config.device && String(config.device) !== String(deviceId));
        $('alasLinkDeviceWarn').hidden = !sharedConflict && !deviceConflict;
        if (sharedConflict) {
          $('alasLinkDeviceWarnText').textContent = tr('共享配置必须关联同一台设备');
        } else if (deviceConflict) {
          var occupied = devById(String(config.device));
          $('alasLinkDeviceWarnText').textContent = '该配置当前绑定到 ' + (occupied ? occupied.name : String(config.device)) + '。保存时不会静默覆盖。';
        }
        var permissions = [];
        $('alasLinkEdit').checked = $('alasLinkRun').checked;
        if ($('alasLinkRun').checked) permissions.push('运行与编辑');
        if ($('alasLinkDefault').checked) permissions.push('默认配置');
        $('alasLinkPermissionSummary').textContent = permissions.length ? permissions.join(' · ') : '无操作权限';
        $('alasLinkSaveBtn').disabled = !complete || !!sharedConflict;
      }
       function openLinkDrawer(mode, relId, presetUser, presetCfg) {
        linkMode = mode;
        linkRelId = relId;
        linkPresetUser = presetUser || null;
        linkPresetCfg = presetCfg || null;
        $('alasLinkTitle').textContent = mode === 'edit' ? '编辑关联' : '新增关联';
        $('alasLinkSubtitle').textContent = mode === 'edit' ? '调整设备和访问权限' : '为用户连接设备与 ALAS 配置';
        $('alasLinkSaveBtn').querySelector('span').textContent = mode === 'edit' ? '保存更改' : '创建关联';
        var rel = null, u = null, cfg = null;
        if (mode === 'edit' && relId) { rel = RELS.filter(function (r) { return r.id === relId; })[0] || null; }
        if (rel) {
          u = userById(rel.userId);
          cfg = cfgById(rel.cfgId);
        } else if (presetUser) {
          u = userById(presetUser);
        } else if (presetCfg) {
          cfg = cfgById(presetCfg);
        }
        // 新建只允许普通用户；编辑时把该关联自己的用户也放进来 —— 自动绑定给管理员落下的
        // 关联行同样要能改设备（否则下拉框里没有管理员，保存会报「请选择关联用户」）。
        var userOpts = [{ value: '', label: '选择用户' }].concat(USERS.filter(function (item) {
          return item.role !== 'admin' || (mode === 'edit' && rel && item.id === rel.userId);
        }).map(function (item) { return { value: item.id, label: item.name }; }));
        var devOpts = [{ value: '', label: '选择设备' }].concat(DEVICES.map(function (item) { return { value: item.id, label: item.name + (item.online === true ? '' : '（' + tr(item.connectionLabel || (item.online === false ? '离线' : '未检查')) + '）') }; }));
        var cfgOpts = [{ value: '', label: '选择配置' }].concat(CONFIGS.filter(function (item) { return item.inRuntime; }).map(function (item) { return { value: item.id, label: item.name + (item.task && item.task !== '—' ? ' · ' + item.task : '') }; }));
        fillSelect($('alasLinkUser'), userOpts, u ? u.id : '');
        fillSelect($('alasLinkDevice'), devOpts, (rel && rel.device) || (cfg && cfg.device) || '');
        var cfgVal = '';
        if (rel && cfg && cfg.inRuntime) { cfgVal = cfg.id; }
        else if (cfg && cfg.inRuntime) { cfgVal = cfg.id; }
        fillSelect($('alasLinkConfig'), cfgOpts, cfgVal);
        $('alasLinkRun').checked = rel ? (rel.run && rel.edit) : true;
        $('alasLinkEdit').checked = $('alasLinkRun').checked;
        $('alasLinkDefault').checked = rel ? rel.def : !!(u && userRels(u.id).length === 0);
        $('alasLinkGrantView').checked = false;
        linkGrantContext = '';
        $('alasLinkUser').disabled = mode === 'edit' || !!presetUser;
        $('alasLinkConfig').disabled = mode === 'edit';
        $('alasLinkAdvanced').open = mode === 'edit';
        syncLinkForm();
        openDrawer('alasLinkDrawer');
        refreshIcons();
        setTimeout(function () {
          var target = !$('alasLinkUser').disabled && !$('alasLinkUser').value ? $('alasLinkUser') : !$('alasLinkDevice').value ? $('alasLinkDevice') : $('alasLinkConfig');
          target.focus();
        }, 60);
      }
       function saveLinkRel(done) {
         var userId = $('alasLinkUser').value;
         var device = $('alasLinkDevice').value;
         var cfgSel = $('alasLinkConfig').value;
         if (!userId) { toast('请选择关联用户', 'error'); return false; }
         if (!device) { toast('请选择关联设备', 'error'); return false; }
         if (!cfgSel) { toast('请选择配置', 'error'); return false; }
         var cfg = cfgById(cfgSel);
         if (!cfg) { toast('请选择有效的配置', 'error'); return false; }
         var cfgId = cfg.id;
         if (sharedDeviceConflict(cfgId, userId, device)) {
           toast(tr('共享配置必须关联同一台设备'), 'error');
           return false;
         }
         var endpoint = linkMode === 'edit' ? 'alas.relations.update' : 'alas.relations.create';
         if (!guardService(endpoint)) { return false; }
         var fullAccess = $('alasLinkRun').checked;
         var body = { userId: userId, configId: cfgId, deviceId: device || null, canRun: fullAccess, canEdit: fullAccess, isDefault: $('alasLinkDefault').checked, grantView: $('alasLinkGrantView').checked };
         var options = { method: linkMode === 'edit' ? 'PATCH' : 'POST', body: body };
         if (linkMode === 'edit') { options.params = { id: linkRelId }; }
         function retryWithMove(loading, close) {
           var retryBody = {};
           Object.keys(body).forEach(function (key) { retryBody[key] = body[key]; });
           retryBody.confirmMove = true;
           var retryOptions = { method: options.method, body: retryBody };
           if (options.params) { retryOptions.params = options.params; }
           window.ScrcpyGateApi.configured(endpoint, retryOptions).then(function (result) {
             closeDrawer('alasLinkDrawer');
             return loadOverview(false).then(function () { return result; });
           }).then(function (result) {
             loading(false); close();
             var issue = result.push_setup && (result.push_setup.status === 'error' || result.push_setup.reason === 'manual_config_preserved');
             toast(issue ? '关联已移动，ALAS 推送未自动写入' : '配置关联已移动到新设备', issue ? 'info' : 'success');
             if (done) { done(); }
           }).catch(function (error) {
             loading(false);
             toast(apiError(error), 'error');
             if (done) { done(error); }
           });
         }
         window.ScrcpyGateApi.configured(endpoint, options).then(function (result) { closeDrawer('alasLinkDrawer'); return loadOverview(false).then(function () { return result; }); }).then(function (result) { var issue = result.push_setup && (result.push_setup.status === 'error' || result.push_setup.reason === 'manual_config_preserved'); toast(issue ? '关联已保存，ALAS 推送未自动写入' : '配置关联已保存', issue ? 'info' : 'success'); if (done) { done(); } }).catch(function (error) {
           var move = alasMoveConfirm(error);
           if (move) {
             confirmModal({
               title: '移动配置绑定',
               body: move.message || '该配置当前绑定到其他设备，保存会把它移动过来。',
               okText: '移动并保存',
               danger: true,
               onConfirm: function (close, loading) { loading(true); retryWithMove(loading, close); }
             });
             if (done) { done(error); }
             return;
           }
           toast(apiError(error), 'error');
           if (done) { done(error); }
         });
         return true;
       }
       function openInstanceDialog(source) {
         var session = window.ScrcpyGateSession && window.ScrcpyGateSession.current();
         if (!session || !(session.roleKey === 'admin' || session.role === '管理员' || session.isAdmin === true)) return;
         if (activeMode !== 'redawn' || !tokenConfigured || !guardService('alas.instances.create')) return;
         var form = document.createElement('form');
         form.className = 'alas-field';
         form.innerHTML = (source ? '<small>' + esc(tr('复制自：')) + '<b data-i18n-skip>' + esc(source) + '</b></small>' : '')
           + '<label for="alasInstanceName">' + esc(tr('新实例名称')) + '</label>'
           + '<input class="alas-input" id="alasInstanceName" autocomplete="off" required maxlength="64" aria-describedby="alasInstanceHint">'
           + '<small id="alasInstanceHint">' + esc(tr('可用字母、汉字、数字、下划线、短横线和内部空格，最长 64 个字符。')) + '</small>';
         var input = form.querySelector('input'), pending = false;
         form.onsubmit = function (e) { e.preventDefault(); $('alasConfirmOk').click(); };
         confirmModal({ title: source ? '复制实例' : '新建实例', bodyNode: form, okText: source ? '复制实例' : '新建实例', onConfirm: function (close, loading) {
           if (pending || activeMode !== 'redawn' || !input.reportValidity()) return;
           var name = input.value;
           if (name !== name.trim() || !/^[\p{L}\p{N}_ -]+$/u.test(name)) { toast('实例名称格式无效', 'error'); return; }
           if (name.startsWith('template') || /^(template|deploy|con|prn|aux|nul|(com|lpt)[1-9])$/i.test(name)) { toast('实例名称为保留名称，请换一个名称。', 'error'); return; }
           if (CONFIGS.some(function (c) { return c.inRuntime && c.name.toLowerCase() === name.toLowerCase(); })) { toast('实例名称已存在', 'error'); return; }
           var body = { name: name };
           if (source) body.source = source;
           pending = true; loading(true);
           window.ScrcpyGateApi.configured('alas.instances.create', { method: 'POST', body: body }).then(function (payload) {
             if (form.isConnected) { loading(false); close(); }
             toast(source ? '实例已复制' : '实例已创建', 'success');
             selectedCfgId = unwrapData(payload).config || name;
             cfgQuery = $('alasCfgSearch').value = '';
             return loadOverview(false);
           }).catch(function (error) {
             pending = false;
             if (form.isConnected) loading(false);
             toast(apiError(error), 'error');
           });
         } });
         input.focus();
       }
       function performConfigAction(action, successText) {
         if (!selectedCfgId || !guardService('alas.config.action')) { return; }
         var cfg = cfgById(selectedCfgId);
         var mode = activeMode;
         var message = '确定对配置「' + cfg.name + '」执行此操作？';
         if (mode === 'redawn' && action === 'stop') message += ' ' + tr('停止时 ALAS 会执行收尾操作，可能关闭模拟器。');
         confirmModal({ title: action === 'stop' ? '停止配置' : (action === 'restart' ? '重启异常配置' : '启动配置'), body: message, danger: action !== 'start', okText: action === 'stop' ? '停止' : (action === 'restart' ? '重启' : '启动'), onConfirm: function (close, loading) {
           if (mode !== activeMode) { close(); return; }
           loading(true);
           window.ScrcpyGateApi.configured('alas.config.action', { method: 'POST', params: { id: cfg.id }, body: { action: action, configId: cfg.id, deviceId: cfg.device || '' } }).then(function () { return loadOverview(false); }).then(function () { loading(false); close(); toast(successText, 'success'); }).catch(function (error) { loading(false); toast(apiError(error), 'error'); });
         } });
       }
       function runPrimaryCfg() {
         var cfg = cfgById(selectedCfgId);
         if (!cfg || $('alasCfgPrimaryBtn').disabled) return;
         if (activeMode === 'redawn') {
           var stopping = cfg.runtime === 'running';
           performConfigAction(stopping ? 'stop' : 'start', stopping ? '停止请求已提交，请等待 ALAS 收尾。' : '操作请求已提交');
           return;
         }
         performConfigAction(cfg.runtime === 'running' ? 'stop' : (cfg.runtime === 'error' ? 'restart' : 'start'), cfg.runtime === 'running' ? '配置已停止' : (cfg.runtime === 'error' ? '配置已重启' : '配置已启动'));
       }
       function deleteRelation(relId) {
         if (!guardService('alas.relations.delete')) { return; }
         window.ScrcpyGateApi.configured('alas.relations.delete', { method: 'DELETE', params: { id: relId }, body: { relationId: relId } }).then(function (result) { return loadOverview(false).then(function () { return result; }); }).then(function (result) {
           var cleanup = result && result.push_cleanup;
           var warning = cleanup && (cleanup.status === 'error' || cleanup.reason === 'manual_config_preserved');
           toast(warning ? '关联已删除；ALAS 推送配置需检查或停用后重试' : '关联已删除', warning ? 'info' : 'success');
         }).catch(function (error) { toast(apiError(error), 'error'); });
       }
       // Both forms keep per-mode URL drafts, but never cache draft credentials.
       function selectConnectionMode(fields, mode, initialUrls) {
         var url = $(fields.url), secret = $(fields.secret);
         if (initialUrls) fields.urls = Object.assign({}, initialUrls);
         else fields.urls[fields.current] = url.value;
         fields.current = $(fields.mode).value = mode;
         url.value = fields.urls[mode];
         secret.value = '';
         var native = mode === 'redawn';
         $(fields.hint).hidden = !native;
         $(fields.urlLabel).textContent = native ? 'WebUI URL' : 'Runtime URL';
         $(fields.secretLabel).textContent = native ? tr('WebUI 密码（可选）') : 'API Token';
         secret.maxLength = native ? 256 : 512;
         if (fields === setupFields) {
           secret.required = !native;
           $('setupSecretHint').hidden = !native;
           setupStep(native ? 'manual' : 'choose');
         } else {
           secret.placeholder = tr(native ? '留空仅沿用此地址已保存的密码。' : '留空仅沿用此地址已保存的 Token。');
           $('alasTokenClearBtn').textContent = tr(native ? '清除连接凭据' : '清除已保存 Token');
           $('alasTokenKeyWarningText').textContent = tr(native
             ? '保存 WebUI 密码需要先配置 ALAS_TOKEN_ENCRYPTION_KEY。'
             : '服务端未配置 ALAS Token 加密密钥，保存 Token 会被拒绝；请注入 ALAS_TOKEN_ENCRYPTION_KEY 或运行 python -m app.cli generate-alas-key');
           clearDraftCheck();
         }
       }
       function resetDrawerFields() {
         $('alasServiceEnabled').checked = serviceEnabled;
         $('alasWorkbenchVisible').checked = workbenchAlasVisible;
         selectConnectionMode(drawerFields, activeMode, savedUrls);
       }
       function clearDraftCheck() {
         checkSequence++;
         draftCheck = null;
         $('alasCompanionVersion').textContent = '';
         renderConnectionStatus();
       }
       function validateConnectionUrl(fields) {
         // Accept host:port before the browser validates the URL, including Enter in the wizard.
         var input = $(fields.url), address = input.value.trim();
         if (address && address.indexOf('://') < 0) input.value = 'http://' + address;
         return input.reportValidity();
       }
       function connectionBody(fields) {
         var body = { mode: $(fields.mode).value };
         var url = $(fields.url).value.trim(), secret = $(fields.secret).value;
         if (fields === setupFields) body.url = url;
         else body.runtimeUrl = url;
         if (body.mode === 'redawn') {
           if (secret) body.webui_password = secret;
         } else if (secret.trim()) body.token = secret.trim();
         return body;
       }
       var webuiMessages = {
         token_missing: '需要 WebUI 密码',
         token_invalid: 'WebUI 密码无效',
         token_error: '凭据解密失败',
         key_missing: '保存 WebUI 密码需要先配置 ALAS_TOKEN_ENCRYPTION_KEY。',
         invalid: '请检查 WebUI 地址、访问白名单和密码。',
         invalid_url: '请检查 WebUI 地址和访问白名单。',
         unprotected: '跨主机连接须在 WebUI 启用密码认证。',
         invalid_response: '未识别为 ALAS++ WebUI，请检查地址和版本。',
         http_error: 'WebUI 响应异常',
         timeout: '连接超时',
         unreachable: '当前环境无法连接此地址。桥接容器内的本机指容器自身。'
       };
       function checkConnection(done) {
         // 连接检查允许在服务未启用时执行(先探地址、再启用保存),只要求接口已配置。
         if (!window.ScrcpyGateApi.isConfigured('alas.connection.check')) { toast('接口尚未配置：alas.connection.check', 'error'); return; }
         if (!validateConnectionUrl(drawerFields)) return;
         var seq = ++checkSequence, body = connectionBody(drawerFields);
         var btn = $('alasCheckConnBtn'); setLoading(btn, true, '检查中…'); btn.disabled = true;
         window.ScrcpyGateApi.configured('alas.connection.check', { method: 'POST', body: body }).then(function (payload) {
           if (seq !== checkSequence) return;
           var d = unwrapData(payload);
           var version = d.runtimeVersion || '';
           var bundled = d.companionVersion || '';
           var hint = $('alasCompanionVersion');
           if (hint && body.mode === 'gyre') {
             var older = /^\d+\.\d+\.\d+$/.test(version) && bundled &&
               version.localeCompare(bundled, 'en', { numeric: true }) < 0;
             hint.textContent = version ? '远端 ' + version + (older ? ' · 可升级至 ' + bundled : '') : '';
           }
           // A successful probe does not save credentials or switch the active service.
           draftCheck = { state: d.state || (d.connected ? 'connected' : 'unreachable'), checkedAt: d.checkedAt || nowTime() };
           done(draftCheck.state, body.mode);
         }).catch(function (error) {
           if (seq !== checkSequence) return;
           draftCheck = { state: error.code === 'TIMEOUT' ? 'timeout' : 'unreachable', checkedAt: nowTime() };
           toast(apiError(error), 'error');
         }).finally(function () { setLoading(btn, false); renderStats(); });
       }
       function runSync(done) {
         if (!guardService('alas.overview')) { return; }
         var btn = $('alasSyncBtn'); setLoading(btn, true, '同步中…');
         loadOverview(false).then(function () { if (done) { done(syncState); } toast(CONFIGS.length ? '配置目录已同步' : '暂无 ALAS 配置', CONFIGS.length ? 'success' : 'info'); }).catch(function () { if (done) { done('error'); } }).finally(function () { setLoading(btn, false); renderAll(); });
       }
       function refreshAll() {
         var btn = $('alasRefreshAllBtn'); if (!window.ScrcpyGateApi.isConfigured('alas.overview')) { toast('接口尚未配置：alas.overview', 'error'); return; }
         setLoading(btn, true, '刷新中…'); loadOverview(true).finally(function () { setLoading(btn, false); renderAll(); });
       }
      /* ===== 事件绑定 ===== */
      var i;
      document.querySelectorAll('.alas-tab').forEach(function (tab) {
        tab.addEventListener('click', function () { switchView(tab.getAttribute('data-view')); });
      });
      $('alasConnBtn').addEventListener('click', function () { resetDrawerFields(); openDrawer('alasConnDrawer'); });
      $('alasMode').onchange = function () { selectConnectionMode(drawerFields, this.value); };
      $('setupMode').onchange = function () { selectConnectionMode(setupFields, this.value); };
      $('alasRuntimeUrl').oninput = $('alasTokenInput').oninput = clearDraftCheck;
      document.querySelectorAll('[data-close-drawer]').forEach(function (btn) {
        btn.addEventListener('click', function () { closeDrawer(btn.getAttribute('data-close-drawer')); });
      });
      document.querySelectorAll('.alas-drawer-mask').forEach(function (mask) {
        mask.addEventListener('click', function () {
          var drawerId = mask.id === 'alasConnMask' ? 'alasConnDrawer' : 'alasLinkDrawer';
          closeDrawer(drawerId);
        });
      });
      $('alasModalMask').addEventListener('click', closeModal);
      $('alasModalClose').addEventListener('click', closeModal);
      document.addEventListener('keydown', function (e) {
        if (setup && setup.open) return;
        if (e.key === 'Escape') {
          if (!$('alasConfirmModal').hidden) closeModal();
          else if ($('alasLinkDrawer').classList.contains('open')) closeDrawer('alasLinkDrawer');
          else if ($('alasConnDrawer').classList.contains('open')) closeDrawer('alasConnDrawer');
        }
        if (e.key === 'Tab' && $('alasConfirmModal').hidden) {
          var dialog = $('alasLinkDrawer').classList.contains('open') ? $('alasLinkDrawer') :
            ($('alasConnDrawer').classList.contains('open') ? $('alasConnDrawer') : null);
          if (!dialog) return;
          var nodes = Array.prototype.filter.call(dialog.querySelectorAll('button, input, select, textarea, [tabindex]'), function (node) {
            return !node.disabled && !node.hidden && node.tabIndex >= 0 && node.getClientRects().length;
          });
          if (!nodes.length) return;
          var first = nodes[0], last = nodes[nodes.length - 1];
          if (!dialog.contains(document.activeElement) || (e.shiftKey ? document.activeElement === first : document.activeElement === last)) {
            e.preventDefault();
            (e.shiftKey ? last : first).focus();
          }
        }
      });

      $('alasRefreshAllBtn').addEventListener('click', refreshAll);
       $('alasSyncBtn').addEventListener('click', function () {
         if (!guardService('alas.overview')) { return; }
         runSync();
       });

      // Apply both switches together with the selected URL and credentials on Save.
      $('alasCheckConnBtn').addEventListener('click', function () {
        checkConnection(function (st, mode) {
          if (st === 'connected') { toast('连接检查成功', 'success'); }
          else if (mode === 'redawn') { toast(webuiMessages[st] || 'WebUI 连接失败', 'error'); }
          else if (st === 'token-missing' || st === 'token_missing') { toast('Runtime 可达，但尚未配置 API Token', 'error'); }
          else if (st === 'token_invalid') { toast('Runtime 可达，但 Token 无效或已过期', 'error'); }
          else if (st === 'token_error') { toast('Token 解密失败，请检查加密密钥配置', 'error'); }
          else if (st === 'invalid_url') { toast('Runtime 地址无效，请检查后重试', 'error'); }
          else if (st === 'http_error') { toast('Runtime 可达，但接口响应异常', 'error'); }
          else { toast(st === 'timeout' ? '连接超时' : '服务不可达', 'error'); }
        });
      });
      $('alasSaveConnBtn').addEventListener('click', function () {
        saveConnectionSettings(true);
      });
       function saveConnectionSettings(closeAfter) {
         var btn = $('alasSaveConnBtn');
         if (!window.ScrcpyGateApi.isConfigured('alas.settings.update')) { toast('接口尚未配置：alas.settings.update', 'error'); return; }
         if (!validateConnectionUrl(drawerFields)) return;
         var body = connectionBody(drawerFields);
         body.enabled = $('alasServiceEnabled').checked;
         body.workbenchAlasVisible = $('alasWorkbenchVisible').checked;
         btn.disabled = true;
         setLoading(btn, true, '保存中…');
         window.ScrcpyGateApi.configured('alas.settings.update', { method: 'PUT', body: body }).then(function () {
           if (closeAfter) { closeDrawer('alasConnDrawer'); }
            $('alasTokenInput').value = '';
            toast('连接设置已保存', 'success');
            return loadOverview(false);
          }).catch(function (error) {
            var state = error.detail?.payload?.detail;
            var known = body.mode === 'redawn' && typeof state === 'string' && Object.hasOwn(webuiMessages, state);
            toast(known ? webuiMessages[state] : apiError(error), 'error');
          }).finally(function () { btn.disabled = false; setLoading(btn, false); renderStats(); });
       }
      $('alasTokenClearBtn').addEventListener('click', function () {
        var mode = $('alasMode').value, native = mode === 'redawn';
        if (mode !== activeMode || !tokenConfigured) return;
        confirmModal({
          title: native ? '清除连接凭据' : '清除 API Token',
          body: native ? '清除原生 WebUI 密码和验证状态？本机免密连接也需要重新验证。' : '确定清除已配置的 ALAS API Token？清除后将无法连接 ALAS Runtime。',
          danger: true,
          okText: '清除',
           onConfirm: function (close, loading) {
             if (!window.ScrcpyGateApi.isConfigured('alas.settings.update')) { toast('接口尚未配置：alas.settings.update', 'error'); return; }
             loading(true);
             window.ScrcpyGateApi.configured('alas.settings.update', { method: 'PUT', body: { mode: mode, clearToken: true } }).then(function () {
               $('alasTokenInput').value = '';
               clearDraftCheck();
               loading(false); close(); toast(native ? '连接凭据已清除' : 'API Token 已清除', 'success');
               return loadOverview(false);
             }).catch(function (error) { loading(false); toast(apiError(error), 'error'); });
           }
         });
       });

      $('alasUserSearch').addEventListener('input', function () {
        userQuery = this.value;
        renderUsers();
      });
      $('alasUserFilter').addEventListener('change', function () {
        userFilter = this.value;
        renderUsers();
      });
      $('alasUserList').addEventListener('click', function (e) {
        var btn = e.target.closest('.alas-list-button');
        if (!btn) { return; }
        var uid = btn.getAttribute('data-uid');
        selectedUserId = uid;
        renderUsers();
        renderUserDetail();
        restoreListFocus('alasUserList', 'data-uid', uid);
      });
      $('alasRelList').addEventListener('click', function (e) {
        var btn = e.target.closest('[data-rel-edit-btn]');
        if (btn) { openLinkDrawer('edit', btn.getAttribute('data-rel-edit-btn')); return; }
        var del = e.target.closest('[data-rel-del-btn]');
        if (del) {
          var rid = del.getAttribute('data-rel-del-btn');
          var rel = RELS.filter(function (r) { return r.id === rid; })[0];
          if (!rel) { return; }
          var cfg = cfgById(rel.cfgId);
          var u = userById(rel.userId);
          confirmModal({
            title: '删除配置关联',
            body: '确定删除「' + (u ? u.name : '') + '」对配置「' + (cfg ? cfg.name : '') + '」的关联？',
            danger: true,
            okText: '删除',
            onConfirm: function (close, loading) {
              loading(true);
               deleteRelation(rid);
               close();
               loading(false);
            }
          });
        }
      });
      $('alasRelList').addEventListener('change', function (e) {
        var target = e.target;
        if (target.hasAttribute('data-rel-run')) {
          var rid1 = target.getAttribute('data-rel-run');
          for (var i = 0; i < RELS.length; i++) { if (RELS[i].id === rid1) { RELS[i].run = target.checked; } }
          toast('已更新运行权限，点击“保存用户 ALAS 权限”生效', 'info');
        }
        if (target.hasAttribute('data-rel-edit')) {
          var rid2 = target.getAttribute('data-rel-edit');
          for (var j = 0; j < RELS.length; j++) { if (RELS[j].id === rid2) { RELS[j].edit = target.checked; } }
          toast('已更新编辑权限，点击“保存用户 ALAS 权限”生效', 'info');
        }
      });
      $('alasAddRelBtn').addEventListener('click', function () {
        if (!selectedUserId) { toast('请先在左侧选择用户', 'error'); return; }
        var u = userById(selectedUserId);
        if (u && u.role === 'admin') { toast('管理员无需单独建立配置关联', 'info'); return; }
        if (!serviceEnabled) { toast('请先连接 ALAS', 'info'); return; }
        if (!CONFIGS.length) { toast('尚未发现 ALAS 配置，请先检查连接并刷新配置目录', 'info'); return; }
        openLinkDrawer('add', null, selectedUserId, null);
      });
      $('alasSavePermBtn').addEventListener('click', function () {
        if (!selectedUserId) { toast('请先选择用户', 'error'); return; }
        var btn = this;
         if (!window.ScrcpyGateApi.isConfigured('alas.relations.bulkUpdate')) { toast('接口尚未配置：alas.relations.bulkUpdate', 'error'); return; }
         setLoading(btn, true, '保存中…');
         window.ScrcpyGateApi.configured('alas.relations.bulkUpdate', { method: 'PATCH', body: { userId: selectedUserId, relations: userRels(selectedUserId).map(function (r) { return { id: r.id, canRun: !!r.run, canEdit: !!r.edit, isDefault: !!r.def }; }) } }).then(function () { return loadOverview(false); }).then(function () { toast('用户 ALAS 权限已保存', 'success'); }).catch(function (error) { toast(apiError(error), 'error'); }).finally(function () { setLoading(btn, false); });
      });

      $('alasCfgSearch').addEventListener('input', function () {
        cfgQuery = this.value;
        renderConfigs();
      });
      $('alasCfgList').addEventListener('click', function (e) {
        var btn = e.target.closest('.alas-list-button');
        if (!btn) { return; }
        var cid = btn.getAttribute('data-cid');
        selectedCfgId = cid;
        renderConfigs();
        renderCfgDetail();
        restoreListFocus('alasCfgList', 'data-cid', cid);
      });
      $('alasCfgPrimaryBtn').addEventListener('click', runPrimaryCfg);
      $('alasCreateBtn').onclick = function () { openInstanceDialog(); };
      $('alasCopyBtn').onclick = function () {
        var cfg = cfgById(selectedCfgId);
        if (cfg && cfg.inRuntime) openInstanceDialog(cfg.name);
      };
      $('alasCfgAssignBtn').addEventListener('click', function () {
        if (!selectedCfgId) { toast('请先选择配置', 'error'); return; }
        openLinkDrawer('add', null, null, selectedCfgId);
      });
      $('alasCfgRefreshState').addEventListener('click', function () {
        if (!selectedCfgId) { return; }
         if (!guardService('alas.config.status')) { return; }
        var btn = this;
        setLoading(btn, true, '刷新中…');
         loadOverview(false).then(function () {
           var cfg = cfgById(selectedCfgId);
           toast(cfg && cfg.stopReason ? cfg.stopReason : '状态已刷新', cfg && cfg.stopReason ? 'error' : 'success');
         }).catch(function (error) { toast(apiError(error), 'error'); }).finally(function () { setLoading(btn, false); });
      });
      $('alasCfgOpenAlas').addEventListener('click', function (e) {
         if (!this.href || this.getAttribute('aria-disabled') === 'true' || this.getAttribute('href') === '#') { e.preventDefault(); toast('ALAS 页面地址尚未配置', 'error'); }
      });

      function filterConflictUsers() {
        if (currentView !== 'users') { switchView('users'); }
        userFilter = 'conflict';
        var sel = $('alasUserFilter');
        if (sel) { sel.value = 'conflict'; }
        renderUsers();
        toast('已筛选归属冲突相关的用户', 'info');
      }
      $('alasConflictBannerBtn').addEventListener('click', filterConflictUsers);
      $('alasStatusConflictWrap').addEventListener('click', filterConflictUsers);
      $('alasUserAlertBtn').addEventListener('click', filterConflictUsers);

      $('alasLinkUser').addEventListener('change', syncLinkForm);
      $('alasLinkDevice').addEventListener('change', syncLinkForm);
      $('alasLinkConfig').addEventListener('change', function () {
        var config = cfgById($('alasLinkConfig').value);
        if (config && config.device && !$('alasLinkDevice').value) $('alasLinkDevice').value = String(config.device);
        syncLinkForm();
      });
      ['alasLinkRun', 'alasLinkDefault'].forEach(function (id) {
        $(id).addEventListener('change', syncLinkForm);
      });
      $('alasLinkSaveBtn').addEventListener('click', function () {
        var btn = this;
         setLoading(btn, true, '保存中…');
         var ok = saveLinkRel(function () { setLoading(btn, false); });
         if (!ok) { setLoading(btn, false); }
      });

       /* ===== ReDawn 可见性操作 ===== */
       $('alasUserRulesBtn').onclick = function () {
         var user = userById(selectedUserId);
         if (user && user.role === 'user') openRules(user.username);
       };
       $('alasRulesScope').onchange = function () {
         var username = this.value;
         this.value = rulesEditor.username; // 确认放弃草稿前始终标明正在编辑的范围。
         openRules(username);
       };
       $('alasRulesRefresh').onclick = function () { openRules(rulesEditor.username, true); };
       $('alasRulesSearch').oninput = function () { syncRulesList(true); };
       $('alasRulesExpand').onclick = $('alasRulesCollapse').onclick = function () {
         var open = this.id === 'alasRulesExpand';
         rulesEditor.groups.forEach(function (g) { if (!g.el.hidden) g.el.open = open; });
       };
       $('alasRulesList').onchange = function (event) {
         var select = event.target.closest('select');
         if (select) changeRules(select.value, select.closest('.alas-feature-item'));
       };
       $('alasRulesList').onclick = function (event) {
         var button = event.target.closest('[data-bulk]');
         if (button) changeRules(button.dataset.bulk, button.closest('details'));
       };
       $('alasRulesSave').onclick = function () { requestRules(true); };
       $('alasRulesCancel').onclick = function () { changeRules('', 'cancel'); };
       $('alasRulesReset').onclick = function () {
         confirmModal({ title: '恢复默认', body: rulesEditor.username ?
           '当前用户的所有任务都将跟随全局设置，包括搜索结果以外的任务。保存后生效。' :
           '所有任务都将恢复系统预设，包括搜索结果以外的任务。不会清除用户单独设置的规则。保存后生效。',
           okText: '恢复默认', onConfirm: function (close) { close(); changeRules('', 'reset'); } });
       };
       window.addEventListener('beforeunload', function (event) {
         if (rulesEditor.dirty) { event.preventDefault(); event.returnValue = ''; }
       });

      /* ===== ALAS 心跳:周期同步配置状态,页面常驻时保持数据新鲜 ===== */
      var ALAS_HEARTBEAT_MS = 120000;
      var ALAS_VISIBLE_REFRESH_MIN_MS = 60000;
      var alasHeartbeatTimer = null;
      function startAlasHeartbeat() {
        stopAlasHeartbeat();
        alasHeartbeatTimer = window.setInterval(function () {
          if (setup.open || !$('alasConfirmModal').hidden || $('alasConnDrawer').classList.contains('open') || document.visibilityState !== 'visible') { return; }
          if (dataState === 'loading') { return; }
          loadOverview(false, true).catch(function () {});
        }, ALAS_HEARTBEAT_MS);
      }
      function stopAlasHeartbeat() {
        if (alasHeartbeatTimer) { window.clearInterval(alasHeartbeatTimer); alasHeartbeatTimer = null; }
      }
      document.addEventListener('visibilitychange', function () {
        if (alasHeartbeatTimer && !setup.open && $('alasConfirmModal').hidden && !$('alasConnDrawer').classList.contains('open') && document.visibilityState === 'visible' && Date.now() - alasLastRefreshAt >= ALAS_VISIBLE_REFRESH_MIN_MS) {
          loadOverview(false, true).catch(function () {});
        }
      });

      /* ===== 初始化 ===== */
       renderStats();
       renderAll();
      var setup = $('alasSetup'), setupBusy = false, setupTicket = '', setupInitial = false;
      var setupMessages = {
        available: '已找到 ALAS。安装仅下载并校验 Runtime，不会启动 ALAS。',
        stopped: 'Runtime 已安装，ALAS 尚未启动。启动后可能恢复原有任务。',
        managed: '已检测到运行中的托管服务。确认后将使用现有凭据连接。',
        choose: '找到以下目录。请指定需要接入的目录后重新开启助手。',
        auth: '接口要求认证，请手动填写 Token。若已填写，请检查凭据。',
        other: '端口已被占用，未确认 Runtime API。请检查 ALAS 启动方式。',
        busy: '该目录已有运行实例或容器。请先检查任务和启动方式。',
        missing: '指定目录不是完整的 ALAS 源码目录。',
        invalid: '请检查地址、访问白名单和 Token 格式。',
        unprotected: '接口未要求身份验证，请先启用 Token 认证。',
        key_missing: '请先配置 ScrcpyGate 的 Token 加密密钥。',
        configured: '已存在连接设置，未自动覆盖。请使用手动填写。',
        absent: '未检测到默认端口上的服务。',
        unreachable: '当前环境无法连接此地址。桥接容器内的本机指容器自身。',
        interrupted: '助手连接中断，请检查服务状态后重新检测。',
        unavailable: '助手未开启或确认已过期，请重新检测。',
        failed: '操作失败。请查看宿主机助手输出和 Runtime 日志。'
      };
      function setupStep(step) {
        var native = $('setupMode').value === 'redawn';
        $('setupChoices').hidden = step !== 'choose';
        $('setupResult').hidden = step !== 'result';
        $('setupForm').hidden = $('setupSave').hidden = step !== 'manual';
        $('setupSkip').hidden = !native && step !== 'choose';
        $('setupBack').hidden = native || step === 'choose';
        $('setupInstall').hidden = $('setupFill').hidden = true;
        $('setupNotice').textContent = $('setupSecret').value = setupTicket = '';
        if (step === 'manual') $('setupUrl').focus();
        else if (step === 'choose' && setup.open) $('setupDetect').focus();
      }
      function openSetup(first) {
        setupInitial = first;
        $('setupSkip').textContent = tr(first ? '暂时跳过' : '关闭');
        if (first) {
          selectConnectionMode(setupFields, 'redawn', savedUrls);
        } else {
          drawerFields.urls[drawerFields.current] = $('alasRuntimeUrl').value;
          selectConnectionMode(setupFields, drawerFields.current, drawerFields.urls);
        }
        setup.showModal();
        refreshIcons();
      }
      function enterManagement() {
        setup.close();
        $('setupSecret').value = setupTicket = '';
        loadOverview(false).catch(function () {});
      }
      function setupAction(action) {
        if (setupBusy) return;
        if (action === 'connect' && (!validateConnectionUrl(setupFields) || !$('setupSecret').reportValidity())) return;
        var body = action === 'connect' ? connectionBody(setupFields) : {};
         body.action = action;
         body.mode = $('setupMode').value;
         if (body.mode === 'redawn' && action !== 'connect' && action !== 'skip') return;
        if (setupTicket) body.ticket = setupTicket;
        setupBusy = true;
        setup.querySelectorAll('button,input,select').forEach(function (el) { el.disabled = true; });
        $('setupNotice').textContent = tr(action === 'detect' ? '正在检测本机…' : '正在处理…');
        window.ScrcpyGateApi.configured('alas.setup', { method: 'POST', body: body }).then(function (payload) {
          var result = unwrapData(payload);
          if (result.state === 'skipped' || result.state === 'connected') {
            enterManagement();
            if (result.state === 'connected') toast('连接成功', 'success');
            return;
          }
          if (action !== 'connect') {
            setupStep('result');
            setupTicket = result.ticket || '';
            $('setupInstall').dataset.action = result.next || '';
            if (result.url) $('setupUrl').value = result.url;
            $('setupAddress').textContent = [result.url].concat(result.roots || []).filter(Boolean).join('\n');
            $('setupGuide').hidden = !!setupTicket;
            $('setupInstall').hidden = !setupTicket;
            $('setupInstall').textContent = tr(result.state === 'managed' ? '确认连接' : result.state === 'stopped' ? '启动 ALAS' : '安装 Runtime');
            $('setupFill').hidden = !!setupTicket;
          }
          $('setupNotice').textContent = tr(body.mode === 'redawn'
            ? webuiMessages[result.state] || 'WebUI 连接失败'
            : setupMessages[result.state] || setupMessages.failed);
        }).catch(function (error) {
          $('setupNotice').textContent = apiError(error);
          if (setupTicket) $('setupInstall').hidden = true;
        }).finally(function () {
          setupBusy = false;
          setup.querySelectorAll('button,input,select').forEach(function (el) { el.disabled = false; });
        });
      }
      // 二进制下载直接使用同源会话，令牌只传给后台。
      async function downloadCompanion(event) {
        var button = event.currentTarget;
        button.disabled = true;
        try {
          var response = await fetch('/api/admin/alas/runtime-package', {
            method: 'POST',
            headers: { 'X-CSRF-Token': document.querySelector('meta[name="csrf-token"]').content }
          });
          if (!response.ok || !(response.headers.get('Content-Type') || '').startsWith('application/zip')) {
            throw new Error('下载失败，请确认登录状态和配套包构建结果。');
          }
          var link = document.createElement('a');
          link.href = URL.createObjectURL(await response.blob());
          link.download = 'scrcpygate-alas.zip';
          link.click();
          setTimeout(function () { URL.revokeObjectURL(link.href); }, 30000);
        } catch (error) {
          toast(error.message, 'error');
        } finally {
          button.disabled = false;
        }
      }
      document.querySelectorAll('[data-alas-download]').forEach(function (button) {
        button.addEventListener('click', downloadCompanion);
      });
      $('setupDetect').onclick = function () { setupAction('detect'); };
      $('setupManual').onclick = $('setupFill').onclick = function () { setupStep('manual'); };
      $('setupBack').onclick = function () { setupStep('choose'); };
      $('setupSkip').onclick = function () { if (setupInitial) setupAction('skip'); else setup.close(); };
      $('setupInstall').onclick = function (event) {
        // A double click must not also confirm the following step.
        if (event.detail > 1 || !setupTicket || !this.dataset.action) return;
        setupAction(this.dataset.action);
      };
      $('setupForm').onsubmit = function (e) { e.preventDefault(); setupAction('connect'); };
      setup.oncancel = function (e) {
        if (setupBusy) e.preventDefault();
        else if (setupInitial) { e.preventDefault(); setupAction('skip'); }
      };
      setup.onclose = function () { $('setupSecret').value = setupTicket = ''; };
      $('alasSetupBtn').onclick = function () { closeDrawer('alasConnDrawer'); openSetup(false); };
      $('alasMatchBtn').onclick = function () {
        if (!serviceEnabled || !tokenConfigured) { toast('请先连接 ALAS', 'info'); return; }
        if (autoBindState !== 'running') { autoBindState = 'idle'; maybeAutoBind(); }
      };
      window.ScrcpyGateApi.configured('alas.setup', { method: 'GET' }).then(function (payload) {
        if (unwrapData(payload).initial) openSetup(true);
        else enterManagement();
      }).catch(function (error) { toast(apiError(error), 'error'); });

       if (window.ScrcpyGateI18n && typeof window.ScrcpyGateI18n.on === 'function') {
         window.ScrcpyGateI18n.on(function () {
           if (rulesEditor.revision) buildRulesList();
           renderAll();
         });
       }
     })();
