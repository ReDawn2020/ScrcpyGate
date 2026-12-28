/**
 * ScrcpyGate v2 数据适配层(数据边界)
 *
 * 职责:
 * - 注册需要转换或在本地执行的操作，直连接口由页面清单声明；
 * - 归一化响应形状(devices/users/sessions/quality/alas/logs/audit);
 * - 工作台按需装配投屏、控制和本机诊断模块。
 *
 * 本文件由网关仓库维护，不在前端仓库维护。
 */
(function (window, document) {
  'use strict';

  var Api = window.ScrcpyGateApi;
  if (!Api || !window.ScrcpyGateConfig) return;

  var BUILTIN_PRESETS = ['smooth', 'balanced', 'sharp', 'low_latency'];
  var RESOLUTION_CAPS = [
    { value: 640, label: '360p', description: '640 x 360' },
    { value: 854, label: '480p', description: '854 x 480' },
    { value: 960, label: '540p', description: '960 x 540' },
    { value: 1280, label: '720p', description: '1280 x 720' },
    { value: 1600, label: '900p', description: '1600 x 900' },
    { value: 1920, label: '1080p', description: '1920 x 1080' }
  ];

  var state = {
    session: null,          // 当前投屏会话(适配后)
    deviceId: null,         // 当前设备公共 id
    deviceNameMap: {},      // 设备名 -> { publicId, internalId, address }
    deviceRefMap: {},       // 公共/内部设备 ID -> { publicId, internalId, address, name }
    adminDeviceCache: [],
    publicDevices: [],
    publicDevicesStale: false,
    publicDevicesStaleAt: 0,
    userRole: '',
    alasEnabled: false,
    workbenchAlasVisible: true,
    workbenchFeatures: null,   // 投屏管理下发的功能开关；null = 未知（全部启用）
    workbenchLayout: null,     // 投屏管理下发的底部菜单编排；null = 未知（默认排布）
    alasRelationsMap: {},   // relationId -> { username, configName }
    viewerStopSettings: {
      viewer_hidden_stop_enabled: true,
      viewer_hidden_stop_minutes: 5,
      viewer_blur_stop_enabled: false,
      viewer_blur_stop_minutes: 10,
      viewer_stop_settings_synced: false
    },
  };

  var VIEWER_STOP_DEFAULTS = {
    viewer_hidden_stop_enabled: true,
    viewer_hidden_stop_minutes: 5,
    viewer_blur_stop_enabled: false,
    viewer_blur_stop_minutes: 10,
    viewer_stop_settings_synced: false
  };
  /* ---------------- 基础工具 ---------------- */

  const { pad2, timestampDate, fmtTs, dateStr } = window.ScrcpyGateSession;
  const { browserDeviceId } = Api;
  function toEpoch(value) {
    if (value === null || value === undefined || value === '') return null;
    if (typeof value === 'number' || /^[+-]?\d+(?:\.\d+)?$/.test(String(value).trim())) {
      var numeric = Number(value);
      if (!isFinite(numeric)) return null;
      return Math.floor(Math.abs(numeric) >= 1000000000000 ? numeric / 1000 : numeric);
    }
    var m = String(value).match(/^(\d{4})-(\d{2})-(\d{2})$/);
    if (m) return Math.floor(new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3])).getTime() / 1000);
    var d = new Date(String(value).replace(' ', 'T'));
    return isNaN(d.getTime()) ? null : Math.floor(d.getTime() / 1000);
  }
  /* 账户到期用的是「日历日」语义：选 2026-03-10 表示保到当天结束。
     服务端判定 expires_at <= now，若按本地零点发送，当天 00:00 就失效、
     界面还写着「今天到期」。这里按本地 23:59:59 发送（其它输入仍走 toEpoch）。 */
  function expiryEpoch(value) {
    var m = String(value == null ? '' : value).trim().match(/^(\d{4})-(\d{2})-(\d{2})$/);
    if (!m) return toEpoch(value);
    return Math.floor(new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 23, 59, 59).getTime() / 1000);
  }
  function nowTs() { return Math.floor(Date.now() / 1000); }
  /* 「剩余天数」必须按日历日算，不能拿时长去除 86400：
     到期时间按本地 23:59:59 存（见 expiryEpoch），时长里总带一个不足一天的零头，
     Math.ceil 会把 30 天读成 31 天（编辑弹窗按日历日算，于是列表比弹窗多一天）。
     取本地年月日做差，跨 DST 与「按零点存储的旧数据」都稳定。 */
  function localDayIndex(date) {
    return Math.round(Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()) / 86400000);
  }
  function calendarDaysUntil(value) {
    var date = timestampDate(value);
    return date ? localDayIndex(date) - localDayIndex(new Date()) : null;
  }
  function timeRangeBounds(timeRange, from, to) {
    var out = { fromTs: null, toTs: null };
    if (timeRange === '24h') out.fromTs = nowTs() - 86400;
    else if (timeRange === 'today') out.fromTs = toEpoch(dateStr(nowTs()));
    else if (timeRange === '7d') out.fromTs = nowTs() - 7 * 86400;
    else if (timeRange === '30d') out.fromTs = nowTs() - 30 * 86400;
    else if (timeRange === 'custom') {
      out.fromTs = toEpoch(from);
      out.toTs = toEpoch(to);
      if (out.fromTs != null && out.toTs != null && out.fromTs > out.toTs) throw unsupportedError('结束时间不能早于开始时间');
    }
    return out;
  }
  function withinTimeBounds(ts, bounds) {
    if (!bounds || (bounds.fromTs === null && bounds.toTs === null)) return true;
    var t = toEpoch(ts);
    if (t === null) return true;
    if (bounds.fromTs !== null && t < bounds.fromTs) return false;
    if (bounds.toTs !== null && t > bounds.toTs) return false;
    return true;
  }
  function normalizeLogLevel(level) {
    var v = String(level || 'info').toLowerCase();
    if (v === 'warning') return 'warn';
    if (v === 'critical' || v === 'fatal') return 'error';
    return v;
  }
  function hasText(hay, needle) {
    if (!needle) return true;
    return String(hay || '').toLowerCase().indexOf(String(needle).toLowerCase()) !== -1;
  }
  function apiRequest(path, opts) {
    opts = opts || {};
    var startedAt = Date.now();
    var method = String(opts.method || 'GET').toUpperCase();
    var body = opts.body;
    // Credential forms must never enter optional mirroring diagnostic exports.
    var privateForm = /^\/api\/(?:auth|account|admin\/(?:users|alas))(?:\/|\?|$)/.test(path);
    var recordedBody = privateForm || body === undefined ? null : body;
    var request = (opts.background === true && method === 'GET') ? Api.backgroundGet : Api.request;
    return request(path, {
      method: method,
      query: opts.query,
      body: body,
      timeout: opts.timeout || 20000,
      force: opts.force === true,
      cache: opts.cache,
      coalesce: opts.coalesce
    }).then(function (payload) {
      media?.rawRecord('api', method + ' ' + path, {
        method: method,
        url: path,
        query: opts.query || null,
        body: recordedBody,
        ok: true,
        status: Number(payload && payload.status_code) || 200,
        ms: Date.now() - startedAt,
        // 响应原文只对投屏相关接口保留（设备列表之类的整页数据太占地方）。
        response: apiRawResponseWanted(path) ? truncateRaw(payload) : null
      });
      return payload;
    }).catch(function (error) {
      media?.rawRecord('api', method + ' ' + path + ' FAILED', {
        method: method,
        url: path,
        query: opts.query || null,
        body: recordedBody,
        ok: false,
        status: httpStatus(error),
        ms: Date.now() - startedAt,
        error: privateForm ? null : String((error && (error.message || error.detail)) || error)
      });
      throw error;
    });
  }

  function apiRawResponseWanted(path) {
    var text = String(path || '');
    return text.indexOf('/mirror/') >= 0 || text.indexOf('/ws') >= 0;
  }

  function truncateRaw(value, limit) {
    var max = limit || 4000;
    try {
      var text = typeof value === 'string' ? value : JSON.stringify(value);
      if (text == null) return null;
      return text.length > max ? (text.slice(0, max) + '…(truncated ' + text.length + ')') : text;
    } catch (e) {
      return null;
    }
  }

  function apiGet(path, query) { return apiRequest(path, { query: query }); }
  function apiPost(path, body) { return apiRequest(path, { method: 'POST', body: body }); }
  function apiPut(path, body) { return apiRequest(path, { method: 'PUT', body: body }); }
  function apiDelete(path) { return apiRequest(path, { method: 'DELETE' }); }

  function httpStatus(error) {
    return Number(error && error.detail && error.detail.status) || 0;
  }
  function requireSuccessful(payload, fallback) {
    if (!payload || payload.ok !== false) return payload;
    var detail = payload.error || payload.detail || fallback || '请求未完成';
    var err = new Error(detail);
    err.code = 'HTTP_ERROR';
    err.name = 'ScrcpyGateApiError';
    err.detail = { status: Number(payload.status_code) || 502, payload: { detail: detail } };
    throw err;
  }

  /* ---------------- 审计/日志工具 ---------------- */

  // Audit labels live in one browser owner. The adapter keeps these wrappers so
  // legacy callers and the public ScrcpyGateV2 surface do not change.
  function auditMappingOwner() {
    return window.ScrcpyGateAuditMapping || window.ScrcpyGateDashboard || {};
  }
  function auditRecord(value, field) {
    if (value && typeof value === 'object') return value;
    var record = {};
    record[field || 'action'] = value;
    return record;
  }
  function auditIsEnglish() {
    var owner = auditMappingOwner();
    if (typeof owner.isEnglish === 'function') return !!owner.isEnglish();
    return !!(window.ScrcpyGateI18n && typeof window.ScrcpyGateI18n.getLang === 'function' &&
      window.ScrcpyGateI18n.getLang() === 'en-US');
  }
  function auditPick(zh, en) { return auditIsEnglish() ? (en || zh) : zh; }
  function auditRecordAction(record) {
    var value = record && typeof record === 'object' ? record : {};
    return value.action || value.action_code || value.event || value.event_name ||
      value.actionLabel || value.action_label || '';
  }
  function auditActionKey(action) {
    var owner = auditMappingOwner();
    var record = auditRecord(action, 'action');
    if (typeof owner.actionKey === 'function') return owner.actionKey(record) || '';
    if (typeof owner.canonicalAction === 'function') return owner.canonicalAction(auditRecordAction(record)) || '';
    return String(auditRecordAction(record) || '').trim().toLowerCase()
      .replace(/[\s./:-]+/g, '_').replace(/_+/g, '_').replace(/^_|_$/g, '');
  }
  function reverseAuditActionLabel(value) {
    var owner = auditMappingOwner();
    if (typeof owner.reverseActionLabel === 'function') return owner.reverseActionLabel(value) || '';
    return '';
  }
  function auditIsAlertRecord(record) {
    var owner = auditMappingOwner();
    var value = auditRecord(record, 'action');
    if (typeof owner.isAlert === 'function') return !!owner.isAlert(value);
    if (typeof owner.isAlertRecord === 'function') return !!owner.isAlertRecord(value);
    var severity = String(value.severity || value.level || '').trim().toLowerCase();
    var outcome = String(value.result || value.outcome || value.status || '').trim().toLowerCase();
    return ['warning', 'warn', 'error', 'critical', 'high', 'fatal', 'fail', 'failed', 'failure',
      'denied', 'blocked', 'timeout', 'timed_out'].indexOf(severity || outcome) >= 0;
  }
  function auditActionLabel(action) {
    var owner = auditMappingOwner();
    var value = auditRecord(action, 'action');
    if (typeof owner.title === 'function') return owner.title(value) || auditPick('审计事件', 'Audit event');
    return auditPick('审计事件', 'Audit event');
  }
  function auditCategory(value) {
    var owner = auditMappingOwner();
    var record = auditRecord(value, 'action');
    if (typeof owner.category === 'function') return owner.category(record) || 'admin';
    return 'admin';
  }
  function auditCategoryLabel(record) {
    var owner = auditMappingOwner();
    var value = auditRecord(record, 'action');
    if (typeof owner.categoryLabel === 'function') {
      return owner.categoryLabel(value) || auditPick('管理员操作', 'Administrator actions');
    }
    return auditPick('管理员操作', 'Administrator actions');
  }
  function auditReasonLabel(record) {
    var owner = auditMappingOwner();
    var value = auditRecord(record, 'reason');
    if (typeof owner.reason === 'function') return owner.reason(value) || '';
    if (typeof owner.reasonLabel === 'function') return owner.reasonLabel(value) || '';
    return '';
  }
  function auditReadableText(value) {
    var owner = auditMappingOwner();
    if (typeof owner.readableText === 'function') return owner.readableText(value) || '';
    var text = String(value == null ? '' : value).trim();
    return /^[a-z0-9]+(?:[_.:-][a-z0-9]+)*(?:成功|失败|错误|拒绝|阻止|超时)?$/i.test(text) ? '' : text;
  }
  function auditRecordTitle(record) {
    var owner = auditMappingOwner();
    var value = auditRecord(record, 'action');
    if (typeof owner.title === 'function') return owner.title(value) || auditPick('系统操作', 'System action');
    return auditActionLabel(auditRecordAction(value));
  }
  function normOutcome(outcome, action, severity) {
    var owner = auditMappingOwner();
    var record = { action: action, outcome: outcome, result: outcome, severity: severity, level: severity };
    var mapped = '';
    if (typeof owner.displayResult === 'function') mapped = owner.displayResult(record);
    else if (typeof owner.result === 'function') mapped = owner.result(record);
    else mapped = outcome;
    var key = String(mapped == null ? '' : mapped).trim().toLowerCase();
    if (['success', 'successful', 'successfully', 'ok', 'passed', '通过', '成功'].indexOf(key) >= 0) return 'success';
    if (['failure', 'failed', 'error', 'abnormal', '异常', '不正常', '失败', '错误'].indexOf(key) >= 0) return 'fail';
    if (key === 'timed_out') return 'timeout';
    if (['denied', 'blocked', 'timeout', 'pending', 'cancelled', 'canceled', 'unknown'].indexOf(key) >= 0) return key;
    return key || 'unknown';
  }
  var RES_LABEL = {
    success: '成功', fail: '失败', failure: '失败', denied: '拒绝', blocked: '阻止',
    timeout: '超时', pending: '处理中', cancelled: '已取消', canceled: '已取消', unknown: '未知'
  };
  var SRC_LABEL = { auth: '认证', account: '账户', device: '设备', quality: '画质传输', alas: 'ALAS', system: '系统' };
  var SRC_ICON = { auth: 'key', account: 'user', device: 'smartphone', quality: 'sliders-horizontal', alas: 'bot', system: 'settings' };
  function runtimeEventLabel(value) {
    var owner = auditMappingOwner();
    if (typeof owner.runtimeEventLabel === 'function') {
      return owner.runtimeEventLabel(value) || auditPick('系统运行事件', 'Runtime event');
    }
    return auditPick('系统运行事件', 'Runtime event');
  }
  function sourceOfEntry(entry) {
    var value = entry || {};
    var hay = String((value.logger || '') + ' ' + (value.event_name || '') + ' ' + (value.message || '')).toLowerCase();
    if (hay.indexOf('alas') >= 0) return 'alas';
    if (hay.indexOf('video') >= 0 || hay.indexOf('mirror') >= 0 || hay.indexOf('h264') >= 0 || hay.indexOf('stream') >= 0) return 'quality';
    if (hay.indexOf('device') >= 0 || hay.indexOf('adb') >= 0) return 'device';
    if (hay.indexOf('auth') >= 0 || hay.indexOf('login') >= 0 || hay.indexOf('security') >= 0 || hay.indexOf('csrf') >= 0) return 'auth';
    if (hay.indexOf('user') >= 0 || hay.indexOf('account') >= 0 || hay.indexOf('audit') >= 0) return 'account';
    return 'system';
  }

  function adaptAuditRecord(rec) {
    rec = rec && typeof rec === 'object' ? rec : {};
    var action = auditRecordAction(rec);
    var timestamp = rec.ts != null ? rec.ts : (rec.timestamp != null ? rec.timestamp : (rec.created_at != null ? rec.created_at : rec.createdAt));
    var username = rec.username || rec.user_name || rec.operator || rec.actor_name || rec.actorName || '';
    var reason = rec.reason || rec.error_code || rec.failure_reason || '';
    var outcome = normOutcome(rec.outcome || rec.result || rec.status || rec.outcome_code || rec.result_code, action, rec.severity || rec.level);
    var displayRecord = Object.assign({}, rec, {
      action: action,
      outcome: outcome,
      result: outcome,
      reason: reason,
      username: username,
      isAlert: auditIsAlertRecord(rec)
    });
    var cat = auditCategory(displayRecord);
    var actionLabel = auditRecordTitle(displayRecord);
    var categoryLabel = auditCategoryLabel(displayRecord);
    var reasonLabel = auditReasonLabel(displayRecord);
    var detail = rec.detail || rec.summary || rec.message || '';
    var displayDetail = auditReadableText(detail) || reasonLabel || actionLabel;
    var message = displayDetail;
    var id = rec.id || rec.event_id || rec.eventId || '';
    var raw = '';
    try { raw = JSON.stringify(rec); } catch (e) { raw = String(id || ''); }
    return {
      id: id,
      eventId: rec.event_id || rec.eventId || id,
      time: fmtTs(timestamp),
      ts: timestamp,
      createdAt: fmtTs(timestamp),
      operator: username,
      operatorId: rec.operator_id || username,
      operatorLabel: username || '未认证用户',
      actor: username,
      actorName: username,
      actorRole: rec.actor_role || rec.actorRole || '',
      ip: rec.source_ip || rec.sourceIp || rec.ip || '',
      sourceIp: rec.source_ip || rec.sourceIp || rec.ip || '',
      category: cat,
      cat: cat,
      eventType: cat,
      categoryLabel: categoryLabel,
      catLabel: categoryLabel,
      action: action,
      actionCode: action,
      actionLabel: actionLabel,
      event: rec.event || rec.event_name || action,
      target: rec.target_id || rec.targetId || rec.target || rec.object || rec.resource || '',
      targetId: rec.target_id || rec.targetId || rec.target || '',
      targetType: rec.target_type || rec.targetType || '',
      result: outcome,
      outcome: outcome,
      resultLabel: window.ScrcpyGateDashboard && typeof window.ScrcpyGateDashboard.resultLabel === 'function'
        ? window.ScrcpyGateDashboard.resultLabel(displayRecord)
        : (RES_LABEL[outcome] || outcome),
      level: normalizeLogLevel(rec.severity || rec.level),
      severity: rec.severity || rec.level || 'info',
      reason: reason,
      reasonLabel: reasonLabel,
      detail: rec.detail || '',
      displayDetail: displayDetail,
      message: message || actionLabel,
      desc: message || actionLabel,
      sessionId: rec.request_id || rec.requestId || rec.session_id || rec.sessionId || '',
      requestId: rec.request_id || rec.requestId || '',
      userAgent: rec.user_agent || rec.userAgent || '',
      schemaVersion: rec.schema_version || rec.schemaVersion,
      metadata: rec.metadata && typeof rec.metadata === 'object' ? rec.metadata : {},
      sequenceId: rec.sequence_id || rec.sequenceId || rec.id,
      previousHash: rec.prev_hash || rec.previous_hash || rec.previousHash || '',
      eventHash: rec.event_hash || rec.eventHash || '',
      dedupeKey: rec.dedupe_key || rec.dedupeKey || '',
      raw: raw,
      isAlert: auditIsAlertRecord(displayRecord)
    };
  }

  function adaptRuntimeEntry(e) {
    var attrs = e.attributes || {};
    var source = sourceOfEntry(e);
    var message = auditReadableText(e.message || '');
    var eventLabel = runtimeEventLabel(e.event_name || e.event || '');
    var summary = message || eventLabel;
    var raw = e.raw || e.message || '';
    var deviceVal = attrs.device_id || attrs.device || attrs.deviceId || '';
    var userVal = attrs.username || attrs.user || attrs.user_id || '';
    return {
      time: fmtTs(e.timestamp),
      timestamp: e.timestamp,
      level: normalizeLogLevel(e.severity),
      severity: e.severity,
      source: source,
      sourceLabel: SRC_LABEL[source] || source,
      sourceIcon: SRC_ICON[source] || 'file-text',
      device: deviceVal ? String(deviceVal) : 'none',
      deviceId: deviceVal ? String(deviceVal) : 'none',
      deviceLabel: deviceVal ? String(deviceVal) : '无设备',
      user: userVal ? String(userVal) : 'none',
      userId: userVal ? String(userVal) : 'none',
      userLabel: userVal ? String(userVal) : '无用户',
      ip: attrs.ip || attrs.client_ip || '—',
      sessionId: attrs.session || attrs.session_id || '—',
      eventId: e.request_id || e.event_name || '—',
      summary: summary || '—',
      message: message || summary,
      eventLabel: eventLabel,
      event: e.event_name,
      raw: raw || '—'
    };
  }

  /* ---------------- 画质 ---------------- */

  function bpsToMbps(bps) { return Math.round((Number(bps) || 0) / 100000) / 10; }
  function profileWidth(maxSize) { return Number(maxSize) || 1280; }
  function profileHeight(maxSize) { return Math.round(profileWidth(maxSize) * 9 / 16); }
  // Tier labels describe the configured cap, not the actual encoded dimensions.
  function profileLabel(maxSize) {
    var edge = profileWidth(maxSize);
    for (var i = 0; i < RESOLUTION_CAPS.length; i++) {
      if (RESOLUTION_CAPS[i].value === edge) return RESOLUTION_CAPS[i].label;
    }
    return '长边上限 ' + edge + 'px';
  }
  function profileDisplayName(profile, details) {
    var key = String(profile || '').trim();
    var labels = { grid: '宫格预览', smooth: '流畅', balanced: '均衡', sharp: '高清', low_latency: '低延迟' };
    if (details && details.label) return String(details.label);
    if (labels[key]) return labels[key];
    if (!key || key === 'custom') return '自定义';
    if (key.indexOf('custom_') === 0) {
      var spec = details || {};
      var size = Number(spec.max_size || 0);
      var fps = Number(spec.max_fps || 0);
      if (size && fps) return '自定义 ' + profileLabel(size) + ' · ' + fps + 'fps';
      return '自定义预设';
    }
    return key;
  }
  function resModeOf(maxSize) {
    var w = profileWidth(maxSize);
    return w + 'x' + Math.round(w * 9 / 16);
  }
  function targetVideoMbps(video) {
    var encoder = video && video.encoder;
    var bits = Number(encoder && encoder.bitrate != null ? encoder.bitrate : video && video.video_bit_rate);
    return Number.isFinite(bits) && bits > 0 ? bits / 1000000 : null;
  }
  function adaptQuality(video) {
    if (!video) return null;
    var targetMbps = targetVideoMbps(video);
    return {
      name: profileDisplayName(video.profile, video),
      id: video.profile || '',
      encoder: video.encoder || null,
      autoBudgetObservedUs: video.auto_budget_observed_us,
      autoBudgetEpoch: video.auto_budget_epoch,
      targetMbps: targetMbps,
      requestedMbps: Number(video.video_bit_rate) / 1000000,
      requestedSize: Number(video.max_size),
      requestedFps: Number(video.max_fps),
      meta: profileLabel(video.encoder && video.encoder.max_size || video.max_size) + ' · ' +
        (targetMbps === null ? '—' : targetMbps + ' Mbps')
    };
  }
  function streamModeToPage(mode) {
    if (mode === 'protocol') return 'protocol';
    if (mode === 'legacy') return 'legacy';
    return 'rawV2';
  }
  function pageModeToServer(mode) {
    if (mode === 'protocol') return 'protocol';
    if (mode === 'legacy') return 'legacy';
    return 'raw';
  }
  function bandwidthTierDefaults() {
    return [
      { key: '2mbps', label: '2 Mbps', description: '低带宽 · 流畅优先' },
      { key: '5mbps', label: '5 Mbps', description: '均衡 · 推荐' },
      { key: '10mbps', label: '10 Mbps', description: '高清 · 更高码率' },
      { key: '20mbps', label: '20 Mbps', description: '超清 · 最高画质' }
    ];
  }

  // 管理端与工作台都使用 Go 返回的同一份预设目录。
  function presetItems(catalog) {
    return catalog.map(row => ({
      id: row.id,
      presetId: row.id,
      name: row.display_name,
      displayName: row.display_name,
      width: row.width,
      height: row.height,
      fps: row.fps,
      bitrate: row.bitrate_mbps,
      builtin: row.builtin,
      readonly: row.readonly,
      system: row.builtin,
      editable: row.editable,
      fullscreenOnly: row.fullscreen_only,
      projectionAllowed: row.projection_allowed,
      fullscreenAllowed: row.fullscreen_allowed,
      enabled: row.enabled,
      maxRes: 'none'
    }));
  }

  // 读取与保存共用完整的画质响应。
  function buildQualityPayload(prefs) {
    if (!prefs || !Array.isArray(prefs.preset_catalog)) throw new Error('数据服务不可用，请刷新页面');
    var defaults = prefs.defaults || prefs.effective || {};
    var effective = prefs.effective || prefs.preferences || defaults;
    var emergencyPreset = prefs.emergency_preset || prefs.emergencyPreset || null;
    var usingEmergency = prefs.using_emergency_preset === true
      || prefs.usingEmergencyPreset === true
      || String(defaults.profile || '').toLowerCase() === 'emergency'
      || String(effective.profile || '').toLowerCase() === 'emergency';
    var viewerStop = normalizedViewerStopSettings(prefs);
    adoptViewerStopSettings(viewerStop);
    var defaultPreset = prefs.default_preset_id || prefs.default_preset || '';
    var maxSize = Number(effective.max_size) || 1280;
    var fps = Number(effective.max_fps) || 30;
    var enabledModes = prefs.enabled_stream_modes || ['raw'];
    if (!Array.isArray(enabledModes)) {
      enabledModes = String(enabledModes || 'raw').split(',').map(function (mode) { return mode.trim(); }).filter(Boolean);
    }
    var rawV2Enabled = enabledModes.indexOf('raw') >= 0;
    var protocolEnabled = enabledModes.indexOf('protocol') >= 0;
    var legacyEnabled = enabledModes.indexOf('legacy') >= 0;
    var selected = effective.profile || '';
    // Emergency is a runtime-only fallback and must never look like a
    // selectable preset in the management editor.
    if (selected === 'custom' || selected === 'auto' || String(selected).toLowerCase() === 'emergency') selected = '';
    var sessionMinutes = parseInt(prefs.max_session_minutes, 10);
    if (isNaN(sessionMinutes) || sessionMinutes < 0) sessionMinutes = 0;
    // 显示单位：整小时用小时档，其余用分钟档，保证回显与保存往返一致。
    var sessionValue = sessionMinutes;
    var sessionUnit = 'min';
    if (sessionMinutes > 0 && sessionMinutes % 60 === 0) {
      sessionValue = sessionMinutes / 60;
      sessionUnit = 'h';
    }
    var config = {
      resMode: resModeOf(maxSize),
      customW: profileWidth(maxSize),
      customH: profileHeight(maxSize),
      fps: fps,
      bitrate: bpsToMbps(effective.video_bit_rate),
      rawV2: rawV2Enabled,
      protoAvail: protocolEnabled,
      legacyAvail: legacyEnabled,
      defaultMode: streamModeToPage(effective.scrcpy_stream_mode || 'raw'),
      fullscreenQuality: prefs.fullscreen_profile || '',
      defaultPreset: defaultPreset,
      viewer_focus_enabled: viewerStop.viewer_focus_enabled,
      viewer_focus_grace_seconds: viewerStop.viewer_focus_grace_seconds,
      viewer_focus_timeout_seconds: viewerStop.viewer_focus_timeout_seconds,
      viewer_focus_reset_seconds: viewerStop.viewer_focus_reset_seconds,
      viewer_idle_minutes: viewerStop.viewer_idle_minutes,
      control_idle_minutes: viewerStop.control_idle_minutes,
      viewer_warning_seconds: viewerStop.viewer_warning_seconds,
      viewer_grid_idle_enabled: viewerStop.viewer_grid_idle_enabled,
      viewer_control_renew_enabled: viewerStop.viewer_control_renew_enabled,
      sessionLimitH: String(sessionValue),
      sessionLimitUnit: sessionUnit,
      viewerHiddenStopEnabled: viewerStop.viewer_hidden_stop_enabled,
      viewerHiddenStopMin: viewerStop.viewer_hidden_stop_minutes,
      viewerBlurStopEnabled: viewerStop.viewer_blur_stop_enabled,
      viewerBlurStopMin: viewerStop.viewer_blur_stop_minutes,
      viewerStopSettingsSynced: viewerStop.viewer_stop_settings_synced
    };
    var items = presetItems(prefs.preset_catalog);
    var configuredSelected = prefs.selected_preset_id || prefs.selectedPresetId || '';
    if (configuredSelected && items.some(function (item) { return item.id === String(configuredSelected); })) selected = String(configuredSelected);
    var selectedItem = items.filter(function (item) { return item.id === selected; })[0];
    if (selectedItem) {
      config.resMode = String(selectedItem.width) + 'x' + String(selectedItem.height);
      config.customW = selectedItem.width;
      config.customH = selectedItem.height;
      config.fps = selectedItem.fps;
      config.bitrate = selectedItem.bitrate;
    }
    return {
      limits: prefs.limits || {},
      presets: { items: items },
      builtinPresets: items.filter(function (p) { return p.builtin; }),
      customPresets: items.filter(function (p) { return !p.builtin; }),
      config: config,
      settings: config,
      params: config,
      selectedPresetId: selected,
      presetId: selected,
      rawV2: rawV2Enabled,
      protoAvail: protocolEnabled,
      legacyAvail: legacyEnabled,
      defaultMode: streamModeToPage(effective.scrcpy_stream_mode || 'raw'),
      fullscreenQuality: prefs.fullscreen_profile || '',
      defaultPreset: defaultPreset,
      default_preset: defaultPreset,
      default_preset_id: defaultPreset,
      enabled_presets: Array.isArray(prefs.enabled_presets) ? prefs.enabled_presets.slice() : BUILTIN_PRESETS.slice(),
      bandwidth_preset: prefs.bandwidth_preset || '',
      bandwidth_profile: prefs.bandwidth_profile || null,
      bandwidth_profile_id: prefs.bandwidth_profile_id || '',
      max_size_limit: Number(prefs.max_size_limit || 1920),
      min_preset_max_size: prefs.min_preset_max_size,
      viewer_hidden_stop_enabled: viewerStop.viewer_hidden_stop_enabled,
      viewer_hidden_stop_minutes: viewerStop.viewer_hidden_stop_minutes,
      viewer_blur_stop_enabled: viewerStop.viewer_blur_stop_enabled,
      viewer_blur_stop_minutes: viewerStop.viewer_blur_stop_minutes,
      viewer_stop_settings_synced: viewerStop.viewer_stop_settings_synced,
      bandwidth_presets: prefs.bandwidth_presets || bandwidthTierDefaults(),
      // 带宽档位对应的内置预设目标值(后端 BANDWIDTH_RECOMMENDATIONS),供保存前的确认框预览。
      bandwidth_recommendations: prefs.bandwidth_recommendations || {},
      resolution_cap_options: prefs.resolution_cap_options || RESOLUTION_CAPS,
      using_emergency_preset: usingEmergency,
      usingEmergencyPreset: usingEmergency,
      emergency_preset: emergencyPreset,
      emergencyPreset: emergencyPreset
    };
  }

  /* ---------------- 设备/会话 ---------------- */

  // Group for filters, tri-state availability for controls, precise label for display.
  function deviceConnection(d) {
    var raw = String(d.adb_state || d.state || d.status_label || d.status || 'unknown').trim().toLowerCase();
    function result(status, label) {
      var pending = status === 'connecting' || status === 'unknown';
      return { status: status, online: pending ? null : status === 'online', connectionLabel: label };
    }
    if (d.enabled === false || raw === 'disabled') return result('disabled', '已禁用');
    if (['device', 'connected', 'online', 'ready'].includes(raw)) return result('online', '在线');
    if (['checking', 'connecting'].includes(raw)) return result('connecting', '检查中');
    if (['network_unreachable', 'unreachable', 'timeout'].includes(raw)) return result('offline', '网络不可达');
    if (['disconnected', 'offline', 'missing'].includes(raw)) return result('offline', '离线');
    if (raw === 'unauthorized') return result('check-fail', '等待设备授权');
    if (raw === 'unknown' && !d.last_checked_at && !d.last_error) return result('unknown', '未检查');
    return result('check-fail', '检测失败');
  }
  function lockUsername(sess) {
    var lock = sess && sess.control_lock;
    return lock && lock.username ? lock.username : '';
  }
  function adaptDevice(d, adminById, liveViewerMap, alasByDevice) {
    var sess = d.session || null;
    var admin = adminById ? (adminById[d.id] || adminById[d.device_id] || null) : null;
    var lockUser = lockUsername(sess);
    var latency = d.latency_ms;
    var adb = (admin && (admin.address || admin.adb)) || d.address || d.adb || '';
    var publicId = d.public_id || d.id || d.device_id;
    var alasBinding = alasByDevice && (alasByDevice[publicId] || alasByDevice[d.id] || alasByDevice[d.device_id]);
    var video = sess && sess.video ? sess.video : null;
    var quality = adaptQuality(video);
    var watchSessions = [];
    var liveViewers = liveViewerMap && (liveViewerMap[d.id] || liveViewerMap[d.device_id]) || [];
    if (liveViewers.length) {
      watchSessions = liveViewers.map(function (viewer) {
        return {
          role: viewer.has_control ? 'control' : 'watch',
          name: viewer.username || '—',
          client: viewer.client_id || '—',
          since: fmtTs(viewer.connected_at),
          latency: latency,
          drops: Number(viewer.drops || 0)
        };
      });
    }
    if (sess && !liveViewers.length) {
      var clients = Number(sess.clients) || 0;
      if (lockUser) {
        watchSessions.push({ role: 'control', name: lockUser, client: '—', since: fmtTs(sess.control_lock.acquired_at), latency: latency });
      }
      var watchers = Math.max(0, clients - (lockUser ? 1 : 0));
      for (var i = 0; i < watchers; i++) {
        watchSessions.push({ role: 'watch', name: '观看端 ' + (i + 1), client: '—', since: '—', latency: latency });
      }
    }
    var out = {
      id: d.id,
      device_id: d.device_id || d.id,
      name: d.name || d.display_name || 'Device',
      displayName: d.display_name || d.name,
      enabled: d.enabled !== false,
      ...deviceConnection(d),
      rtcAvailable: d.rtc_available === true,
      adb: adb,
      codec: (admin && admin.codec) || d.codec || null,
      address: adb,
      latency: latency,
      heartbeat: fmtTs(d.last_seen_at || d.last_checked_at),
      viewers: sess ? (Number(sess.clients) || 0) : 0,
      viewerCount: sess ? (Number(sess.clients) || 0) : 0,
      controller: lockUser || null,
      controllerName: lockUser || null,
      streaming: !!(sess && sess.running),
      mirroring: !!(sess && sess.running),
      permission: d.can_view !== false,
      noPermission: d.can_view === false,
      sessions: watchSessions,
      quality: quality,
      alasCfg: alasBinding ? alasBinding.config_name : null,
      alasConfig: alasBinding ? alasBinding.config_name : null,
      alasStatus: alasBinding ? '已关联' : '未加载',
      lastError: admin ? (admin.last_error || '') : String(d.last_error || ''),
      lastOfflineReason: null,
      // 控制权限与 ADB 细节在无 admin 映射时也带上（仪表盘的设备行要用）：
      // 只读设备与离线原因原本在快照路径上会被丢掉。
      canControl: d.can_control !== false,
      viewOnly: d.can_control === false,
      adbDetail: admin ? (admin.adb_detail || '') : String(d.adb_detail || '')
    };
    if (admin) {
      out.internalId = admin.id;
    }
    return out;
  }

  function mergeDevicePayload(payload, adminResults) {
      payload = payload || {};
      adminResults = adminResults || [];
      var hasSnakeVisibility = Object.prototype.hasOwnProperty.call(payload, 'workbench_alas_visible');
      var hasCamelVisibility = Object.prototype.hasOwnProperty.call(payload, 'workbenchAlasVisible');
      if (hasSnakeVisibility || hasCamelVisibility) {
        var rawVisibility = hasSnakeVisibility ? payload.workbench_alas_visible : payload.workbenchAlasVisible;
        var nextVisibility = settingBoolean(rawVisibility, true);
        if (nextVisibility !== state.workbenchAlasVisible) {
          state.workbenchAlasVisible = nextVisibility;
          try {
            window.dispatchEvent(new CustomEvent('scrcpygate:workbench-alas-visibility', {
              detail: { visible: state.workbenchAlasVisible }
            }));
          } catch (error) {}
        }
      }
      try {
        state.alasEnabled = payload.alas_enabled !== false;
        window.dispatchEvent(new CustomEvent('scrcpygate:workbench-alas-availability', {
          detail: { enabled: state.alasEnabled }
        }));
      } catch (error) {}
      var devices = payload.devices || [];
      var sessions = payload.sessions || {};
      var hasSnakeFeatures = Object.prototype.hasOwnProperty.call(payload, 'workbench_features');
      var hasCamelFeatures = Object.prototype.hasOwnProperty.call(payload, 'workbenchFeatures');
      var hasSnakeLayout = Object.prototype.hasOwnProperty.call(payload, 'workbench_layout');
      var hasCamelLayout = Object.prototype.hasOwnProperty.call(payload, 'workbenchLayout');
      if (hasSnakeFeatures || hasCamelFeatures || hasSnakeLayout || hasCamelLayout) {
        var nextFeatures = state.workbenchFeatures;
        if (hasSnakeFeatures || hasCamelFeatures) {
          var rawFeatures = hasSnakeFeatures ? payload.workbench_features : payload.workbenchFeatures;
          nextFeatures = workbenchFeatureFlags(rawFeatures);
        }
        var nextLayout = state.workbenchLayout;
        if (hasSnakeLayout || hasCamelLayout) {
          var rawLayout = hasSnakeLayout ? payload.workbench_layout : payload.workbenchLayout;
          nextLayout = workbenchMenuLayout(rawLayout);
        }
        if (!sameFeatureFlags(nextFeatures, state.workbenchFeatures) || !sameWorkbenchLayout(nextLayout, state.workbenchLayout)) {
          state.workbenchFeatures = nextFeatures;
          state.workbenchLayout = nextLayout;
          try {
            window.dispatchEvent(new CustomEvent('scrcpygate:workbench-features', {
              detail: { features: state.workbenchFeatures, layout: state.workbenchLayout }
            }));
          } catch (error) {}
        }
      }
      var adminList = (adminResults[0] && adminResults[0].devices) || [];
      var alasAssignments = (adminResults[2] && (adminResults[2].assignments || adminResults[2].bindings)) || [];
      var liveViewerMap = {};
      ((adminResults[1] && (adminResults[1].sessions || adminResults[1].items)) || []).forEach(function (viewer) {
        var key = String(viewer.device_id || '');
        if (!key) return;
        if (!liveViewerMap[key]) liveViewerMap[key] = [];
        liveViewerMap[key].push(viewer);
      });
      var adminById = {};
      var refMap = {};
      adminList.forEach(function (ad) {
        var internalId = ad.id || ad.device_id;
        var publicId = ad.public_id || internalId;
        adminById[internalId] = ad;
        adminById[publicId] = ad;
        var ref = {
          publicId: publicId,
          internalId: internalId,
          address: ad.address || ad.adb || '',
          name: ad.name || ad.display_name || ''
        };
        refMap[internalId] = ref;
        refMap[publicId] = ref;
      });
      var alasByDevice = {};
      alasAssignments.forEach(function (binding) {
        var key = String(binding.device_id || '');
        if (!key || alasByDevice[key]) return;
        alasByDevice[key] = binding;
      });
      state.adminDeviceCache = adminList;
      var list = devices.map(function (d) {
        var merged = Object.assign({}, d, { session: sessions[d.id] || sessions[d.device_id] || null });
        return adaptDevice(merged, adminById, liveViewerMap, alasByDevice);
      });
      var nameMap = {};
      list.forEach(function (adapted) {
        var ref = refMap[adapted.id] || refMap[adapted.device_id];
        if (!adapted.name || !ref || nameMap[adapted.name]) return;
        nameMap[adapted.name] = ref;
      });
      state.deviceNameMap = nameMap;
      state.deviceRefMap = refMap;
      state.publicDevices = list;
      state.publicDevicesStale = false;
      state.publicDevicesStaleAt = 0;
      return list;
  }

  function fetchDevicesEnriched(baseOnly, options) {
    // One snapshot is the normal path. The old three-request enrichment remains
    // a compatibility fallback only for older deployments that return 404/405.
    var current = window.ScrcpyGateSession && window.ScrcpyGateSession.current && window.ScrcpyGateSession.current();
    var knownRole = state.userRole || (current && (current.roleKey === 'admin' || current.role === '管理员' || current.isAdmin === true ? 'admin' : 'user'));
    options = options || {};
    function readDevices(path) {
      return apiRequest(path, { cache: options.cache, force: options.force });
    }
    var snapshot = readDevices('/api/workbench/snapshot').then(function (payload) {
      // The snapshot is authoritative on a cold load. Reading the session
      // cache before it resolves used to hide the admin supplement on the
      // first render and then force a second refresh to recover it.
      var snapshotUser = payload && payload.user || {};
      var snapshotRole = snapshotUser.role === 'admin' || snapshotUser.is_admin === true ? 'admin' : 'user';
      state.userRole = snapshotRole;
      var adminResults = snapshotRole === 'admin' ? [
        { devices: payload.admin_devices || [] },
        { sessions: payload.admin_sessions || [] },
        { assignments: payload.alas_assignments || [] }
      ] : [{ devices: [] }, { sessions: [] }, { assignments: [] }];
      return mergeDevicePayload(payload, adminResults);
    });
    return snapshot.catch(function (error) {
      var status = httpStatus(error);
      if (status === 429 || status === 444 || (error && (error.code === 'EDGE_CHALLENGE' || error.code === 'WAF_BLOCKED'))) {
        // A gateway rejection must not fan out into more requests. Keep the
        // last-shaped public device list and let the next bounded refresh retry.
        state.publicDevicesStale = true;
        state.publicDevicesStaleAt = Date.now();
        return Promise.resolve(state.publicDevices.slice());
      }
      if (status && status !== 404 && status !== 405) throw error;
      var emptyAdminSupplement = function () { return [{ devices: [] }, { sessions: [] }, { assignments: [] }]; };
      var loadAdminSupplement = function () {
        return Promise.all([
          readDevices('/api/admin/devices').catch(function () { return { devices: [] }; }),
          readDevices('/api/admin/sessions').catch(function () { return { sessions: [] }; }),
          readDevices('/api/admin/alas/permissions').catch(function () { return { assignments: [] }; })
        ]);
      };
      var adminSupplement = function () {
        if (baseOnly || knownRole === 'user') return Promise.resolve(emptyAdminSupplement());
        if (knownRole === 'admin') return loadAdminSupplement();
        return apiGet('/api/me').then(function (me) {
          var user = me && me.user || {};
          state.userRole = user.role === 'admin' ? 'admin' : 'user';
          return state.userRole === 'admin' ? loadAdminSupplement() : emptyAdminSupplement();
        }).catch(function () { return emptyAdminSupplement(); });
      };
      return Promise.all([readDevices('/api/devices'), adminSupplement()]).then(function (results) {
        return mergeDevicePayload(results[0], results[1]);
      });
    });
  }

  /* ---------------- 用户 ---------------- */

  function userStatusOf(u) {
    // 先按服务端 expiration_state 判定：到期账户的 is_active 也是 false，
    // 若先看 is_active，已到期会被误标成「已停用」（剩余天数胶囊也会从「已到期」变成「0 天」）。
    if (u.expiration_state === 'disabled') return 'disabled';
    if (u.expiration_state === 'expired') return 'expired';
    if (u.expiration_state === 'expiring') return 'expiring';
    if (u.is_active === false) return 'disabled';
    return 'normal';
  }

  function fetchUsersEnriched() {
    return Promise.all([
      apiGet('/api/admin/users'),
      apiGet('/api/admin/permissions'),
      apiGet('/api/admin/alas/permissions'),
      apiGet('/api/devices'),
      apiGet('/api/admin/alas/configs')
    ]).then(function (results) {
      var usersPayload = results[0];
      var permPayload = results[1];
      var alasPayload = results[2];
      var devPayload = results[3];
      var perms = permPayload.permissions || [];
      var permDevices = permPayload.devices || [];
      var bindings = alasPayload.assignments || [];
      var publicDevices = devPayload.devices || [];
      var configCatalogPayload = results[4] || {};
      var nameMap = {};
      var refMap = {};
      permDevices.forEach(function (ad) {
        var internalId = ad.id || ad.device_id;
        var publicId = ad.public_id || internalId;
        var name = ad.name || ad.display_name || String(publicId);
        nameMap[name] = { internalId: internalId, publicId: publicId };
        var ref = { internalId: internalId, publicId: publicId, address: ad.address || '', name: name };
        refMap[internalId] = ref;
        refMap[publicId] = ref;
      });
      // Public device payloads intentionally hide the internal ID. Do not join
      // them by display name: duplicate device names are valid and must never
      // change which ADB target a management action affects.
      state.deviceNameMap = nameMap;
      state.deviceRefMap = refMap;
      var deviceCatalog = permDevices.map(function (d) {
        var internalId = d.id || d.device_id;
        var publicId = d.public_id || (refMap[internalId] && refMap[internalId].publicId) || internalId;
        return {
          id: publicId,
          name: d.name || d.display_name || String(publicId),
          model: '—',
          ...deviceConnection(d)
        };
      });
      var configNames = Array.isArray(configCatalogPayload.configs) ? configCatalogPayload.configs.slice() : [];
      bindings.forEach(function (binding) {
        if (configNames.indexOf(binding.config_name) < 0) configNames.push(binding.config_name);
      });
      var configCatalog = configNames.map(function (name) {
        return { id: String(name), name: String(name), online: true };
      });
      var users = (usersPayload.users || []).map(function (u) {
        var deviceIds = null;
        var devices = [];
        var devicePermissions = null;
        if (u.role !== 'admin') {
          deviceIds = [];
          devicePermissions = [];
          perms.forEach(function (p) {
            if (p.username !== u.username || !p.can_view) return;
            var ref = refMap[p.device_id] || refMap[p.public_device_id] || null;
            var publicId = p.public_device_id || (ref && ref.publicId) || p.device_id;
            var matchedName = ref && ref.name;
            if (deviceIds.indexOf(publicId) < 0) deviceIds.push(publicId);
            devices.push({ id: publicId, name: matchedName || String(p.device_id), model: '—', online: null });
            devicePermissions.push({ deviceId: publicId, canView: true, canControl: !!p.can_control });
          });
        }
        var configIds = null;
        var configs = [];
        if (u.role !== 'admin') {
          configIds = [];
          bindings.forEach(function (b) {
            if (b.username !== u.username) return;
            if (configIds.indexOf(b.config_name) < 0) configIds.push(b.config_name);
            configs.push({
              id: b.config_name,
              name: b.config_name,
              online: b.can_run === true,
              // 用户页「编辑」里的 ALAS 关联要能回读当前绑的设备与权限。
              deviceId: String(b.device_id || ''),
              canRun: b.can_run === true,
              canEdit: !!b.can_edit,
              isDefault: !!b.is_default
            });
          });
        }
        return {
          id: u.username,
          username: u.username,
          qq: u.qq || '',
          name: u.username,
          displayName: u.username,
          role: u.role,
          enabled: u.enabled !== false,
          passwordReminderPending: settingBoolean(u.password_reminder_pending, false),
          mustChangePassword: settingBoolean(u.must_change_password, false),
          /* 服务端下发的是 0/1（或字符串 "0"/"false"），统一折算成布尔再给页面，
             否则 `0 !== false` 会把「隐藏 ALAS」当成开启。 */
          alasVisible: settingBoolean(
            u.alas_visible !== undefined ? u.alas_visible : u.alasVisible,
            true
          ),
          status: userStatusOf(u),
          expiry: dateStr(u.expires_at),
          expiresAt: dateStr(u.expires_at),
          expirationState: u.expiration_state || 'permanent',
          remainingSeconds: u.remaining_seconds == null ? null : Number(u.remaining_seconds),
          /* 与 users-page.js 的编辑弹窗（expiryDayIndex - todayDayIndex）同一套日历日口径 */
          remainingDays: u.expires_at == null ? null : calendarDaysUntil(u.expires_at),
          lastLoginAt: u.last_login_at || null,
          lastLoginIp: u.last_login_ip || '',
          deviceIds: deviceIds,
          devicePermissions: devicePermissions,
          configIds: configIds,
          devices: devices,
          configs: configs
        };
      });
      return { items: users, users: users, devices: deviceCatalog, configs: configCatalog, total: users.length };
    });
  }

  /* ---------------- 日志 ---------------- */

  function adaptAuditList(payload) {
    // 兼容后端按时间正序返回单页的历史契约；界面与游标追加统一保持最新事件优先。
    payload = payload && typeof payload === 'object' ? payload : {};
    var serverLogs = (payload.logs || []).slice().reverse();
    if (!serverLogs.length && Array.isArray(payload.audits)) serverLogs = payload.audits.slice().reverse();
    if (!serverLogs.length && Array.isArray(payload.items)) serverLogs = payload.items.slice().reverse();
    var pageInfo = payload.page || payload.pagination || {};
    var filtered = serverLogs.map(adaptAuditRecord);
    var actors = {};
    filtered.forEach(function (a) {
      if (a.operator && !actors[a.operator]) actors[a.operator] = { id: a.operator, username: a.operator };
    });
    return {
      audits: filtered,
      logs: filtered,
      total: pageInfo.total,
      totalAll: filtered.length,
      hasMore: !!pageInfo.has_more,
      nextCursor: pageInfo.next_cursor,
      facets: payload.facets || { actors: Object.keys(actors).map(function (k) { return actors[k]; }) },
      updatedAt: new Date().toLocaleString()
    };
  }

  function adaptRuntimeLogs(payload, query, offset, limit) {
    var entries = payload.entries || [];
    var meta = payload.meta || {};
    var bounds = timeRangeBounds(query.timeRange, query.from, query.to);
    var filtered = entries.slice().reverse()
      .map(adaptRuntimeEntry)
      .filter(function (e) {
        if (!withinTimeBounds(e.timestamp, bounds)) return false;
        if (query.q && !hasText(e.summary + ' ' + e.raw + ' ' + e.source, query.q)) return false;
        if (query.severity && query.severity !== 'all' && e.level !== normalizeLogLevel(query.severity)) return false;
        if (query.source && query.source !== 'all' && e.source !== query.source) return false;
        if (query.device && query.device !== 'all' && String(e.device) !== String(query.device)) return false;
        if (query.user && query.user !== 'all' && String(e.user) !== String(query.user)) return false;
        return true;
      });
    var slice = filtered.slice(offset || 0, (offset || 0) + (limit || 40));
    var devices = {};
    var users = {};
    filtered.forEach(function (e) {
      if (e.deviceId && e.deviceId !== 'none' && !devices[e.deviceId]) devices[e.deviceId] = { id: e.deviceId, name: e.deviceLabel };
      if (e.userId && e.userId !== 'none' && !users[e.userId]) users[e.userId] = { id: e.userId, username: e.userLabel };
    });
    var serverFacets = meta.facets || payload.facets || {};
    function mergeFacet(local, remote, labelKey) {
      var merged = {};
      (remote || []).forEach(function (item) {
        if (!item || item.id == null) return;
        var id = String(item.id);
        merged[id] = { id: id, count: Number(item.count) || 0 };
        merged[id][labelKey] = item[labelKey] || item.name || item.username || id;
      });
      (local || []).forEach(function (item) {
        if (!item || item.id == null) return;
        var id = String(item.id);
        if (!merged[id]) merged[id] = item;
      });
      return Object.keys(merged).map(function (key) { return merged[key]; });
    }
    return {
      logs: slice,
      matched: filtered,
      fileId: meta.file_id,
      nextEnd: meta.next_end,
      total: filtered.length,
      totalAll: meta.returned_entries != null ? meta.returned_entries : filtered.length,
      logsTotal: meta.returned_entries != null ? meta.returned_entries : filtered.length,
      hasMore: (offset || 0) + slice.length < filtered.length,
      facets: {
        devices: mergeFacet(Object.keys(devices).map(function (k) { return devices[k]; }), serverFacets.devices, 'name'),
        users: mergeFacet(Object.keys(users).map(function (k) { return users[k]; }), serverFacets.users, 'username'),
        loggers: serverFacets.loggers || [],
        events: serverFacets.events || []
      },
      updatedAt: new Date().toLocaleString()
    };
  }

  /* ---------------- ALAS ---------------- */

  function settingBoolean(value, fallback) {
    if (value === undefined || value === null) return fallback !== false;
    if (typeof value === 'string') {
      var normalized = value.trim().toLowerCase();
      if (!normalized) return false;
      return ['false', '0', 'off', 'no', 'disabled'].indexOf(normalized) < 0;
    }
    return value !== false && value !== 0;
  }

  // 投屏管理下发的工作台功能开关：只接受布尔值，未知键忽略，
  // 缺失键一律视为启用（后端同样是「缺省即启用」）。
  function workbenchFeatureFlags(raw) {
    if (!raw || typeof raw !== 'object') return {};
    var flags = {};
    Object.keys(raw).forEach(function (key) {
      var value = raw[key];
      if (typeof value === 'boolean') flags[key] = value;
      else if (typeof value === 'string' || typeof value === 'number') flags[key] = settingBoolean(value, true);
    });
    return flags;
  }

  function sameFeatureFlags(a, b) {
    var left = a || {};
    var right = b || {};
    var leftKeys = Object.keys(left);
    var rightKeys = Object.keys(right);
    if (leftKeys.length !== rightKeys.length) return false;
    for (var i = 0; i < leftKeys.length; i += 1) {
      if (left[leftKeys[i]] !== right[leftKeys[i]]) return false;
    }
    return true;
  }

  // 底部菜单编排（一级 / 二级 + 顺序）：只接受字符串数组，未知形状视为未下发。
  function workbenchMenuLayout(raw) {
    if (!raw || typeof raw !== 'object') return null;
    var toList = function (value) {
      if (!Array.isArray(value)) return [];
      return value.map(function (item) { return String(item == null ? '' : item).trim(); })
        .filter(function (item) { return !!item; });
    };
    return { level1: toList(raw.level1), level2: toList(raw.level2) };
  }

  function sameWorkbenchLayout(a, b) {
    if (!a || !b) return a === b;
    return JSON.stringify(a.level1 || []) === JSON.stringify(b.level1 || [])
      && JSON.stringify(a.level2 || []) === JSON.stringify(b.level2 || []);
  }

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

  function normalizedViewerStopSettings(payload) {
    var source = payload && payload.data && typeof payload.data === 'object' ? payload.data : (payload || {});
    var value = function (key, fallback) {
      return source[key] === undefined || source[key] === null ? fallback : source[key];
    };
    var boolValue = function (raw, fallback) {
      if (raw === true || raw === false) return raw;
      var text = String(raw == null ? '' : raw).trim().toLowerCase();
      if (text === 'true' || text === '1' || text === 'yes' || text === 'on') return true;
      if (text === 'false' || text === '0' || text === 'no' || text === 'off') return false;
      return fallback;
    };
    var minutesValue = function (raw, fallback) {
      var minutes = Number(raw);
      return isFinite(minutes) && Math.floor(minutes) === minutes && minutes >= 5 && minutes <= 10
        ? minutes : fallback;
    };
    var settings = {
      viewer_focus_enabled: boolValue(value('viewer_focus_enabled', false), false),
      viewer_focus_grace_seconds: Number(value('viewer_focus_grace_seconds', 30)),
      viewer_focus_timeout_seconds: Number(value('viewer_focus_timeout_seconds', 300)),
      viewer_focus_reset_seconds: Number(value('viewer_focus_reset_seconds', 10)),
      viewer_idle_minutes: Number(value('viewer_idle_minutes', 0)),
      control_idle_minutes: Number(value('control_idle_minutes', 0)),
      viewer_warning_seconds: Number(value('viewer_warning_seconds', 60)),
      viewer_grid_idle_enabled: boolValue(value('viewer_grid_idle_enabled', true), true),
      viewer_control_renew_enabled: boolValue(value('viewer_control_renew_enabled', true), true),
      viewer_hidden_stop_enabled: boolValue(value('viewer_hidden_stop_enabled', VIEWER_STOP_DEFAULTS.viewer_hidden_stop_enabled), true),
      viewer_hidden_stop_minutes: minutesValue(value('viewer_hidden_stop_minutes', VIEWER_STOP_DEFAULTS.viewer_hidden_stop_minutes), 5),
      viewer_blur_stop_enabled: boolValue(value('viewer_blur_stop_enabled', VIEWER_STOP_DEFAULTS.viewer_blur_stop_enabled), false),
      viewer_blur_stop_minutes: minutesValue(value('viewer_blur_stop_minutes', VIEWER_STOP_DEFAULTS.viewer_blur_stop_minutes), 5),
      viewer_stop_settings_synced: boolValue(value('viewer_stop_settings_synced', VIEWER_STOP_DEFAULTS.viewer_stop_settings_synced), false)
    };
    if (settings.viewer_stop_settings_synced) {
      settings.viewer_blur_stop_enabled = settings.viewer_hidden_stop_enabled;
      settings.viewer_blur_stop_minutes = settings.viewer_hidden_stop_minutes;
    }
    return settings;
  }

  function adoptViewerStopSettings(payload) {
    if (!payload || typeof payload !== 'object') return;
    var source = payload.viewer_hidden_stop_enabled !== undefined
      ? payload
      : (payload.preferences || payload.settings || payload.data || null);
    if (!source || source.viewer_hidden_stop_enabled === undefined) return;
    state.viewerStopSettings = normalizedViewerStopSettings(source);
    if (state.watchActive && window.ViewerPolicy) window.ViewerPolicy.update(state.viewerStopSettings);
  }

  /* ---------------- 动态端点分发 ---------------- */

  function handlerDevicesList(opts) {
    var query = (opts && opts.query) || {};
    return fetchDevicesEnriched(query.permission === 'watch', opts).then(function (list) {
      if (query.permission === 'watch') {
        list = list.filter(function (d) { return d.permission !== false; });
      }
      return {
        items: list,
        devices: list,
        sessions: list.filter(function (d) { return d.streaming; }),
        stale: state.publicDevicesStale === true,
        stale_at: state.publicDevicesStaleAt || null
      };
    });
  }

  function dashboardAlasRefs(item) {
    if (window.ScrcpyGateDashboardState && typeof window.ScrcpyGateDashboardState.refs === 'function') {
      return window.ScrcpyGateDashboardState.refs(item);
    }
    var values = item ? [
      item.public_id, item.publicId, item.public_device_id, item.publicDeviceId,
      item.device_id, item.deviceId, item.id, item.internal_id, item.internalId
    ] : [];
    var refs = [];
    values.forEach(function (value) {
      var ref = String(value || '').trim();
      if (ref && refs.indexOf(ref) < 0) refs.push(ref);
    });
    return refs;
  }

  function dashboardAlasFalse(value) {
    if (window.ScrcpyGateDashboardState && typeof window.ScrcpyGateDashboardState.falseValue === 'function') {
      return window.ScrcpyGateDashboardState.falseValue(value);
    }
    return value === false || value === 0 || value === '0' || String(value || '').toLowerCase() === 'false';
  }

  function dashboardAlasEntry(item, binding, user) {
    if (window.ScrcpyGateDashboardState && typeof window.ScrcpyGateDashboardState.entry === 'function') {
      return window.ScrcpyGateDashboardState.entry(item, binding, user);
    }
    var userState = String(user && (user.expiration_state || user.status || '') || '').toLowerCase();
    var userInactive = !!user && (
      dashboardAlasFalse(user.enabled) || dashboardAlasFalse(user.is_active) || dashboardAlasFalse(user.isActive) ||
      userState === 'disabled' || userState === 'expired' || userState === 'inactive'
    );
    if (userInactive) {
      var inactiveCode = userState === 'expired' ? 'expired' : 'disabled';
      return { code: inactiveCode, label: inactiveCode === 'expired' ? '已到期' : '已停用', tone: 'none', error: false };
    }
    var raw = String(item && (item.status || item.state || item.status_label || item.statusLabel) || 'unknown').trim().toLowerCase();
    var aliases = {
      '运行中': 'running', '在线': 'connected', '已连接': 'connected',
      '已停止': 'stopped', '已停用': 'disabled', '已到期': 'expired',
      '未配置': 'unconfigured', '未检查': 'unknown', '异常': 'error',
      '不可达': 'unreachable', 'healthy': 'running', 'ok': 'running',
      'failed': 'error', 'failure': 'error'
    };
    raw = aliases[raw] || raw;
    if (raw === 'idle') raw = 'stopped';
    if (raw === 'online') raw = 'connected';
    var errorStates = ['error', 'partial_error', 'partial', 'disconnected', 'unreachable', 'timeout', 'token_missing', 'token_invalid', 'http_error', 'invalid_config'];
    var neutralStates = ['stopped', 'disabled', 'unconfigured', 'unknown', 'expired'];
    if (errorStates.indexOf(raw) >= 0 || (item && item.ok === false && neutralStates.indexOf(raw) < 0)) {
      var errorCode = raw === 'disconnected' || raw === 'unreachable' || raw === 'timeout' ? 'unreachable' : 'error';
      return { code: errorCode, label: errorCode === 'unreachable' ? '不可达' : '异常', tone: 'error', error: true };
    }
    if (raw === 'running') return { code: 'running', label: '运行中', tone: 'ok', error: false };
    if (raw === 'connected') return { code: 'connected', label: '已连接', tone: 'ok', error: false };
    if (raw === 'stopped') return { code: 'stopped', label: '已停止', tone: 'none', error: false };
    if (raw === 'disabled') return { code: 'disabled', label: '已停用', tone: 'none', error: false };
    if (raw === 'expired') return { code: 'expired', label: '已到期', tone: 'none', error: false };
    if (raw === 'unconfigured') return { code: 'unconfigured', label: '未配置', tone: 'none', error: false };
    return { code: 'unknown', label: '未检查', tone: 'none', error: false };
  }

  function dashboardAlasAggregate(entries, fallback) {
    if (window.ScrcpyGateDashboardState && typeof window.ScrcpyGateDashboardState.aggregate === 'function') {
      return window.ScrcpyGateDashboardState.aggregate(entries, fallback);
    }
    var list = (entries || []).filter(function (entry) { return !!entry; });
    if (!list.length) {
      var fallbackCode = String(fallback || 'unknown').toLowerCase();
      if (fallbackCode === 'unbound') return { code: 'unbound', label: '未关联', tone: 'none', error: false };
      return dashboardAlasEntry({ status: fallbackCode }, null, null);
    }
    var errors = list.filter(function (entry) { return entry.error === true || entry.tone === 'error'; });
    if (errors.length === list.length) {
      var allUnreachable = errors.every(function (entry) { return entry.code === 'unreachable'; });
      return { code: allUnreachable ? 'unreachable' : 'error', label: allUnreachable ? '不可达' : '异常', tone: 'error', error: true };
    }
    if (errors.length) return { code: 'partial_error', label: '部分异常', tone: 'error', error: true };
    if (list.some(function (entry) { return entry.tone === 'ok'; })) {
      return { code: 'running', label: '运行中', tone: 'ok', error: false };
    }
    if (list.every(function (entry) { return entry.code === 'expired'; })) {
      return { code: 'expired', label: '已到期', tone: 'none', error: false };
    }
    if (list.every(function (entry) { return entry.code === 'disabled'; })) {
      return { code: 'disabled', label: '已停用', tone: 'none', error: false };
    }
    if (list.every(function (entry) { return entry.code === 'unconfigured'; })) {
      return { code: 'unconfigured', label: '未配置', tone: 'none', error: false };
    }
    if (list.some(function (entry) { return entry.code === 'unknown'; })) {
      return { code: 'unknown', label: '未检查', tone: 'none', error: false };
    }
    return { code: 'stopped', label: '已停止', tone: 'none', error: false };
  }

  function handlerDashboardOverview(opts) {
    opts = opts || {};
    var query = opts.query || { runtime: '1' };
    return apiRequest('/api/admin/dashboard/snapshot', {
      query: query,
      force: opts.force === true,
      cache: opts.cache
    }).then(function (payload) {
      var sessions = payload.sessions || {};
      var devices = (payload.devices || []).map(function (device) {
        var id = device.id || device.device_id;
        var adapted = adaptDevice(Object.assign({}, device, { session: sessions[id] || device.session || null }), null);
        // The admin snapshot keeps the internal id in `id` and the opaque id in
        // `public_id`; retain both on the adapted row so ALAS bindings can be
        // matched without falling back to a global status.
        adapted.public_id = device.public_id || device.publicId || null;
        adapted.publicId = adapted.public_id;
        return adapted;
      });
      var alas = payload.alas || {};
      var usersByName = {};
      (Array.isArray(payload.users) ? payload.users : []).forEach(function (user) {
        var username = String(user && (user.username || user.user_name) || '').trim();
        if (username) usersByName[username] = user;
      });
      var statusByConfig = Object.create(null);
      var statusItems = Array.isArray(alas.config_statuses) ? alas.config_statuses : [];
      statusItems.forEach(function (item) {
        var config = String(item && (item.config || item.config_name || item.configName) || '').trim();
        if (config) statusByConfig[config] = item;
      });
      var bindingRows = Array.isArray(alas.bindings) && alas.bindings.length ? alas.bindings : alas.assignments;
      var bindings = (Array.isArray(bindingRows) ? bindingRows : []).filter(function (binding) { return !!binding; });
      var bindingByDevice = {};
      var bindingByConfig = Object.create(null);
      bindings.forEach(function (binding) {
        var config = String(binding.config_name || binding.configName || '').trim();
        if (config && !bindingByConfig[config]) bindingByConfig[config] = binding;
        dashboardAlasRefs(binding).forEach(function (deviceId) {
          if (!bindingByDevice[deviceId]) bindingByDevice[deviceId] = [];
          if (bindingByDevice[deviceId].indexOf(binding) < 0) bindingByDevice[deviceId].push(binding);
        });
      });
      var configNames = [];
      var addConfig = function (value) {
        var config = typeof value === 'object' ? value && (value.config || value.config_name || value.configName || value.name) : value;
        config = String(config || '').trim();
        if (config && configNames.indexOf(config) < 0) configNames.push(config);
      };
      (Array.isArray(alas.configs) ? alas.configs : []).forEach(addConfig);
      bindings.forEach(function (binding) { addConfig(binding.config_name || binding.configName); });
      statusItems.forEach(function (item) { addConfig(item); });
      var summaryEntries = configNames.map(function (config) {
        var binding = bindingByConfig[config];
        var item = statusByConfig[config];
        var owner = binding && binding.username || item && item.username;
        return dashboardAlasEntry(item, binding, usersByName[String(owner || '').trim()]);
      });
      var summaryFallback = configNames.length ? null : (alas.status || (alas.configured ? 'unknown' : 'disabled'));
      var summaryState = dashboardAlasAggregate(summaryEntries, summaryFallback);
      // A catalog-level failure is an independent service problem. Keep it in
      // the card summary without applying it to unrelated device rows.
      if (alas.catalog_error && summaryState.tone !== 'error') {
        summaryState = summaryEntries.length
          ? { code: 'partial_error', label: '部分异常', tone: 'error', error: true }
          : dashboardAlasAggregate([], 'error');
      }
      devices = devices.map(function (device) {
        var deviceBindings = [];
        dashboardAlasRefs(device).forEach(function (deviceId) {
          (bindingByDevice[deviceId] || []).forEach(function (binding) {
            if (deviceBindings.indexOf(binding) < 0) deviceBindings.push(binding);
          });
        });
        var deviceEntries = deviceBindings.map(function (binding) {
          var config = String(binding.config_name || binding.configName || '').trim();
          var item = statusByConfig[config];
          var owner = binding.username || item && item.username;
          return dashboardAlasEntry(item, binding, usersByName[String(owner || '').trim()]);
        });
        var deviceState = dashboardAlasAggregate(deviceEntries, deviceBindings.length ? null : 'unbound');
        var next = Object.assign({}, device);
        next.alasStatus = deviceState.label;
        next.alasStatusCode = deviceState.code;
        next.alasStatusTone = deviceState.tone;
        next.alasConfig = deviceBindings.length ? (deviceBindings[0].config_name || deviceBindings[0].configName || '') : '';
        next.alasConfigs = deviceBindings.map(function (binding) { return binding.config_name || binding.configName || ''; }).filter(Boolean);
        next.alasBinding = deviceBindings.length > 0;
        return next;
      });
      alas = Object.assign({}, alas, {
        dashboard_status: summaryState.code,
        dashboard_label: summaryState.label,
        dashboard_tone: summaryState.tone
      });
      var loggingHealth = payload.logging_health || payload.loggingHealth || {};
      return {
        items: devices,
        devices: devices,
        sessions: devices.filter(function (device) { return device.streaming; }),
        activeSessions: payload.active_sessions || [],
        users: payload.users || [],
        alas: alas,
        attention: Array.isArray(payload.attention) ? payload.attention : [],
        recent_activities: Array.isArray(payload.recent_activities) ? payload.recent_activities : [],
        updated_at: payload.updated_at || null,
        logging_health: loggingHealth,
        loggingHealth: loggingHealth
      };
    });
  }

  // 普通用户与管理员在工作台上都读取自己的偏好。
  function handlerQualityConfig() {
    return apiGet('/api/video/preferences').then(buildQualityPayload);
  }

  // 管理页读取系统的默认画质。
  function handlerAdminQualityConfig() {
    return apiGet('/api/admin/video').then(buildQualityPayload);
  }

  function parseResMode(body, fallbackMaxSize) {
    var maxSize = fallbackMaxSize;
    var resMode = body.resMode || '';
    if (resMode === 'custom' || body.customChecked) {
      var w = Number(body.customW) || 0;
      var h = Number(body.customH) || 0;
      if (w > 0 || h > 0) maxSize = Math.max(w, h);
    } else {
      var m = String(resMode).match(/(\d+)\s*[x×]\s*(\d+)/i);
      if (m) maxSize = Math.max(Number(m[1]), Number(m[2]));
    }
    if (body.maxRes && !isNaN(Number(body.maxRes))) maxSize = Number(body.maxRes);
    return maxSize;
  }

  function qualityVideoBody(body) {
    body = body || {};
    var maxSize = parseResMode(body, 1280);
    var bitrate = Number(body.bitrate);
    var fps = Number(body.fps);
    var presetId = body.presetId || body.preset_id;
    var videoBody = {
      profile: presetId ? String(presetId) : 'custom',
      max_size: maxSize
    };
    if (!isNaN(bitrate) && bitrate > 0) videoBody.video_bit_rate = Math.round(bitrate * 1000000);
    if (!isNaN(fps) && fps > 0) videoBody.max_fps = Math.round(fps);
    if (body.defaultMode) videoBody.scrcpy_stream_mode = pageModeToServer(body.defaultMode);
    return videoBody;
  }

  function adoptEffectiveQuality(config, effective) {
    if (!config || !effective || typeof effective !== 'object') return config;
    var items = config.presets && Array.isArray(config.presets.items) ? config.presets.items : [];
    var id = String(effective.profile || '');
    var item = items.filter(function (row) { return row && row.id === id; })[0] || null;
    var c = config.config || config.settings || config.params || {};
    var maxSize = Number(effective.max_size) || 1280;
    if (item) {
      c.resMode = String(item.width) + 'x' + String(item.height);
      c.customW = Number(item.width) || maxSize;
      c.customH = Number(item.height) || profileHeight(maxSize);
      c.fps = Number(item.fps) || Number(effective.max_fps) || 30;
      c.bitrate = Number(item.bitrate) || bpsToMbps(effective.video_bit_rate);
      config.selectedPresetId = item.id;
      config.presetId = item.id;
    } else {
      c.resMode = resModeOf(maxSize);
      c.customW = profileWidth(maxSize);
      c.customH = profileHeight(maxSize);
      c.fps = Number(effective.max_fps) || c.fps;
      c.bitrate = bpsToMbps(effective.video_bit_rate) || c.bitrate;
      config.selectedPresetId = '';
      config.presetId = '';
    }
    if (effective.scrcpy_stream_mode) c.defaultMode = streamModeToPage(effective.scrcpy_stream_mode);
    config.config = c;
    config.settings = c;
    config.params = c;
    config.effective = effective;
    return config;
  }

  function handlerQualityUpdate(opts) {
    var body = (opts && opts.body) || {};
    var deviceId = body.deviceId || body.device_id || state.deviceId;
    if (!deviceId) return Promise.reject(unsupportedError('请先选择设备'));
    if (!body.presetId) return Promise.reject(unsupportedError('请选择画质预设'));
    var videoBody = { profile: String(body.presetId) };
    if (body.defaultMode) videoBody.scrcpy_stream_mode = pageModeToServer(body.defaultMode);
    videoBody.client_id = body.clientId || body.client_id || (state.session && state.session.client_id) || '';
    return apiPut('/api/devices/' + encodeURIComponent(deviceId) + '/mirror/settings', videoBody)
      .then(function (payload) { return requireSuccessful(payload, '画质应用失败'); })
      .then(function (applied) {
        if (state.deviceId && String(deviceId) !== String(state.deviceId)) return { stale: true };
        return handlerQualityConfig().then(function (config) {
          if (state.deviceId && String(deviceId) !== String(state.deviceId)) return { stale: true };
          adoptEffectiveQuality(config, applied.effective || applied.preferences);
          config.applyResult = applied;
          config.applied = applied;
          config.restarted = !!applied.restarted;
          config.deferred = !!applied.deferred;
          return config;
        });
      });
  }

  function handlerAdminQualityUpdate(opts) {
    var body = (opts && opts.body) || {};
    var adminUpdates = body.presetId === undefined && body.resMode === undefined ? {} : qualityVideoBody(body);
    if (body.presets && typeof body.presets === 'object' && !Array.isArray(body.presets)) {
      adminUpdates.presets = body.presets;
    }
    var uqKeys = ['default_preset', 'default_preset_id', 'video_default_preset', 'enabled_presets', 'bandwidth_preset', 'bandwidth_profile', 'bandwidth_profile_id', 'max_size_limit'];
    uqKeys.forEach(function (k) { if (body[k] !== undefined) adminUpdates[k] = body[k]; });
    ['viewer_focus_enabled', 'viewer_focus_grace_seconds', 'viewer_focus_timeout_seconds', 'viewer_focus_reset_seconds', 'viewer_idle_minutes', 'control_idle_minutes', 'viewer_warning_seconds', 'viewer_grid_idle_enabled', 'viewer_control_renew_enabled', 'viewer_hidden_stop_enabled', 'viewer_hidden_stop_minutes', 'viewer_blur_stop_enabled', 'viewer_blur_stop_minutes', 'viewer_stop_settings_synced'].forEach(function (k) {
      if (body[k] !== undefined) adminUpdates[k] = body[k];
    });
    if (body.viewerHiddenStopEnabled !== undefined) adminUpdates.viewer_hidden_stop_enabled = body.viewerHiddenStopEnabled;
    if (body.viewerHiddenStopMin !== undefined) adminUpdates.viewer_hidden_stop_minutes = Number(body.viewerHiddenStopMin);
    if (body.viewerBlurStopEnabled !== undefined) adminUpdates.viewer_blur_stop_enabled = body.viewerBlurStopEnabled;
    if (body.viewerBlurStopMin !== undefined) adminUpdates.viewer_blur_stop_minutes = Number(body.viewerBlurStopMin);
    if (body.viewerStopSettingsSynced !== undefined) adminUpdates.viewer_stop_settings_synced = body.viewerStopSettingsSynced;
    if (body.fullscreenQuality !== undefined) adminUpdates.fullscreen_profile = body.fullscreenQuality || '';
    if (body.rawV2 !== undefined || body.protoAvail !== undefined || body.legacyAvail !== undefined) {
      var modes = [];
      if (body.rawV2 !== false) modes.push('raw');
      if (body.protoAvail === true) modes.push('protocol');
      if (body.legacyAvail === true) modes.push('legacy');
      adminUpdates.enabled_stream_modes = modes.length ? modes : ['raw'];
    }
    var hasSession = body.sessionLimitH !== undefined && body.sessionLimitH !== '' && !isNaN(Number(body.sessionLimitH));
    if (hasSession) {
      var sessionVal = Number(body.sessionLimitH);
      adminUpdates.max_session_minutes = body.sessionLimitUnit === 'h' ? Math.round(sessionVal * 60) : Math.round(sessionVal);
    }
    return apiPut('/api/admin/video', adminUpdates)
      .then(function (payload) { return requireSuccessful(payload, '画质设置保存失败'); })
      .then(buildQualityPayload);
  }

  function handlerQualityPresets(action, opts) {
    var body = (opts && opts.body) || {};
    var params = (opts && opts.params) || {};
    var id = params.id || params.presetId || '';
    var path = '/api/admin/video/presets' + (action === 'create' ? '' : '/' + encodeURIComponent(id));
    var request;
    if (action === 'delete') {
      request = apiDelete(path);
    } else {
      const save = action === 'create' ? apiPost : apiPut;
      request = save(path, {
        name: body.name, width: Number(body.width), height: Number(body.height),
        fps: Number(body.fps), bitrate: Number(body.bitrate),
        fullscreen_only: body.fullscreen_only === true
      });
    }
    return request.then(function (payload) {
      return requireSuccessful(payload, '画质预设操作失败');
    }).then(buildQualityPayload);
  }

  function handlerQualityStatus() {
    return apiGet('/api/admin/video/status').then(function (payload) {
      var result = Object.assign({}, payload || {});
      if (result.updatedAt !== undefined) result.updatedAt = fmtTs(result.updatedAt);
      return result;
    });
  }

  function handlerQualityClients() {
    return apiGet('/api/admin/video/status').then(function (payload) {
      var clients = (payload.clients || []).map(function (client) {
        return {
          id: client.client_id,
          name: client.username,
          username: client.username,
          device: client.device_name || client.device_id,
          conn: fmtTs(client.connected_at),
          queue: Number(client.queue_size) || 0,
          bytes: Math.round((Number(client.queue_bytes) || 0) / 1024),
          drop: Number(client.drops) || 0,
          role: client.has_control ? 'control' : 'watch'
        };
      });
      return { clients: clients, items: clients };
    });
  }

  function handlerAdminQualityReset(opts) {
    var params = (opts && opts.params) || {};
    var id = params.id || params.presetId || (opts && opts.body && (opts.body.preset_id || opts.body.presetId));
    if (!id) return Promise.reject(unsupportedError('请选择要恢复的内置预设'));
    return apiPost('/api/admin/video/presets/' + encodeURIComponent(id) + '/reset', {})
      .then(function (payload) { return requireSuccessful(payload, '恢复默认设置失败'); })
      .then(buildQualityPayload);
  }

  function handlerAdminQualityRestart() {
    return apiPost('/api/admin/video/restart', {}).then(function (payload) {
      return payload || { ok: true, restarted: [], deferred: [], failed: [] };
    });
  }

  function handlerLogsList(opts) {
    var query = (opts && opts.query) || {};
    var limit = Number(query.limit) || 40;
    var offset = Number(query.offset) || 0;
    var serverQuery = { lines: 2000, segment: query.segment || 0 };
    if (query.end) {
      serverQuery.end = query.end;
      serverQuery.identity = query.identity;
    }
    return apiGet('/api/admin/runtime-logs', serverQuery).then(function (payload) {
      return adaptRuntimeLogs(payload, query, offset, limit);
    });
  }

  function auditServerFilters(query) {
    var bounds = timeRangeBounds(query.timeRange, query.from, query.to);
    var filters = {};
    if (bounds.fromTs !== null) filters.from_ts = bounds.fromTs;
    if (bounds.toTs !== null) filters.to_ts = bounds.toTs;
    if (query.q) filters.keyword = query.q;
    if (query.eventType) filters.category = query.eventType;
    if (query.actor && query.actor !== 'all') filters.actor = query.actor;
    if (query.device && query.device !== 'all') filters.device_id = query.device;
    if (query.ip) filters.source_ip = query.ip;
    if (query.target) filters.target = query.target;
    if (query.result && query.result !== 'all') filters.outcome = query.result;
    return filters;
  }

  var auditFacetsRequest = null;
  var auditFacetsAt = 0;
  function fetchAuditFacets() {
    if (!auditFacetsRequest || Date.now() - auditFacetsAt > 60000) {
      auditFacetsAt = Date.now();
      auditFacetsRequest = apiGet('/api/admin/logs/facets').catch(function () {
        auditFacetsRequest = null;
        return null;
      });
    }
    return auditFacetsRequest;
  }

  function handlerLogsAudit(opts) {
    var query = (opts && opts.query) || {};
    var limit = Number(query.limit) || 40;
    var serverQuery = Object.assign({}, query.savedFilters || auditServerFilters(query), { limit: Math.min(200, Math.max(1, limit)) });
    if (query.before !== undefined && query.before !== null && query.before !== '') serverQuery.before = query.before;
    return Promise.all([apiGet('/api/admin/logs', serverQuery), fetchAuditFacets()]).then(function (results) {
      var payload = results[0];
      if (results[1]) payload.facets = results[1];
      var result = adaptAuditList(payload);
      delete serverQuery.limit;
      result.filters = serverQuery;
      if (result.audits.length) result.filters.before = Number(result.audits[0].id) + 1;
      return result;
    });
  }

  function handlerLogsAuditDetail(opts) {
    var params = (opts && opts.params) || {};
    var eventId = params.id || params.eventId;
    if (!eventId) return Promise.reject(new Error('缺少审计事件 ID'));
    return apiGet('/api/admin/logs/' + encodeURIComponent(eventId)).then(function (payload) {
      return { event: adaptAuditRecord((payload && payload.event) || {}) };
    });
  }

  function handlerLogsExport(opts) {
    var body = (opts && opts.body) || {};
    var filters = body.filters || {};
    if (body.type === 'audit') {
      // 统一走 JSON 分支取回完整事件,再由客户端合成目标格式:
      // 避免 text/csv 附件响应在个别浏览器(headless Chrome)被吞成 204 空响应。
      var reqBody = Object.assign({ format: 'json' }, filters);
      reqBody.all_time = filters.from_ts == null && filters.to_ts == null;
      if ((filters.to_ts != null && filters.from_ts == null) || (filters.from_ts != null && (filters.to_ts || nowTs()) - filters.from_ts > 31 * 86400))
        return Promise.reject(unsupportedError('自定义导出最长 31 天，请缩小范围或使用完整日志'));
      return apiPost('/api/admin/logs/export', reqBody).then(function (payload) {
        var events = payload && Array.isArray(payload.events) ? payload.events : [];
        if (payload && payload.truncated) throw unsupportedError('结果过多，请缩小时间范围后导出');
        if (events.length !== body.count) throw unsupportedError('审计记录已变化，请刷新后重新导出');
        if (body.format === 'csv') {
          return { content: Api.toCsv(['ts', 'event_id', 'username', 'actor_role', 'action', 'target_type', 'target_id', 'outcome', 'reason', 'severity', 'request_id', 'source_ip', 'detail', 'metadata'], events), filename: 'scrcpygate-audit.csv' };
        }
        if (body.format === 'text') {
          var lines = events.map(function (e) {
            return [fmtTs(e.ts), e.username || '', e.action || '', e.outcome || '', e.source_ip || '', e.detail || ''].join(' | ');
          });
          return { content: lines.join('\n') || '(无记录)', filename: 'scrcpygate-audit.txt' };
        }
        return { content: JSON.stringify(events, null, 2), filename: 'scrcpygate-audit.json' };
      });
    }
    var rows = body.rows || [];
    var content = rows.map(function (e) { return e.raw; }).join('\n');
    var ext = 'txt';
    if (body.format === 'json') { ext = 'json'; content = JSON.stringify(rows, null, 2); }
    if (body.format === 'csv') {
      ext = 'csv';
      content = Api.toCsv(['time', 'level', 'source', 'user', 'device', 'summary', 'raw'], rows);
    }
    return Promise.resolve({ content: content, filename: 'scrcpygate-runtime.' + ext });
  }

  function handlerLogsIntegrity() {
    return apiPost('/api/admin/logs/integrity-check', {}).then(function (r) {
      var ok = !!(r && r.ok);
      return {
        ok: ok,
        status: ok ? '通过' : '未通过',
        state: ok ? 'passed' : 'failed',
        resultLabel: ok ? '通过' : '未通过',
        checkedAt: new Date().toLocaleString(),
        range: '全部保留的审计记录',
        verifiedCount: r && r.checked != null ? r.checked : 0,
        reason: r.error || '',
        auditId: r.audit_id,
        pruned: r.pruned_count
      };
    });
  }

  function handlerUsersList() {
    return fetchUsersEnriched();
  }

  function handlerUsersCreate(opts) {
    var body = (opts && opts.body) || {};
    var req = {
      username: body.username,
      role: body.role === 'admin' ? 'admin' : 'user',
      must_change_password: body.forcePasswordChange === true
    };
    if (body.qq !== undefined) req.qq = body.qq;
    if (body.password) req.password = body.password;
    if (body.enabled !== undefined) req.enabled = body.enabled !== false;
    if (body.alasVisible !== undefined || body.alas_visible !== undefined) {
      req.alas_visible = (body.alasVisible !== undefined ? body.alasVisible : body.alas_visible) !== false;
    }
    if (body.expiry) req.expires_at = expiryEpoch(body.expiry);
    else req.expires_at = null;
    return apiPut('/api/admin/users', req).then(function () {
      return fetchUsersEnriched();
    });
  }

  function handlerUsersUpdate(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    var req = { username: params.id || body.username };
    if (body.qq !== undefined) req.qq = body.qq;
    if (body.role !== undefined) req.role = body.role === 'admin' ? 'admin' : 'user';
    if (body.expiry !== undefined) req.expires_at = body.expiry ? expiryEpoch(body.expiry) : null;
    if (body.password) req.password = body.password;
    if (body.enabled !== undefined) req.enabled = body.enabled !== false;
    if (body.alasVisible !== undefined || body.alas_visible !== undefined) {
      req.alas_visible = (body.alasVisible !== undefined ? body.alasVisible : body.alas_visible) !== false;
    }
    return apiPut('/api/admin/users', req).then(function (saved) {
      return fetchUsersEnriched().then(function (users) {
        users.push_setup = saved && saved.push_setup;
        return users;
      });
    });
  }

  function handlerUsersDelete(opts) {
    var params = (opts && opts.params) || {};
    return apiRequest('/api/admin/users/' + encodeURIComponent(params.id || ''), {method:'DELETE', body:opts.body}).then(function (deleted) {
      return fetchUsersEnriched().then(function (users) {
        users.push_cleanup = deleted && deleted.push_cleanup;
        return users;
      });
    });
  }

  function handlerUsersResetPassword(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    return apiPut('/api/admin/users', {
      username: params.id,
      password: body.password,
      current_password: body.current_password,
      must_change_password: body.forcePasswordChange === true
    }).then(function (r) {
      return r || { ok: true };
    });
  }

  function handlerUsersPasswordReminder(opts) {
    var params = (opts && opts.params) || {};
    return apiPost('/api/admin/users/' + encodeURIComponent(params.id || '') + '/password-reminder', {});
  }

  function handlerDevicePermissionUpdate(opts) {
    var body = (opts && opts.body) || {};
    return apiPut('/api/admin/permissions', {
      username: body.username,
      device_id: body.deviceId || body.device_id,
      enabled: body.enabled !== false,
      can_view: body.canView !== undefined ? !!body.canView : !!body.can_view,
      can_control: body.canControl !== undefined ? !!body.canControl : !!body.can_control
    });
  }

  function handlerDeviceAlasBinding(opts) {
    var body = (opts && opts.body) || {};
    var req = {
      username: body.username,
      config_name: body.configName || body.config_name,
      device_id: body.deviceId || body.device_id,
      enabled: body.enabled !== false,
      can_run: body.canRun === true,
      can_edit: body.canEdit !== undefined ? !!body.canEdit : false,
      grant_view: body.grantView === true,
      confirm_move: body.confirmMove === true
    };
    /* 只有调用方显式指定时才动「默认配置」：设备页从不显示默认，
       以前这里默认 true 会在绑定配置时悄悄改掉用户的默认配置。 */
    if (body.isDefault !== undefined) req.is_default = !!body.isDefault;
    return apiPut('/api/admin/alas/permissions', req);
  }

  function handlerUsersPermissions(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    var username = params.id;
    var method = String((opts && opts.method) || 'GET').toUpperCase();
    if (method === 'PUT') {
      // The management drawer submits a complete matrix. One server request
      // keeps device and ALAS changes atomic; the legacy per-row code below
      // remains as a compatibility fallback for older callers.
      if (Array.isArray(body.devicePermissions) || body.deviceIds !== undefined || body.configIds !== undefined) {
        var requestedDevices = Array.isArray(body.devicePermissions)
          ? body.devicePermissions.map(function (permission) {
            return {
              device_id: permission.deviceId || permission.device_id,
              can_view: permission.canView !== false && permission.can_view !== false,
              can_control: permission.canControl === true || permission.can_control === true
            };
          })
          : (Array.isArray(body.deviceIds) ? body.deviceIds.map(function (deviceId) {
            return { device_id: deviceId, can_view: true, can_control: false };
          }) : []);
        /* 抽屉打开时的快照：不在快照里、但服务端已经存在的授权，是别人在编辑期间
           新建的，不属于本次编辑范围 —— 保留，别让「整体替换」静默删掉它们。 */
        var deviceBaseline = Array.isArray(body.deviceIdsBaseline) ? body.deviceIdsBaseline.map(String) : null;
        var configBaseline = Array.isArray(body.configIdsBaseline) ? body.configIdsBaseline.map(String) : null;
        return Promise.all([
          apiGet('/api/admin/alas/permissions'),
          apiGet('/api/admin/alas/configs'),
          deviceBaseline ? apiGet('/api/admin/permissions') : Promise.resolve(null)
        ]).then(function (results) {
          var bindings = (results[0] && (results[0].assignments || results[0].bindings)) || [];
          var selected = body.configIds === null ? null : (Array.isArray(body.configIds) ? body.configIds.map(String) : null);
          var names = {};
          bindings.forEach(function (binding) {
            if (binding.username === username) names[String(binding.config_name)] = binding;
          });
          if (selected) selected.forEach(function (name) { if (!names[name]) names[name] = { config_name: name }; });
          var assignments = Object.keys(names).filter(function (name) {
            if (selected === null || selected.indexOf(name) >= 0) return true;
            return !!(configBaseline && configBaseline.indexOf(name) < 0);
          }).map(function (name, index) {
            var binding = names[name] || {};
            return {
              config_name: name,
              device_id: binding.device_id || null,
              can_run: binding.can_run === true,
              can_edit: binding.can_edit === true,
              is_default: binding.is_default === true || (index === 0 && !Object.keys(names).some(function (key) { return names[key].is_default; }))
            };
          });
          var submittedDevices = requestedDevices;
          if (deviceBaseline && results[2]) {
            /* /api/admin/permissions 对「每个普通用户 × 每台设备」都返回一行，没有授权
               记录的行是 assigned=false / can_view=false。这里只想保留「编辑期间别人
               新加的授权」，所以必须同时看 assigned 与 can_view：只按 device_id 判断
               会把整库未授权设备都补成可观看（加一台设备保存后全部设备都被绑定）。 */
            var permissionRows = results[2].permissions || [];
            var publicByRef = {};
            permissionRows.forEach(function (row) {
              var publicId = String(row.public_device_id || '');
              if (!publicId) return;
              publicByRef[String(row.device_id || '')] = publicId;
              publicByRef[publicId] = publicId;
            });
            var inBaseline = function (ref) {
              var normalized = publicByRef[ref] || ref;
              return deviceBaseline.indexOf(ref) >= 0 || deviceBaseline.indexOf(normalized) >= 0;
            };
            var known = {};
            submittedDevices.forEach(function (row) {
              var ref = String(row.device_id || '');
              known[ref] = true;
              known[publicByRef[ref] || ref] = true;
            });
            permissionRows.forEach(function (row) {
              if (row.username !== username) return;
              if (!row.assigned || !row.can_view) return;
              var ref = publicByRef[String(row.device_id || '')] || String(row.public_device_id || row.device_id || '');
              if (!ref || known[ref] || inBaseline(ref)) return;
              submittedDevices.push({ device_id: ref, can_view: true, can_control: !!row.can_control });
              known[ref] = true;
            });
          }
          return apiPut('/api/admin/users/' + encodeURIComponent(username) + '/permissions', {
            device_permissions: submittedDevices,
            alas_assignments: assignments
          }).then(function (payload) { return requireSuccessful(payload, '用户权限保存失败'); });
        });
      }
      var hasDevicePermissions = Array.isArray(body.devicePermissions);
      var hasDeviceIds = body.deviceIds !== undefined;
      var hasConfigIds = body.configIds !== undefined;
      var deviceIds = hasDeviceIds ? body.deviceIds : null;
      var configIds = hasConfigIds ? body.configIds : null;
      var requestedPermissions = {};
      if (hasDevicePermissions) {
        body.devicePermissions.forEach(function (permission) {
          var deviceId = String(permission.deviceId || permission.device_id || '');
          if (!deviceId) return;
          requestedPermissions[deviceId] = {
            canView: permission.canView !== false && permission.can_view !== false,
            canControl: permission.canControl === true || permission.can_control === true
          };
        });
      }
      var deviceTask = (!hasDevicePermissions && !hasDeviceIds) ? Promise.resolve() : apiGet('/api/admin/permissions').then(function (payload) {
        var perms = payload.permissions || [];
        var tasks = [];
        perms.forEach(function (p) {
          if (p.username !== username) return;
          var publicId = p.public_device_id || (state.deviceRefMap[p.device_id] && state.deviceRefMap[p.device_id].publicId) || p.device_id;
          var requested = requestedPermissions[publicId] || requestedPermissions[p.device_id] || null;
          var allow = hasDevicePermissions ? !!(requested && requested.canView) : (deviceIds === null || deviceIds.indexOf(publicId) >= 0);
          var canControl = hasDevicePermissions ? !!(allow && requested.canControl) : !!(allow && p.can_control);
          tasks.push(apiPut('/api/admin/permissions', {
            username: username,
            device_id: publicId,
            enabled: allow,
            can_view: allow,
            can_control: canControl
          }));
        });
        return Promise.all(tasks);
      });
      return deviceTask.then(function () {
        if (!hasConfigIds) return null;
        return Promise.all([apiGet('/api/admin/alas/permissions'), apiGet('/api/admin/alas/configs')]);
      }).then(function (results) {
        if (!hasConfigIds || !results) return null;
        var bindings = (results[0].assignments || []).filter(function (b) { return b.username === username; });
        var names = {};
        bindings.forEach(function (b) { names[b.config_name] = true; });
        if (configIds !== null) configIds.forEach(function (name) { names[String(name)] = true; });
        var catalog = results[1].configs || [];
        catalog.forEach(function (entry) {
          var name = typeof entry === 'string' ? entry : (entry && (entry.config_name || entry.name || entry.id));
          if (configIds === null && name) names[String(name)] = true;
        });
        var defaultName = '';
        bindings.forEach(function (b) { if (b.is_default) defaultName = b.config_name; });
        if (!defaultName && configIds && configIds.length) defaultName = String(configIds[0]);
        var more = [];
        Object.keys(names).forEach(function (configName) {
          var existing = null;
          for (var i = 0; i < bindings.length; i++) {
            if (bindings[i].config_name === configName) { existing = bindings[i]; break; }
          }
          var allow = configIds === null || configIds.indexOf(configName) >= 0;
          if (!allow) {
            more.push(apiPut('/api/admin/alas/permissions', {
              username: username, config_name: configName, enabled: false, is_default: false
            }));
            return;
          }
          more.push(apiPut('/api/admin/alas/permissions', {
            username: username,
            config_name: configName,
            enabled: true,
            can_run: !!existing && existing.can_run === true,
            can_edit: existing ? existing.can_edit === true : false,
            is_default: configName === defaultName,
            device_id: existing && existing.device_id ? existing.device_id : undefined
          }));
        });
        return Promise.all(more);
      }).then(function () {
        return { ok: true };
      });
    }
    return apiGet('/api/admin/permissions').then(function (payload) {
      var perms = payload.permissions || [];
      var items = [];
      perms.forEach(function (p) {
        if (p.username !== username) return;
        var ref = state.deviceRefMap[p.device_id] || state.deviceRefMap[p.public_device_id] || {};
        var publicId = p.public_device_id || ref.publicId || p.device_id;
        items.push({
          permission: p.can_control ? 'control' : 'watch',
          device: ref.name || p.device_name || publicId,
          deviceId: publicId,
          canView: !!p.can_view,
          canControl: !!p.can_control
        });
      });
      return { items: items, permissions: items };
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
    return apiGet('/api/alas/configs', serverQuery).then(function (payload) {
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
    return apiGet('/api/alas/status', serverQuery).then(function (payload) {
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

  function internalIdFor(publicId) {
    var ref = state.deviceRefMap && state.deviceRefMap[publicId];
    if (ref && ref.internalId) return ref.internalId;
    return publicId;
  }

  // 新建/更新设备后立刻登记 public→internal 映射：否则紧接着的
  // 测试连接 / 编辑 / 删除会把 public id 当成内部 id 发给后端并得到 404。
  function rememberDeviceRef(publicId, device) {
    var internalId = String((device && (device.id || device.device_id)) || publicId || '');
    var resolvedPublic = String(publicId || internalId);
    if (!resolvedPublic || !internalId) return;
    var ref = {
      publicId: resolvedPublic,
      internalId: internalId,
      address: (device && (device.address || device.adb)) || '',
      name: (device && (device.name || device.display_name)) || ''
    };
    if (!state.deviceRefMap) state.deviceRefMap = {};
    state.deviceRefMap[resolvedPublic] = ref;
    state.deviceRefMap[internalId] = ref;
  }

  function handlerDevicesCheck(opts) {
    var params = (opts && opts.params) || {};
    var publicId = params.id;
    var cached = state.deviceRefMap[publicId] || {};
    return apiPost('/api/admin/devices/' + encodeURIComponent(internalIdFor(publicId)) + '/adb/test', {}).then(function (r) {
      var d = r || {};
      var connection = deviceConnection(Object.assign({}, d, {
        adb_state: d.adb_state || d.state || (d.ok === true ? 'online' : 'check-fail')
      }));
      var failed = d.ok === false || !!String(d.last_error || '').trim();
      return {
        device: {
          id: publicId,
          internalId: cached.internalId || internalIdFor(publicId),
          ...connection,
          adb: d.address || cached.address || '',
          codec: d.codec || null,
          latency: d.latency_ms != null ? d.latency_ms : null,
          heartbeat: fmtTs(d.last_checked_at),
          lastError: failed ? (d.last_error || d.error || d.detail || null) : null,
          statusDetail: d.detail || d.diagnostic || '',
          checkOk: !failed
        }
      };
    });
  }

  function handlerDevicesCreate(opts) {
    var body = (opts && opts.body) || {};
    return apiPut('/api/admin/devices', {
      address: body.address || body.adb || '',
      name: body.name || '',
      enabled: body.enabled !== false
    }).then(function (r) {
      var devices = r.devices || [];
      var created = null;
      if (r.device_id) {
        for (var i = 0; i < devices.length; i++) {
          if (devices[i].id === r.device_id || devices[i].device_id === r.device_id) created = devices[i];
        }
      }
      if (!created && devices.length) created = devices[devices.length - 1];
      if (!created) return { ok: true, device: { id: r.public_device_id || r.device_id } };
      var adminById = {};
      devices.forEach(function (device) {
        adminById[device.id] = device;
        if (device.public_id) adminById[device.public_id] = device;
      });
      var publicId = created.public_id || created.id;
      rememberDeviceRef(publicId, created);
      return { ok: true, device: adaptDevice(Object.assign({}, created, { id: publicId, device_id: publicId }), adminById) };
    });
  }

  function handlerDevicesUpdate(opts) {
    var params = (opts && opts.params) || {};
    var body = (opts && opts.body) || {};
    var publicId = params.id;
    // 只下发调用方真正给出的字段：这里以前无条件带 address:'' ，
    // 于是「停用/启用设备」这种单字段请求会因为 address_required 被服务端拒绝。
    var req = { device_id: internalIdFor(publicId) };
    var address = body.address || body.adb;
    if (address) req.address = address;
    if (body.name !== undefined) req.name = body.name;
    if (body.enabled !== undefined) req.enabled = !!body.enabled;
    return apiPut('/api/admin/devices', req).then(function (r) {
      var devices = r.devices || [];
      var updated = null;
      for (var i = 0; i < devices.length; i++) {
        if (devices[i].id === internalIdFor(publicId)) updated = devices[i];
      }
      if (!updated) return { ok: true, device: { id: publicId } };
      var adminById = {};
      devices.forEach(function (device) {
        adminById[device.id] = device;
        if (device.public_id) adminById[device.public_id] = device;
      });
      var resolvedPublicId = updated.public_id || publicId;
      rememberDeviceRef(resolvedPublicId, updated);
      return { ok: true, device: adaptDevice(Object.assign({}, updated, { id: resolvedPublicId, device_id: resolvedPublicId }), adminById) };
    });
  }

  function handlerDevicesDelete(opts) {
    var params = (opts && opts.params) || {};
    return apiDelete('/api/admin/devices/' + encodeURIComponent(internalIdFor(params.id))).then(function (r) {
      return r || { ok: true };
    });
  }

  /* 工作台通知中心：读当前用户的收件箱（/api/notifications），
     服务端只存 kind + data，文案在这里按语言生成。 */
  var NOTIFICATION_TITLES = {
    account_expiring: ['账户即将到期', 'Account expiring soon'],
    account_expired: ['账户已到期', 'Account expired'],
    login_environment_changed: ['登录环境发生变化', 'Sign-in environment changed'],
    account_updated: ['账户信息已更新', 'Account updated'],
    permission_changed: ['权限已变更', 'Permissions changed'],
    session_disconnected: ['投屏会话已断开', 'Casting session ended'],
    device_unavailable: ['设备已不可用', 'Device unavailable']
  };
  var NOTIFICATION_SEVERITY_TONE = {
    error: 'error',
    warning: 'warn',
    warn: 'warn',
    success: 'success',
    info: 'info'
  };
  var ACCOUNT_FIELD_LABELS = {
    created: ['新建', 'created'],
    enabled: ['启用状态', 'enabled'],
    role: ['角色', 'role'],
    expires_at: ['到期时间', 'expiry'],
    password: ['密码', 'password']
  };

  function notificationDate(epochSeconds) {
    var numeric = Number(epochSeconds);
    if (!isFinite(numeric) || numeric <= 0) return '';
    var date = new Date(numeric * 1000);
    if (isNaN(date.getTime())) return '';
    return date.getFullYear() + '-' + pad2(date.getMonth() + 1) + '-' + pad2(date.getDate());
  }

  function notificationMessage(kind, data) {
    data = data || {};
    var en = auditIsEnglish();
    var days = Number(data.days);
    var expires = notificationDate(data.expires_at);
    var device = String(data.device || '').trim();
    var actor = String(data.actor || '').trim();
    if (kind === 'account_expiring') {
      if (en) {
        return (expires ? 'Expires on ' + expires : 'Expiring soon')
          + (isFinite(days) && days > 0 ? ' · ' + days + ' days left' : '')
          + ' — ask an administrator to renew';
      }
      return (expires ? '将于 ' + expires + ' 到期' : '即将到期')
        + (isFinite(days) && days > 0 ? '，还剩 ' + days + ' 天' : '')
        + '，请联系管理员续期';
    }
    if (kind === 'account_expired') {
      if (en) {
        return (expires ? 'Expired on ' + expires : 'Expired') + ' — device and ALAS access has stopped';
      }
      return (expires ? '已于 ' + expires + ' 到期' : '已到期') + '，设备投屏与 ALAS 权限已失效';
    }
    if (kind === 'login_environment_changed') {
      var change = data.device ? (en ? 'Different browser' : '浏览器标识发生变化') : (en ? 'Different IP address' : '登录 IP 发生变化');
      return change + (en ? '. If unexpected, change your password and sign out other devices.' : '。如非本人操作，请修改密码并退出其他设备。');
    }
    if (kind === 'account_updated') {
      var changed = (data.changed || []).map(function (key) {
        var labels = ACCOUNT_FIELD_LABELS[key];
        return labels ? labels[en ? 1 : 0] : String(key || '');
      }).filter(Boolean);
      var list = changed.join(en ? ', ' : '、');
      if (en) {
        return 'An administrator' + (actor ? ' ' + actor : '') + ' updated your account'
          + (list ? ' (' + list + ')' : '');
      }
      return '管理员' + (actor ? ' ' + actor + ' ' : '') + '更新了你的账户' + (list ? '（' + list + '）' : '');
    }
    if (kind === 'permission_changed') {
      var scope = String(data.scope || '').toLowerCase();
      var detail = String(data.detail || '').trim();
      if (en) {
        var what = scope === 'alas' ? 'ALAS config' : (scope === 'device' ? 'Device' : 'Permission');
        return what + ' access ' + (data.revoked ? 'was revoked' : 'was updated')
          + (detail ? ': ' + detail : '')
          + (actor ? ' (by ' + actor + ')' : '');
      }
      var label = scope === 'alas' ? 'ALAS 配置' : (scope === 'device' ? '设备' : '权限');
      return label + '权限' + (data.revoked ? '已被收回' : '已更新')
        + (detail ? '：' + detail : '')
        + (actor ? '（管理员 ' + actor + '）' : '');
    }
    if (kind === 'session_disconnected') {
      if (en) {
        return 'An administrator' + (actor ? ' ' + actor : '') + ' ended '
          + (device ? 'the "' + device + '"' : 'your') + ' casting session';
      }
      return '管理员' + (actor ? ' ' + actor + ' ' : '') + '结束了'
        + (device ? '「' + device + '」' : '你的') + '投屏会话';
    }
    if (kind === 'device_unavailable') {
      if (en) return (device ? 'Device "' + device + '"' : 'A device you used') + ' was disabled or removed';
      return (device ? '设备「' + device + '」' : '你使用的设备') + '已被停用或删除';
    }
    return '';
  }

  function adaptNotification(item) {
    var raw = item && typeof item === 'object' ? item : {};
    var kind = String(raw.kind || '').trim();
    var data = raw.data && typeof raw.data === 'object' ? raw.data : {};
    var titlePair = NOTIFICATION_TITLES[kind] || [];
    var title = titlePair.length ? titlePair[auditIsEnglish() ? 1 : 0] : (auditIsEnglish() ? 'Notice' : '通知');
    var message = notificationMessage(kind, data);
    var severity = String(raw.severity || 'info').toLowerCase();
    return {
      id: String(raw.id == null ? '' : raw.id),
      kind: kind,
      title: title,
      message: message,
      href: String(raw.href || ''),
      severity: severity,
      result: severity === 'error' ? 'failure' : (severity === 'warning' ? 'denied' : 'success'),
      type: NOTIFICATION_SEVERITY_TONE[severity] || 'info',
      createdAt: Number(raw.created_at) || 0,
      time: Number(raw.created_at) || 0,
      read: raw.read === true
    };
  }

  function handlerNotificationsList(opts) {
    var query = (opts && opts.query) || {};
    var serverQuery = {};
    var limit = Number(query.limit);
    if (isFinite(limit) && limit > 0) serverQuery.limit = Math.min(100, Math.round(limit));
    return apiGet('/api/notifications', serverQuery).then(function (payload) {
      payload = payload && typeof payload === 'object' ? payload : {};
      var source = Array.isArray(payload.items) ? payload.items : [];
      var items = source.map(adaptNotification).filter(function (item) { return !!item.id; });
      return {
        items: items,
        notifications: items,
        total: Number(payload.total != null ? payload.total : items.length),
        unread: Number(payload.unread != null ? payload.unread : items.filter(function (item) { return !item.read; }).length)
      };
    });
  }

  function handlerNotificationsMarkRead(opts) {
    var body = (opts && opts.body) || {};
    var request = {};
    if (body.all === true || body.mark_all === true) request.all = true;
    else if (Array.isArray(body.ids)) request.ids = body.ids.map(Number).filter(function (value) { return isFinite(value); });
    if (!request.all && !(request.ids && request.ids.length)) {
      return Promise.resolve({ ok: true, marked: 0 });
    }
    return apiPost('/api/notifications/read', request).then(function (payload) {
      var result = payload && typeof payload === 'object' ? payload : {};
      return { ok: true, marked: Number(result.marked) || 0, unread: Number(result.unread) || 0 };
    });
  }

  /* 账户到期策略：只读写提醒提前天数，其余设置保持不变。 */
  function accountPolicyPayload(payload) {
    var settings = (payload && payload.settings) || payload || {};
    return {
      expiryReminderDays: settings.expiryReminderDays == null ? 3 : Number(settings.expiryReminderDays)
    };
  }

  function handlerAccountPolicy() {
    return apiGet('/api/admin/settings').then(function (payload) { return accountPolicyPayload(payload); });
  }

  function handlerAccountPolicyUpdate(opts) {
    var body = (opts && opts.body) || {};
    var request = {};
    if (body.expiryReminderDays !== undefined) request.expiryReminderDays = Number(body.expiryReminderDays);
    if (!Object.keys(request).length) return handlerUnsupported('没有需要保存的账户策略');
    return apiPut('/api/admin/settings', request).then(function (payload) { return accountPolicyPayload(payload); });
  }

  /* 日志保存时长：同样只读写 /api/admin/settings 的一个字段（0 = 永久保留）。 */
  function logRetentionPayload(payload) {
    var settings = (payload && payload.settings) || payload || {};
    var days = settings.logRetentionDays;
    days = days == null ? 90 : Number(days);
    if (!isFinite(days) || days < 0) days = 0;
    return { logRetentionDays: Math.floor(days), runtimeRetentionDays: settings.runtimeRetentionDays,
      accessRetentionDays: settings.accessRetentionDays };
  }

  function handlerLogRetention() {
    return apiGet('/api/admin/settings').then(function (payload) { return logRetentionPayload(payload); });
  }

  function handlerLogRetentionUpdate(opts) {
    var body = (opts && opts.body) || {};
    var updates = {};
    ['logRetentionDays', 'runtimeRetentionDays', 'accessRetentionDays'].forEach(function (key) {
      if (body[key] !== undefined) updates[key] = Number(body[key]);
    });
    return apiPut('/api/admin/settings', updates)
      .then(function (payload) { return logRetentionPayload(payload); });
  }

  function handlerAccountPassword(opts) {
    var body = (opts && opts.body) || {};
    return apiPut('/api/account/password', {
      current_password: body.current,
      new_password: body.password || body.new_password,
      confirm_password: body.confirm
    });
  }

  function unsupportedError(detail) {
    var err = new Error(detail || '该功能暂未支持');
    err.code = 'HTTP_ERROR';
    err.name = 'ScrcpyGateApiError';
    err.detail = { status: 501, payload: { detail: detail || '该功能暂未支持' } };
    return err;
  }

  function handlerUnsupported(detail) {
    return Promise.reject(unsupportedError(detail));
  }

  const media = window.ScrcpyGateMirrorTransport?.({
    state, apiPost, apiPut, apiRequest, requireSuccessful, unsupportedError, handlerUnsupported,
    httpStatus, pad2, browserDeviceId, adaptQuality, adoptViewerStopSettings, profileWidth, profileHeight, targetVideoMbps
  });
  Api.register({
    ...media?.handlers,
    'account.password': handlerAccountPassword,
    'account.policy': handlerAccountPolicy,
    'account.policy.update': handlerAccountPolicyUpdate,
    'logs.retention': handlerLogRetention,
    'logs.retention.update': handlerLogRetentionUpdate,
    'users.permissions': handlerUsersPermissions,
    'dashboard.overview': handlerDashboardOverview,
    'devices.list': handlerDevicesList,
    'quality.config': handlerQualityConfig,
    'quality.update': handlerQualityUpdate,
    'quality.admin.config': handlerAdminQualityConfig,
    'quality.admin.update': handlerAdminQualityUpdate,
    'quality.status': handlerQualityStatus,
    'quality.clients': handlerQualityClients,
    'quality.reset': handlerAdminQualityReset,
    'quality.restart': handlerAdminQualityRestart,
    'quality.presets.create': function (opts) { return handlerQualityPresets('create', opts); },
    'quality.presets.update': function (opts) { return handlerQualityPresets('update', opts); },
    'quality.presets.delete': function (opts) { return handlerQualityPresets('delete', opts); },
    // 设备 ↔ 原生实例配对（只读）：用户页「选设备自动带出配置 / 选配置自动带出设备」用。
    'alas.configMatches': function () { return apiGet('/api/admin/alas/config-matches'); },
    'alas.configs': handlerAlasConfigs,
    'alas.status': handlerAlasStatus,
    'alas.toggle': handlerAlasToggle,
    'devices.check': handlerDevicesCheck,
    'devices.create': handlerDevicesCreate,
    'devices.update': handlerDevicesUpdate,
    'devices.delete': handlerDevicesDelete,
    'users.list': handlerUsersList,
    'users.password-reminder': handlerUsersPasswordReminder,
    'users.create': handlerUsersCreate,
    'users.update': handlerUsersUpdate,
    'users.delete': handlerUsersDelete,
    'users.reset-password': handlerUsersResetPassword,
    'devices.permissions.update': handlerDevicePermissionUpdate,
    'devices.alas.bind': handlerDeviceAlasBinding,
    'alas.permissions.catalog': function () { return apiGet('/api/admin/alas/permissions'); },
    'alas.catalog': function () { return apiGet('/api/admin/alas/configs'); },
    'logs.list': handlerLogsList,
    'logs.audit': handlerLogsAudit,
    'logs.audit.detail': handlerLogsAuditDetail,
    'logs.export': handlerLogsExport,
    'logs.storage': function () {
      return Api.request('/api/admin/logs/storage', { method: 'GET', force: true, cache: false });
    },
    'logs.cleanup': function (opts) {
      return Api.request('/api/admin/logs/cleanup', { method: 'POST', body: opts.body });
    },
    'logs.export.full': function (opts) {
      var runtimeOnly = !!(opts && opts.query && opts.query.runtime_only);
      return Api.request('/api/admin/logs/export-full' + (runtimeOnly ? '?runtime_only=true' : ''), { method: 'POST', body: {}, timeout: 180000 })
        .then(function (payload) {
          if (!payload || payload.encoding !== 'base64' || typeof payload.content !== 'string') throw new Error('Invalid log archive response');
          var parts = [];
          for (var offset = 0; offset < payload.content.length; offset += 65536) {
            var binary = window.atob(payload.content.slice(offset, offset + 65536));
            var bytes = new Uint8Array(binary.length);
            for (var index = 0; index < binary.length; index++) bytes[index] = binary.charCodeAt(index);
            parts.push(bytes);
          }
          return { blob: new Blob(parts, { type: 'application/octet-stream' }), filename: runtimeOnly ? 'scrcpygate-logs-runtime.zip' : 'scrcpygate-logs-full.zip' };
        });
    },
    'logs.integrity': handlerLogsIntegrity,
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
      return apiRequest('/api/admin/overview/alas', { force: true, cache: false });
    },
    // 仅在管理员明确操作时，按模拟器 ADB 地址补齐缺失的管理员关联。
    'alas.autoBind': function () {
      return apiPost('/api/admin/alas/auto-bind', {}).then(function (payload) { return payload || { ok: true }; });
    },
    'notifications.list': handlerNotificationsList,
    'notifications.markRead': handlerNotificationsMarkRead,
    'permissions.request': function () { return handlerUnsupported('该功能暂未支持：请由管理员在后台直接调整权限'); },
    'devices.permission.request': function () { return handlerUnsupported('该功能暂未支持：请由管理员在后台直接调整设备权限'); },
    'account.renewal.request': function () { return handlerUnsupported('该功能暂未支持：请由管理员在后台延长账户有效期'); },
    'users.renewal.request': function () { return handlerUnsupported('该功能暂未支持：请由管理员在后台延长账户有效期'); }
  });

  /* ---------------- 公开工具(供调试/测试) ---------------- */

  window.ScrcpyGateV2 = {
    ...media?.publicApi,
    state: state,
    resolutionCapLabel: profileLabel,
    fmtTs: fmtTs,
    timeRangeBounds: timeRangeBounds,
    withinTimeBounds: withinTimeBounds,
    normalizeLogLevel: normalizeLogLevel,
    auditActionKey: auditActionKey,
    reverseAuditActionLabel: reverseAuditActionLabel,
    auditIsAlertRecord: auditIsAlertRecord,
    auditActionLabel: auditActionLabel,
    auditCategoryLabel: auditCategoryLabel,
    auditReasonLabel: auditReasonLabel,
    auditReadableText: auditReadableText,
    auditRecordTitle: auditRecordTitle,
    runtimeEventLabel: runtimeEventLabel,
    adaptAuditList: adaptAuditList,
    adaptRuntimeLogs: adaptRuntimeLogs,
    // 本浏览器的稳定设备标识（同一台设备进出记录/登录会话都用它）。
    browserDeviceId: browserDeviceId,
    deviceIdentity: { browserId: browserDeviceId },
    getWorkbenchAlasVisible: function () { return state.workbenchAlasVisible !== false; },
    getWorkbenchFeatures: function () { return state.workbenchFeatures || null; },
    getWorkbenchLayout: function () { return state.workbenchLayout || null; },
  };
})(window, document);
