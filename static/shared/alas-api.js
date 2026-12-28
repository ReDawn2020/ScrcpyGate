'use strict';

// 独立的 ReDawnUI 接入：工作台、管理概览、原生实例和按用户分配的权限。
window.ScrcpyGateAlasApi = function createAlasApi({
    state, apiGet, apiPost, apiPut, apiRequest, requireSuccessful, handlerUnsupported,
    settingBoolean, userStatusOf, deviceConnection, dateStr, dashboardAlasEntry, fmtTs, unsupportedError
}) {
  function alasConnState(status) {
    var s = String(status || '').toLowerCase();
    if (s === 'disconnected' || s === 'unreachable' || s === 'timeout') return 'unreachable';
    if (s === 'error') return 'error';
    if (s === 'running' || s === 'stopped' || s === 'idle' || s === 'connected') return 'connected';
    return 'unchecked';
  }

  function adaptAlasOverview(opts) {
    var refresh = !!(opts && opts.refresh);
    var query = refresh ? { overview: '1', refresh: '1' } : { overview: '1' };
    return apiRequest('/api/admin/alas', { query: query, force: refresh, background: opts && opts.background }).then(function (admin) {
      var settings = admin.settings || {};
      var status = admin.status || {};
      // Only a verified native connection may expose controls, including passwordless localhost.
      var verified = settings.mode === 'redawn' && settings.token_set === true;
      var enabled = verified && settings.enabled === true;
      var assignments = admin.assignments || [];
      var users = admin.users.map(function (u) {
        var deviceIds = u.role === 'admin' ? null : (u.device_ids || []);
        return {
          id: u.username,
          userId: u.username,
          username: u.username,
          name: u.username,
          displayName: u.username,
          role: u.role,
          // 与用户页共用同一套判定：到期账户的 is_active 也是 false，
          // 只看 is_active 会把「已到期」显示成「已停用」。
          status: userStatusOf(u),
          expiry: dateStr(u.expires_at),
          expiresAt: dateStr(u.expires_at),
          expirationState: u.expiration_state || 'permanent',
          remainingSeconds: u.remaining_seconds == null ? null : Number(u.remaining_seconds),
          deviceIds: deviceIds
        };
      });
      var devices = admin.devices.map(function (d) {
        return { id: d.device_id, deviceId: d.device_id, name: d.name, ...deviceConnection(d) };
      });
      var instances = new Set(enabled ? (status.runtime_configs || []).map(String) : []);
      function openUrl(name, deviceId) {
        if (!enabled || !instances.has(name)) return '';
        var query = ['config=' + encodeURIComponent(name)];
        if (deviceId) query.push('device_id=' + encodeURIComponent(deviceId));
        query.push('standalone=1');
        return '/alas/embed/?' + query.join('&');
      }
      // 逐配置状态:每行显示各自状态,而不是共享同一个总体状态。
      var statusByConfig = Object.create(null);
      (status.config_statuses || []).forEach(function (s) {
        if (s && s.config) statusByConfig[s.config] = s;
      });
      function configStatusOf(name) {
        var own = statusByConfig[name];
        if (!own && status.config === name) own = status;
        if (!own) return { status: 'unknown', task: '', error: '' };
        var updating = ['starting', 'stopping', 'updating'].indexOf(own.status) >= 0;
        return { status: updating ? own.status : dashboardAlasEntry(own, null, null).code, task: own.task || '', error: own.error || '' };
      }
      var configSeen = Object.create(null);
      var configs = [];
      assignments.forEach(function (a) {
        if (configSeen[a.config_name]) return;
        configSeen[a.config_name] = true;
        var own = configStatusOf(a.config_name);
        configs.push({
          id: a.config_name,
          configId: a.config_name,
          name: a.config_name,
          displayName: a.config_name,
          task: own.task || '—',
          inCatalog: instances.has(a.config_name),
          device: a.device_id || '',
          deviceId: a.device_id || '',
          bound: true,
          status: own.status,
          error: own.error,
          openUrl: openUrl(a.config_name, a.device_id || '')
        });
      });
      // 目录包含所有原生实例，尚未建立关联的实例也可由管理员维护。
      instances.forEach(function (name) {
        if (configSeen[name]) return;
        configSeen[name] = true;
        var own = configStatusOf(name);
        configs.push({
          id: name,
          configId: name,
          name: name,
          displayName: name,
          task: own.task || '—',
          inCatalog: true,
          bound: false,
          device: '',
          deviceId: '',
          status: own.status,
          error: own.error,
          openUrl: openUrl(name, '')
        });
      });
      var relations = [];
      state.alasRelationsMap = {};
      assignments.forEach(function (a) {
        var rid = a.username + ':' + a.config_name;
        state.alasRelationsMap[rid] = { username: a.username, configName: a.config_name, deviceId: a.device_id || '' };
        relations.push({
          id: rid,
          relationId: rid,
          userId: a.username,
          user_id: a.username,
          cfgId: a.config_name,
          configId: a.config_name,
          device: a.device_id || '',
          deviceId: a.device_id || '',
          def: !!a.is_default,
          default: !!a.is_default,
          isDefault: !!a.is_default,
          run: a.can_run === true,
          canRun: a.can_run === true,
          edit: !!a.can_edit,
          canEdit: !!a.can_edit,
          updatedAt: fmtTs(a.updated_at),
          updated_at: fmtTs(a.updated_at)
        });
      });
      var statusLabel = status.status || '—';
      // A verified native WebUI with an empty catalog has no instance status.
      var emptyWebui = enabled && !instances.size && status.status === 'unknown' && status.ok !== false && !status.error;
      var connection = verified ? status.connection_state || (emptyWebui ? 'connected' : alasConnState(status.status)) : 'unchecked';
      var summary = '服务' + (enabled ? '已启用' : '未启用') + ' · 绑定 ' + configs.length + ' 个配置';
      return {
        ok: true,
        users: users,
        devices: devices,
        configs: configs,
        relations: relations,
        assignments: relations,
        serviceEnabled: enabled,
        workbenchAlasVisible: settingBoolean(settings.workbench_alas_visible, true),
        openUrl: enabled ? '/alas/embed/?standalone=1' : '',
        webuiUrl: settings.mode === 'redawn' ? settings.redawn_url || settings.base_url || '' : '',
        verified: verified,
        credentialKey: settings.token_key || null,
        connState: connection,
        connection: { state: connection, status: status.status },
        lastCheckText: status.checked_at ? fmtTs(status.checked_at) : '—',
        syncedAt: status.checked_at ? fmtTs(status.checked_at) : '—',
        statusLabel: statusLabel,
        status: statusLabel,
        summary: summary
      };
    });
  }

  function handlerAlasOverview(opts) {
    return adaptAlasOverview({ refresh: !!(opts && opts.query && opts.query.refresh), background: opts && opts.background });
  }

  // Test and save the same WebUI address. A blank field never replaces a saved password.
  function alasConnectionPayload(body) {
    if (body.mode !== 'redawn') throw unsupportedError('WebUI 连接失败');
    var req = { mode: 'redawn' };
    if (body.base_url !== undefined) req.base_url = body.base_url;
    if (body.webui_password) req.webui_password = body.webui_password;
    return req;
  }

  function handlerAlasSettingsUpdate(opts) {
    var body = (opts && opts.body) || {};
    var req = alasConnectionPayload(body);
    if (body.enabled !== undefined) req.enabled = !!body.enabled;
    var workbenchVisible = body.workbenchAlasVisible;
    if (workbenchVisible === undefined) workbenchVisible = body.workbench_alas_visible;
    if (workbenchVisible !== undefined) req.workbench_alas_visible = settingBoolean(workbenchVisible, true);
    if (body.clear_token) req.clear_token = true;
    return apiPut('/api/admin/alas', req).then(function (r) {
      return requireSuccessful(r, '连接设置保存失败') || { ok: true };
    });
  }

  function handlerAlasConfigAction(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    if (body.action !== 'start' && body.action !== 'stop') return handlerUnsupported('ALAS 配置操作失败');
    var configName = body.configId || params.id || body.config_name;
    return apiPost('/api/admin/alas/toggle', {
      config_name: configName,
      device_id: body.deviceId || body.device_id || '',
      action: body.action
    }).then(function (r) { return requireSuccessful(r, 'ALAS 配置操作失败'); });
  }

  function handlerAlasRelationUpdate(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    var relId = params.id;
    var rel = state.alasRelationsMap[relId];
    var req = {
      username: body.userId || (rel && rel.username),
      config_name: body.configId || (rel && rel.configName),
      can_run: body.canRun === true,
      can_edit: body.canEdit !== undefined ? !!body.canEdit : false
    };
    if (body.deviceId !== undefined) req.device_id = body.deviceId || null;
    if (body.isDefault !== undefined) req.is_default = !!body.isDefault;
    if (body.grantView !== undefined) req.grant_view = !!body.grantView;
    if (body.confirmMove !== undefined) req.confirm_move = !!body.confirmMove;
    return apiPut('/api/admin/alas/permissions', req).then(function (r) {
      return requireSuccessful(r, 'ALAS 权限保存失败') || { ok: true };
    });
  }

  function handlerAlasRelationCreate(opts) {
    var body = (opts && opts.body) || {};
    var req = {
      username: body.userId,
      config_name: body.configId,
      can_run: body.canRun === true,
      can_edit: body.canEdit !== undefined ? !!body.canEdit : false
    };
    if (body.deviceId !== undefined) req.device_id = body.deviceId || null;
    if (body.isDefault !== undefined) req.is_default = !!body.isDefault;
    if (body.grantView !== undefined) req.grant_view = !!body.grantView;
    if (body.confirmMove !== undefined) req.confirm_move = !!body.confirmMove;
    return apiPut('/api/admin/alas/permissions', req).then(function (r) {
      return requireSuccessful(r, 'ALAS 权限保存失败') || { ok: true };
    });
  }

  function handlerAlasRelationDelete(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    var relId = params.id || body.relationId;
    var rel = state.alasRelationsMap[relId] || {};
    if (!rel.username || !rel.configName) return Promise.reject(unsupportedError('未找到要解除的 ALAS 绑定'));
    return apiPut('/api/admin/alas/permissions', {
      username: rel.username, config_name: rel.configName, enabled: false, is_default: false
    }).then(function (r) {
      return requireSuccessful(r, 'ALAS 绑定解除失败') || { ok: true };
    });
  }

  function handlerAlasRelationBulk(opts) {
    var body = (opts && opts.body) || {};
    var userId = body.userId;
    var relations = body.relations || [];
    var chain = Promise.resolve();
    relations.forEach(function (r) {
      chain = chain.then(function () {
        var rel = state.alasRelationsMap[r.id] || {};
        var req = {
          username: userId || rel.username,
          config_name: rel.configName,
          can_run: r.canRun === true,
          can_edit: r.canEdit !== undefined ? !!r.canEdit : false,
          is_default: !!r.isDefault
        };
        if (rel.deviceId) req.device_id = rel.deviceId;
        return apiPut('/api/admin/alas/permissions', req).then(function (payload) {
          return requireSuccessful(payload, 'ALAS 权限保存失败');
        });
      });
    });
    return chain.then(function () { return { ok: true }; });
  }

  function handlerAlasConnectionCheck(opts) {
    var body = (opts && opts.body) || {};
    return apiPost('/api/admin/alas/check', alasConnectionPayload(body)).then(function (payload) {
      var d = (payload && payload.data && typeof payload.data === 'object') ? payload.data : (payload || {});
      return {
        state: d.state || (d.ok ? 'connected' : 'unreachable'),
        runtimeEnabled: d.runtime_enabled,
        launcherConnected: d.launcher_connected,
        checkedAt: new Date().toLocaleString()
      };
    }).catch(function (error) {
      return {
        state: error && error.code === 'TIMEOUT' ? 'timeout' : 'unreachable',
        checkedAt: new Date().toLocaleString()
      };
    });
  }

  function handlerAlasConfigStatus(opts) {
    var config = opts && opts.params && opts.params.id || '';
    return apiRequest('/api/admin/alas', { query: { config: config, refresh: '1' }, force: true }).then(function (admin) {
      return admin.status || { ok: false, status: 'unknown' };
    });
  }

  function handlerAlasConfigs(opts) {
    var query = (opts && opts.query) || {};
    var serverQuery = {};
    if (query.device_id) serverQuery.device_id = query.device_id;
    // Workbench reads are already coalesced by device and session generation.
    // URL-only coalescing could join a read from a different principal.
    return apiRequest('/api/alas/configs', { query: serverQuery, coalesce: false }).then(function (payload) {
      var configs = (payload.configs || []).map(function (c) {
        return {
          id: c.config_name,
          config_id: c.config_name,
          configId: c.config_name,
          name: c.config_name,
          config_name: c.config_name,
          displayName: c.config_name,
          task: c.task || '—',
          can_run: c.can_run === true,
          can_edit: c.can_edit === true,
          is_default: c.is_default === true,
          // 管理员没有绑定时后端会回退到原生实例目录，这不是绑定关系；
          // 顶部 ALAS 状态项据此判断「未绑定不显示」。
          admin_fallback: c.admin_fallback === true,
          state: 'stopped',
          openUrl: '/alas/embed/'
        };
      });
      return { mode: payload.mode, configs: configs, default_config: payload.default_config || '' };
    });
  }

  function handlerAlasStatus(opts) {
    var query = (opts && opts.query) || {};
    var serverQuery = {};
    if (query.config) serverQuery.config = query.config;
    if (query.device_id) serverQuery.device_id = query.device_id;
    return apiRequest('/api/alas/status', { query: serverQuery, coalesce: false }).then(function (payload) {
      var status = payload.status || 'unknown';
      var labels = { running: '运行中', error: '异常', unbound: '未绑定', stopped: '已停止', disabled: '已禁用', disconnected: '已断开' };
      return {
        mode: payload.mode,
        state: status,
        status: status,
        task: payload.task || '',
        label: labels[status] || status,
        detail: payload.error || '',
        message: payload.error || '',
        stopReason: null,
        can_run: payload.can_run,
        ok: payload.ok !== false,
        configured: payload.configured !== false
      };
    });
  }

  function handlerAlasToggle(opts) {
    var body = (opts && opts.body) || {};
    if (body.action !== 'start' && body.action !== 'stop') return handlerUnsupported('ALAS 操作失败');
    return apiPost('/api/alas/toggle', {
      config_name: body.config_name || body.config_id,
      device_id: body.device_id,
      action: body.action
    }).then(function (r) { return requireSuccessful(r, 'ALAS 操作失败'); });
  }

  return {
    // 设备 ↔ 原生实例配对（只读）：用户页「选设备自动带出配置 / 选配置自动带出设备」用。
    'alas.configMatches': function () { return apiGet('/api/admin/alas/config-matches'); },
    'alas.configs': handlerAlasConfigs,
    'alas.status': handlerAlasStatus,
    'alas.toggle': handlerAlasToggle,
    'alas.setup': function (opts) {
      var body;
      if (opts.body) {
        var action = opts.body.action;
        if (opts.body.mode !== 'redawn' || (action !== 'connect' && action !== 'skip')) return handlerUnsupported('WebUI 连接失败');
        body = { mode: 'redawn', action: action };
        if (action === 'connect') {
          body.url = opts.body.url;
          if (opts.body.webui_password) body.webui_password = opts.body.webui_password;
        }
      }
      return apiRequest('/api/admin/alas/setup', { method: body ? 'POST' : 'GET', body: body,
        force: true, cache: false, coalesce: false, timeout: 25000 });
    },
    'alas.overview': handlerAlasOverview,
    'alas.redawnVisibility': function (opts) {
      return apiRequest('/api/admin/alas/redawn-visibility', { query: opts.query, force: true, cache: false });
    },
    'alas.redawnVisibility.update': function (opts) {
      return apiPut('/api/admin/alas/redawn-visibility', opts.body);
    },
    'alas.settings.update': handlerAlasSettingsUpdate,
    'alas.instances.create': function (opts) {
      var req = { name: opts.body.name };
      if (opts.body.source) req.source = opts.body.source;
      return apiPost('/api/admin/alas/instances', req).then(function (r) { return requireSuccessful(r, '实例创建失败'); });
    },
    'alas.config.action': handlerAlasConfigAction,
    'alas.relations.update': handlerAlasRelationUpdate,
    'alas.relations.create': handlerAlasRelationCreate,
    'alas.relations.delete': handlerAlasRelationDelete,
    'alas.relations.bulkUpdate': handlerAlasRelationBulk,
    'alas.connection.check': handlerAlasConnectionCheck,
    'alas.config.status': handlerAlasConfigStatus,
    'alas.grid.status': function () {
      return apiRequest('/api/admin/overview/alas', { force: true, cache: false, coalesce: false });
    },
    // 仅在管理员明确操作时，按模拟器 ADB 地址补齐缺失的管理员关联。
    'alas.autoBind': function () {
      return apiPost('/api/admin/alas/auto-bind', {}).then(function (payload) { return payload || { ok: true }; });
    },
  };
};
