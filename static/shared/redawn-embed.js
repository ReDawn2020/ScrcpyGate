// Loaded before the ReDawnUI bundle in one Gate iframe. The server independently
// checks the active account, device, instance and every RPC, including events.
(() => {
  'use strict';
  const scope = window.__REDawnGate;
  delete window.__REDawnGate;
  const root = document.documentElement;
  const overview = '#/i/' + encodeURIComponent(scope.config) + '/overview';
  const endpoint = new URL('api/v1/ws', document.baseURI);
  endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';

  // Relative WS URLs lose the document's query. Keep the public selectors on
  // every connection, including the native client's own reconnect attempts.
  window.WebSocket = class extends window.WebSocket {
    constructor(url, protocols) {
      const target = new URL(url, document.baseURI);
      if (target.origin === endpoint.origin && target.pathname === endpoint.pathname) {
        for (const key of ['config', 'device_id', 'sg_ctx']) {
          if (scope[key]) target.searchParams.set(key, scope[key]);
        }
      }
      super(target.href, protocols);
    }
  };

  // ReDawnUI normally retries every stored edit when a connection opens.
  // A workbench tab can host multiple users/instances over time: keep its
  // unacknowledged drafts in this frame, never in the enclosing tab's storage.
  const drafts = new Map();
  Object.defineProperty(window, 'sessionStorage', {value: {
    getItem: key => drafts.get(key) ?? null,
    setItem: (key, value) => drafts.set(key, String(value)),
    removeItem: key => drafts.delete(key),
  }});

  function instanceRoute(hash) {
    const match = /^#\/i\/([^/]+)\/(overview|statistics|fleet|task\/[^/?#]+)(?:[?#].*)?$/.exec(hash);
    if (!match) return false;
    try { return decodeURIComponent(match[1]) === scope.config; } catch { return false; }
  }
  // Open the selected instance, never the last global page saved by the SPA.
  if (!instanceRoute(location.hash)) history.replaceState(null, '', overview);
  window.addEventListener('hashchange', () => {
    if (!instanceRoute(location.hash)) location.replace(overview);
  });
  document.addEventListener('click', event => {
    const link = event.target.closest('a[href^="#/"]');
    if (link && !instanceRoute(link.hash)) {
      event.preventDefault();
      event.stopPropagation();
    }
  }, true);

  const hidden = [
    '.topbar-actions', '.topbar-configs', '.instance-tab-create', '.instance-tab-remove',
    '.field-row:has(#instance-startup)', '.field-row:has(#instance-remember)',
  ];
  if (!scope.run) hidden.push('.instance-tab-power', '.scheduler-toggle', '.tool-log-panel .button.primary');
  if (!scope.run || !scope.edit) hidden.push('.rail-run-now', '.field-actions');
  const css = document.createElement('style');
  css.textContent = `${hidden.join(',')} { display: none !important; }
    .brand-title { pointer-events: none; }
    .field-control[inert] { opacity: .72; }`;
  document.head.append(css);

  const ready = 'scrcpygate:alas-ready';
  let parentOrigin = location.origin;
  function notify() {
    if (root.dataset.alasReady === 'true' && window.parent !== window) {
      window.parent.postMessage({type: ready}, parentOrigin);
    }
  }
  window.addEventListener('message', event => {
    if (event.source !== window.parent || event.data?.type !== ready + '-request' ||
        !/^https?:\/\//.test(event.origin)) return;
    parentOrigin = event.origin;
    notify();
  });

  const restricted = !scope.edit ? '.config-groups .field-control' :
    !scope.run ? '.field-row:has(label[for$=".Scheduler.NextRun"]) .field-control' : '';
  const observer = new MutationObserver(records => {
    if (restricted) {
      for (const record of records) for (const node of record.addedNodes) {
        if (node.nodeType !== Node.ELEMENT_NODE) continue;
        if (node.matches(restricted)) node.inert = true;
        node.querySelectorAll(restricted).forEach(control => { control.inert = true; });
      }
    }
    if (!root.dataset.alasReady && document.querySelector('.instance-tab.current, #main-content [role="alert"]')) {
      root.dataset.alasReady = 'true';
      notify();
      if (!restricted) observer.disconnect();
    }
  });
  observer.observe(root, {childList: true, subtree: true});
})();
