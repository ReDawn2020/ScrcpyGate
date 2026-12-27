/* 宫格控制：每格独立申请连接租约，只有明确授权的格子才绑定输入。 */
(function (global) {
  'use strict';

  var UNAVAILABLE = '控制通道不可用，请重新获取控制权';
  var MOVE_BUFFER_LIMIT = 16384;

  function create(options) {
    var tr = options.tr || String;
    var onNotice = options.onNotice || function () {};
    var onChange = options.onChange || function () {};
    var sessions = new Map();
    var destroyed = false;

    function notice(tile, message) {
      onNotice((tile.device && tile.device.name || tile.deviceId) + ' · ' + tr(message));
    }
    function current(session) {
      return sessions.get(session.tile) === session;
    }
    function owned(tile) {
      var session = sessions.get(tile);
      return !!(session && session.input && !session.revoked && session.ws.readyState === 1);
    }
    function pending(tile) {
      var session = sessions.get(tile);
      return !!(session && !session.input);
    }

    function endInput(session) {
      if (!session || !session.input) return;
      session.input.releasePointer();
      session.input.closeKeyboard();
    }
    function syncGeometry(tile) {
      var session = sessions.get(tile);
      if (!session || !session.input) return;
      var input = session.input;
      var width = tile.video.videoWidth;
      var height = tile.video.videoHeight;
      if (!width || !height) { release(tile); return; }
      var rotation = tile.element.classList.contains('is-rotated') ? 90 : 0;
      if (width !== input.width || height !== input.height || rotation !== input.viewportRotation) {
        endInput(session);
        input.resizeScreen(width, height);
        input.setViewportRotation(rotation);
      }
    }

    function release(tile) {
      var session = sessions.get(tile);
      if (!session) return;
      if (session.input) {
        endInput(session);
        session.input.destroy();
        if (session.tabIndex === null) tile.video.removeAttribute('tabindex');
        else tile.video.setAttribute('tabindex', session.tabIndex);
        tile.video.style.touchAction = session.touchAction;
      }
      sessions.delete(tile);
      global.clearTimeout(session.timeout);
      global.clearTimeout(session.retry);
      global.clearInterval(session.heartbeat);
      session.moves.clear();
      var ws = session.ws;
      ws.onopen = ws.onmessage = ws.onerror = ws.onclose = null;
      // 管理员显式 release_control 可能释放后来者的锁；断开仅回收本连接的锁。
      try { ws.close(); } catch (e) {}
      onChange();
    }
    function releaseAll() {
      sessions.forEach(function (session) { release(session.tile); });
    }
    function lost(session, message) {
      if (!current(session)) return;
      session.revoked = true;
      release(session.tile);
      notice(session.tile, message);
    }

    function send(session, data) {
      if (session.ws.readyState === 1) {
        try { session.ws.send(data); return true; } catch (e) {}
      }
      // 避免在 ScrcpyInput 正遍历触点、分发 DOWN 时重入销毁。
      session.revoked = true;
      Promise.resolve().then(function () { lost(session, UNAVAILABLE); });
      return false;
    }
    function flushMoves(session) {
      if (!session.moves.size) return;
      if (!owned(session.tile) || !options.canControl(session.tile)) {
        session.moves.clear();
        return;
      }
      if (session.ws.bufferedAmount > MOVE_BUFFER_LIMIT) {
        if (!session.retry) session.retry = global.setTimeout(function () {
          session.retry = null;
          flushMoves(session);
        }, 8);
        return;
      }
      for (var data of session.moves.values()) {
        if (!send(session, data)) break;
      }
      session.moves.clear();
    }
    function deliver(session, data, up) {
      if (session.revoked || session.ws.readyState !== 1) return false;
      if (!up && !options.canControl(session.tile)) return false;
      var view = new DataView(data);
      if (view.getUint8(0) === 2) {
        var pointer = view.getUint32(2) + ':' + view.getUint32(6);
        // 网络拥塞时各目标、各触点只保留最新 MOVE，绝不在 UP 后补发。
        if (view.getUint8(1) === 2) {
          session.moves.set(pointer, data);
          flushMoves(session);
          return !session.revoked;
        }
        session.moves.delete(pointer);
      }
      return send(session, data);
    }
    function route(session, data) {
      if (!current(session) || !session.input) return false;
      var view = new DataView(data);
      var type = view.getUint8(0);
      var up = (type === 0 || type === 2 || type === 4) && view.getUint8(1) === 1;
      return deliver(session, data, up);
    }

    function keepalive(session) {
      if (!current(session) || !session.input || session.timeout) return;
      if (!options.canControl(session.tile)) { release(session.tile); return; }
      session.timeout = global.setTimeout(function () { lost(session, UNAVAILABLE); }, 8000);
      send(session, JSON.stringify({ type: 'control_keepalive' }));
    }
    function verifyLock(event) {
      // 公开通知没有连接 ID，同一账号也必须向自己的控制通道复核。
      var id = event.detail && event.detail.device_id;
      sessions.forEach(function (session) {
        if (String(session.tile.deviceId) === String(id)) keepalive(session);
      });
    }
    function granted(session) {
      var tile = session.tile;
      global.clearTimeout(session.timeout);
      session.timeout = null;
      if (!options.canControl(tile)) { release(tile); return; }
      if (session.input) return;
      var video = tile.video;
      session.tabIndex = video.getAttribute('tabindex');
      session.touchAction = video.style.touchAction;
      try {
        var Input = global.ScrcpyInput || (typeof ScrcpyInput !== 'undefined' ? ScrcpyInput : null);
        session.input = new Input(function (data) { return route(session, data); },
          video, video.videoWidth, video.videoHeight, false, null, function (message) { notice(tile, message); });
        video.tabIndex = 0;
        video.style.touchAction = 'none';
        syncGeometry(tile);
      } catch (e) {
        lost(session, '控制输入不可用');
        return;
      }
      if (!current(session)) return;
      session.heartbeat = global.setInterval(function () { keepalive(session); }, 30000);
      onChange();
    }
    function toggle(tile) {
      if (sessions.has(tile)) { release(tile); return; }
      if (destroyed || !options.canControl(tile)) return;
      var ws;
      try {
        ws = new global.WebSocket(options.wsBase() + '/ws/devices/' + encodeURIComponent(tile.deviceId) + '/control');
      } catch (e) { notice(tile, UNAVAILABLE); return; }
      var session = { tile: tile, ws: ws, moves: new Map(), input: null, requested: false, revoked: false };
      sessions.set(tile, session);
      session.timeout = global.setTimeout(function () { lost(session, '获取控制权超时，请重试'); }, 8000);
      ws.onopen = function () {
        if (!current(session)) return;
        if (!options.canControl(tile)) { release(tile); return; }
        session.requested = true;
        send(session, JSON.stringify({ type: 'acquire_control', force: false, only_if_free: true }));
      };
      ws.onmessage = function (event) {
        if (!current(session) || session.revoked || ws.readyState !== 1) return;
        var msg;
        try { msg = JSON.parse(event.data); } catch (e) { return; }
        if (!msg) return;
        if (msg.type === 'control_lock' && session.requested) {
          if (msg.ok === true) granted(session);
          else if (msg.ok === false) lost(session, msg.owner || msg.lock ? '控制权已被占用，仍可观看' : UNAVAILABLE);
        } else if (msg.type === 'control_released') {
          var idle = msg.reason === 'control_idle' || msg.reason === 'idle';
          lost(session, idle ? '长时间未控制设备，已释放控制权' : '已释放控制');
        } else if (msg.type === 'control_error' || msg.type === 'error') {
          lost(session, '控制指令未发送，请检查控制连接');
        }
      };
      ws.onerror = ws.onclose = function () { lost(session, UNAVAILABLE); };
      onChange();
    }
    function destroy() {
      destroyed = true;
      document.removeEventListener('scrcpygate:control-lock-changed', verifyLock);
      releaseAll();
    }
    document.addEventListener('scrcpygate:control-lock-changed', verifyLock);
    return Object.freeze({
      toggle: toggle, release: release, releaseAll: releaseAll, owned: owned, pending: pending,
      syncGeometry: syncGeometry, destroy: destroy
    });
  }

  global.ScrcpyGateGridControl = Object.freeze({ create: create });
}(window));
