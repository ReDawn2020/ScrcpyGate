// Loaded before the ReDawnUI bundle in each Gate panel. The server independently
// checks the active account, device, instance and every RPC, including events.
(() => {
  'use strict';
  const scope = window.__REDawnGate;
  delete window.__REDawnGate;
  const root = document.documentElement;
  const admin = scope.admin === true;
  const run = admin || scope.run === true;
  const edit = admin || scope.edit === true;
  const tasks = new Set(scope.visible_tasks);
  const visible = task => admin || tasks.has(task);
  const landing = admin && !scope.config ? '#/configs' : '#/i/' + encodeURIComponent(scope.config) + '/overview';
  const endpoint = new URL('api/v1/ws', document.baseURI);
  endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
  let rechecking = false;

  // Relative WS URLs lose the document's query. Keep the public selectors on
  // every connection, including the native client's own reconnect attempts.
  window.WebSocket = class extends window.WebSocket {
    constructor(url, protocols) {
      const target = new URL(url, document.baseURI);
      const native = target.origin === endpoint.origin && target.pathname === endpoint.pathname;
      if (native) {
        for (const key of ['config', 'device_id', 'sg_ctx']) {
          if (scope[key]) target.searchParams.set(key, scope[key]);
        }
      }
      super(target.href, protocols);
      // A changed access policy invalidates both the rendered controls and the
      // last data snapshot. Reauthorize this document, not the original ticket.
      if (native) this.addEventListener('close', event => {
        if (event.code !== 4403 || rechecking) return;
        rechecking = true;
        event.stopImmediatePropagation(); // Do not replay edits on the client's reconnect timer.
        if (Date.now() - (history.state?.gateRecheck || 0) < 10000) {
          // Repeated denial: hide the stale snapshot rather than reload forever.
          document.body.replaceChildren(accessNotice());
          return;
        }
        history.replaceState({...history.state, gateRecheck: Date.now()}, '');
        location.reload();
      });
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

  // Match createHashRouter, including its old fleet task bookmarks. The native
  // /configs page automatically opens the /setup wizard for an empty directory.
  const fleetTasks = new Set(['FleetInfo', 'FleetScan', 'FleetSwitch', 'FleetRotation', 'FleetEquipment',
    'FleetTraining', 'FleetLevelTraining', 'FleetAffinityTraining', 'FleetAnalysis', 'DockScan']);
  const dock = visible('FleetInfo') && visible('DockScan');
  function taskAllowed(task) {
    return visible(task) && (!fleetTasks.has(task) || visible('FleetInfo')) && (task !== 'FleetAnalysis' || dock);
  }
  function allowedRoute(hash) {
    const route = hash.slice(1).split('#', 1)[0];
    const path = route.split('?', 1)[0];
    if (admin && /^\/(configs|setup|settings|interface)$/.test(path)) return hash;
    const match = /^\/i\/([^/]+)\/(overview|statistics|fleet|task\/([A-Za-z][A-Za-z0-9_]*))$/.exec(path);
    if (!match) return '';
    try {
      if (!admin && decodeURIComponent(match[1]) !== scope.config) return '';
    } catch { return ''; }
    if (match[3] && !taskAllowed(match[3])) return '';
    if (match[2] === 'statistics' && !visible('StorageStatistics')) return '';
    if (match[2] === 'fleet') {
      if (!visible('FleetInfo')) return '';
      const params = new URLSearchParams(route.slice(path.length));
      const tab = params.get('tab');
      if (tab === 'equipment' && !visible('FleetEquipment')) return '';
      // Without a tab the SPA restores a local preference, possibly from an
      // earlier admin session. Do not restore an inaccessible ledger/scan page.
      if (tab === null && (!dock || !visible('FleetEquipment'))) {
        params.set('tab', 'info');
        return '#' + path + '?' + params;
      }
      if (!dock && !['info', 'training', 'rotation', 'equipment', 'technology'].includes(tab)) return '';
    }
    return hash;
  }

  // Select the authorized instance before the SPA can restore its last page.
  // Hash edits/back/forward emit popstate; React Router's imperative navigate()
  // writes history directly and does not emit either popstate or hashchange.
  const replaceLocation = history.replaceState.bind(history);
  function checkLocation() {
    const target = allowedRoute(location.hash) || landing;
    if (target === location.hash) return false;
    replaceLocation(history.state, '', target);
    return true;
  }
  checkLocation();
  window.addEventListener('popstate', checkLocation, true);
  window.addEventListener('hashchange', checkLocation, true);
  for (const method of ['pushState', 'replaceState']) {
    const original = history[method];
    history[method] = function (state, title, url) {
      original.apply(this, arguments);
      if (url != null && checkLocation()) {
        // The router also keeps its own location. Reconcile it after its write.
        queueMicrotask(() => window.dispatchEvent(new PopStateEvent('popstate', {state: history.state})));
      }
    };
  }
  document.addEventListener('click', event => {
    const link = event.target.closest('a[href*="#/"]');
    if (link && !allowedRoute(link.hash)) {
      event.preventDefault();
      event.stopPropagation();
    }
  }, true);

  // Neither role can update/restart the host, configure remote access, or
  // upload files to its shared wallpaper gallery. Settings' restart card is
  // the single unlabeled action row immediately before the OCR fields.
  const hidden = ['a[href$="#/remote"]', 'a[href$="#/update"]', '[data-gate-hidden]',
    '.settings-page .config-group:has(> .field-row > .field-label > p:only-child):not(:has(label))',
    '.settings-page .config-group:has(.background-field)', '.material-background-hint'];
  const inert = [];
  if (!admin) {
    hidden.push('.topbar-actions', '.topbar-configs', '.instance-tab-create', '.instance-tab-remove',
      '.instance-setup-card', '.modern-global-shell .settings-page', '.modern-global-shell .primary-nav',
      '.instance-tab:not(.current)', '.config-group:has(#instance-startup, #instance-remember)',
      '.material-inspector .inspector-header button:has(.lucide-arrow-left)',
      '[id$="-content-rotation"] .page-title-heading + div button[data-variant="outline"]');
    inert.push('.brand-title', '.field-row:has(label[for$=".Scheduler.Command"]) .field-control');
    if (!dock) hidden.push('.fleet-tabs-toolbar :is([id$="-trigger-data"], [id$="-trigger-mind"])',
      '.fleet-slot-candidates > button');
    if (!visible('FleetEquipment')) hidden.push('.fleet-tabs-toolbar [id$="-trigger-equipment"]');
  }
  if (!run) hidden.push('.instance-tab-power', '.scheduler-toggle', '.tool-log-panel .button.primary', '.statistics-scan');
  if (!run || !edit) {
    // The native queue uses config.patch(NextRun), including from its Radix
    // context menu. Both fleet scan buttons persist options before tasks.run.
    hidden.push('.rail-run-now', '.field-actions', '.context-menu .context-menu-item:last-child',
      '.scan-panel-body .mind-toolbar:has(input[type="number"])',
      '.scan-panel-body .mind-toolbar:has(input[type="number"]) + div');
    inert.push('.field-row:has(label[for$=".Scheduler.NextRun"]) .field-control');
  }
  if (!run || !edit || !visible('FleetScan')) hidden.push('.fleet-analysis .page-title-heading + div:has(#fleet-update-emotion)');
  if (!edit) {
    const forms = '.fleet-analysis :is([id$="-content-training"], [id$="-content-rotation"], [id$="-content-equipment"])';
    hidden.push(forms + ' .page-title-heading + div', '.fleet-technology .ft-savebar', '.ledger-batch',
      '.ledger-card-actions .ledger-card-edit-button:first-child', '.ledger-table-actions button:not([aria-haspopup])',
      '.ft-secondary-tools > button:first-child', '.ft-secondary-tools > button[aria-pressed]:not(:last-child)',
      '.scan-panel-body details', '.scan-panel-body button:has(+ input[type="file"])',
      '.scan-panel-body .mind-toolbar:not(:has(input))', '.ledger-difference button');
    inert.push('.config-groups .field-control', forms + ' :is(button, input, select, textarea)',
      '.ft-nation-levels', '.ledger-table-wrap tbody :is(input, [role="combobox"], [role="switch"])');
  }
  const css = document.createElement('style');
  css.textContent = hidden.map(selector => `${selector} { display: none !important; }`).join('\n') +
    '\n.field-control[inert], .fleet-analysis [inert] { opacity: .72; }';
  document.head.append(css);

  const ready = 'scrcpygate:alas-ready';
  let parentOrigin = location.origin;
  function notify() {
    if (root.dataset.alasReady === 'true' && window.parent !== window) {
      window.parent.postMessage({type: ready}, parentOrigin);
    }
  }
  function accessNotice() {
    const notice = document.createElement('p');
    notice.setAttribute('role', 'alert');
    notice.dataset.gateNotice = '';
    notice.textContent = root.lang.startsWith('zh') ? '实例不可用或访问权限已变更，请重新打开 ALAS 面板。' :
      'Instance unavailable or access changed. Reopen the ALAS panel.';
    return notice;
  }
  window.addEventListener('message', event => {
    if (event.source !== window.parent || event.data?.type !== ready + '-request' ||
        !/^https?:\/\//.test(event.origin)) return;
    parentOrigin = event.origin;
    notify();
  });

  const restricted = inert.join(',');
  const links = 'a[href*="#/"]:not(.brand-title), .nav-search-hit';
  function filterLink(link) {
    const task = link.querySelector('.nav-search-hit-path')?.textContent.split('.')[0];
    link.toggleAttribute('data-gate-hidden', task ? !taskAllowed(task) : !allowedRoute(link.hash || ''));
  }
  function unavailable(setup) {
    // If a bound instance disappeared, App.tsx tries to open /setup. A bound
    // user must see a useful error rather than the wizard or an endless spinner.
    if (!setup.querySelector('[role="alert"]')) setup.append(accessNotice());
  }
  const observer = new MutationObserver(records => {
    if (!admin) {
      for (const record of records) {
        if (record.type === 'attributes' && record.target.matches(links)) filterLink(record.target);
        for (const node of record.addedNodes) {
          if (node.nodeType !== Node.ELEMENT_NODE) continue;
          if (node.matches('main.instance-setup')) unavailable(node);
          node.querySelectorAll('main.instance-setup').forEach(unavailable);
          if (node.matches(links)) filterLink(node);
          node.querySelectorAll(links).forEach(filterLink);
          if (node.matches(restricted)) node.inert = true;
          node.querySelectorAll(restricted).forEach(control => { control.inert = true; });
        }
      }
    }
    if (!root.dataset.alasReady && document.querySelector(
      '.instance-tab.current, #main-content [role="alert"], .instance-setup [role="alert"], [data-gate-notice], ' +
      '.modern-global-shell .settings-page, .instance-setup .setup-form, .login-page, #root > .welcome')) {
      root.dataset.alasReady = 'true';
      notify();
      if (admin) observer.disconnect();
    }
  });
  observer.observe(root, {childList: true, subtree: true, attributeFilter: ['href']});
})();
