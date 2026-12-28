"use strict";

// Run in the head before first paint; no inline script or shared page runtime.
(function () {
  const THEME_KEY = "scrcpygate:theme";
  const GATE_THEME_KEY = "scrcpygate-theme";
  const system = window.matchMedia?.("(prefers-color-scheme: light)");
  const root = document.documentElement;
  const meta = document.querySelector('meta[name="theme-color"]');

  function applyTheme(value) {
    const theme = value === "light" || value === "system" ? value : "dark";
    const light = theme === "light" || (theme === "system" && !!system?.matches);
    root.dataset.theme = theme;
    root.classList.toggle("light", light);
    meta.content = light ? "#f6f7f9" : "#111315";
  }

  // An explicit shell preference (including system) takes precedence over
  // the login, admin and mirror pages' shared light/dark setting.
  function syncTheme() {
    let stored;
    try {
      stored = window.localStorage.getItem(THEME_KEY) || window.localStorage.getItem(GATE_THEME_KEY);
    } catch (_) {}
    applyTheme(stored);
  }
  syncTheme();
  window.addEventListener("storage", (event) => {
    if (event.key === THEME_KEY || event.key === GATE_THEME_KEY || event.key === null) syncTheme();
  });
  const syncSystem = () => applyTheme(root.dataset.theme);
  if (system?.addEventListener) system.addEventListener("change", syncSystem);
  else system?.addListener?.(syncSystem);
})();

document.addEventListener("DOMContentLoaded", () => {
  const key = "scrcpygate:locale";
  const locale = document.documentElement.lang;
  const trigger = document.getElementById("localeSelect");
  const menu = document.getElementById("localeMenu");
  const items = Array.from(menu.querySelectorAll("[data-locale-value]"));
  const supported = (value) => items.some((item) => item.dataset.localeValue === value);

  function switchLocale(value, persist) {
    if (!supported(value)) return;
    if (persist) {
      try { window.localStorage.setItem(key, value); } catch (_) {}
    }
    try { document.cookie = `scrcpygate_locale=${value}; Path=/; Max-Age=31536000; SameSite=Lax`; } catch (_) {}
    if (value !== locale) window.location.reload();
  }

  // The server reads a cookie, while other Gate pages persist the choice in
  // localStorage. Retry a mismatch only once, even if cookies are blocked.
  let stored;
  try { stored = window.localStorage.getItem(key); } catch (_) {}
  if (!supported(stored) || stored === locale) {
    try { window.sessionStorage.removeItem(`${key}:reload`); } catch (_) {}
    switchLocale(locale, false);
  } else {
    try {
      if (window.sessionStorage.getItem(`${key}:reload`) !== stored) {
        window.sessionStorage.setItem(`${key}:reload`, stored);
        switchLocale(stored, false);
      }
    } catch (_) {}
  }
  window.addEventListener("storage", (event) => {
    if (event.key === key) switchLocale(event.newValue, false);
  });

  function positionMenu() {
    if (menu.hidden) return;
    menu.style.removeProperty("right");
    const viewport = window.visualViewport;
    const left = (viewport?.offsetLeft || 0) + 8;
    const right = left + (viewport?.width || window.innerWidth) - 16;
    const rect = menu.getBoundingClientRect();
    if (rect.left < left) menu.style.right = `${rect.left - left}px`;
    else if (rect.right > right) menu.style.right = `${rect.right - right}px`;
  }

  function closeMenu(restoreFocus) {
    menu.hidden = true;
    trigger.setAttribute("aria-expanded", "false");
    if (restoreFocus) trigger.focus({preventScroll: true});
  }

  function openMenu(index) {
    menu.hidden = false;
    trigger.setAttribute("aria-expanded", "true");
    positionMenu();
    items[index].focus({preventScroll: true});
  }

  trigger.addEventListener("click", () => {
    if (menu.hidden) openMenu(items.findIndex((item) => item.dataset.localeValue === locale));
    else closeMenu(true);
  });
  items.forEach((item) => item.addEventListener("click", (event) => {
    closeMenu(event.detail === 0);
    switchLocale(item.dataset.localeValue, true);
  }));
  trigger.parentElement.addEventListener("keydown", (event) => {
    if (event.key === "Tab") { closeMenu(false); return; }
    if (event.key === "Escape" && !menu.hidden) {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
      return;
    }
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const up = event.key === "ArrowUp";
    const current = items.indexOf(event.target);
    if (event.key === "Home" || event.key === "End" || current < 0) {
      openMenu(up || event.key === "End" ? items.length - 1 : 0);
    } else {
      openMenu((current + items.length + (up ? -1 : 1)) % items.length);
    }
  });
  document.addEventListener("click", (event) => {
    if (!trigger.parentElement.contains(event.target)) closeMenu(false);
  });
  window.addEventListener("resize", positionMenu);
  window.visualViewport?.addEventListener("resize", positionMenu);
  window.visualViewport?.addEventListener("scroll", positionMenu);
});

document.addEventListener("DOMContentLoaded", () => {
  const frame = document.getElementById("alasFrame");
  const state = document.getElementById("alasState");
  const stateTitle = document.getElementById("stateTitle");
  const stateDetail = document.getElementById("stateDetail");
  const stateActions = document.getElementById("stateActions");
  const loadStatus = document.getElementById("loadStatus");
  const refreshButton = document.getElementById("refreshFrame");
  const retryButton = document.getElementById("retryFrame");
  const LOAD_TIMEOUT_MS = 15000;
  const READY_MESSAGE = "scrcpygate:alas-ready";
  let timeoutId = 0;
  let readyIntervalId = 0;

  if (!frame || !state || !stateTitle || !stateDetail || !stateActions || !loadStatus || !refreshButton || !retryButton) {
    return;
  }

  // The workbench already supplies the window controls. Direct visits to
  // the shell keep its toolbar; standalone links bypass this document.
  if (["alas-inline-frame", "alas-float-frame"].includes(window.frameElement?.id)) {
    document.body.classList.add("in-workbench");
  }

  function showError(reason) {
    const kind = reason === "timeout" ? "timeout" : "unreachable";
    state.dataset.kind = kind;
    state.classList.add("is-visible");
    state.setAttribute("role", "alert");
    stateTitle.textContent = stateTitle.dataset[kind];
    stateDetail.textContent = stateDetail.dataset[reason];
    stateActions.hidden = false;
    loadStatus.dataset.state = "error";
    loadStatus.textContent = loadStatus.dataset[kind];
    frame.setAttribute("aria-busy", "true");
  }

  function hideState() {
    clearLoadTimeout();
    state.classList.remove("is-visible");
    state.setAttribute("role", "status");
    loadStatus.dataset.state = "ready";
    loadStatus.textContent = loadStatus.dataset.connected;
    frame.setAttribute("aria-busy", "false");
  }

  function clearLoadTimeout() {
    if (timeoutId) window.clearTimeout(timeoutId);
    if (readyIntervalId) window.clearInterval(readyIntervalId);
    timeoutId = 0;
    readyIntervalId = 0;
  }

  function scheduleLoadTimeout() {
    clearLoadTimeout();
    if (frameOrigin() !== window.location.origin) {
      requestReadyMessage();
      readyIntervalId = window.setInterval(requestReadyMessage, 250);
    }
    timeoutId = window.setTimeout(() => {
      timeoutId = 0;
      if (readyIntervalId) window.clearInterval(readyIntervalId);
      readyIntervalId = 0;
      showError("timeout");
    }, LOAD_TIMEOUT_MS);
  }

  function frameOrigin() {
    try {
      return new URL(frame.getAttribute("src"), window.location.href).origin;
    } catch (_) {
      return "";
    }
  }

  function isHttpOrigin(value) {
    const text = String(value || "");
    if (!text) return false;
    try {
      const parsed = new URL(text);
      return (parsed.protocol === "http:" || parsed.protocol === "https:") &&
        parsed.origin === text;
    } catch (_) {
      return false;
    }
  }

  function isTrustedReadyMessage(event) {
    return event && event.source === frame.contentWindow &&
      event.origin === frameOrigin() && event.data &&
      event.data.type === READY_MESSAGE;
  }

  function requestReadyMessage() {
    const origin = frameOrigin();
    if (!isHttpOrigin(origin) || !frame.contentWindow) return;
    try {
      frame.contentWindow.postMessage(
        {
          type: `${READY_MESSAGE}-request`,
          parentOrigin: window.location.origin
        },
        origin
      );
    } catch (_) {}
  }

  function responseLooksUnavailable(doc) {
    if (!doc) return true;
    const contentType = String(doc.contentType || "").toLowerCase();
    if (contentType.includes("application/json")) return true;
    // Real instance names, log output and settings can contain these words.
    // Injected pages have their own ready/error signal instead.
    if (doc.querySelector("script[data-scrcpygate-native-config]")) return false;
    const text = String(doc.body && (doc.body.innerText || doc.body.textContent) || "").slice(0, 1200);
    return /unreachable|not configured|控制未启用|不可达|未配置|Bad Gateway/i.test(text);
  }

  function inspectLoadedFrame() {
    clearLoadTimeout();
    try {
      // Cross-origin iframe documents cannot be inspected. The proxied HTML
      // sends a validated postMessage when it has rendered successfully.
      if (frameOrigin() !== window.location.origin) {
        requestReadyMessage();
        scheduleLoadTimeout();
        return;
      }
      if (responseLooksUnavailable(frame.contentDocument)) {
        showError("load");
        return;
      }
    } catch (_) {
      showError("read");
      return;
    }
    const doc = frame.contentDocument;
    if (doc.querySelector("script[data-scrcpygate-native-config]") && doc.documentElement.dataset.alasReady !== "true") {
      scheduleLoadTimeout();
      requestReadyMessage();
      return;
    }
    hideState();
  }

  window.addEventListener("message", (event) => {
    if (isTrustedReadyMessage(event)) hideState();
  });
  frame.addEventListener("load", inspectLoadedFrame);
  frame.addEventListener("error", () => {
    clearLoadTimeout();
    showError("browser");
  });
  // Refresh the authorized shell to obtain a new single-use gateway ticket.
  refreshButton.addEventListener("click", () => window.location.reload());
  retryButton.addEventListener("click", () => window.location.reload());
  scheduleLoadTimeout();
  try {
    if (frame.contentWindow.location.href !== "about:blank" && frame.contentDocument.readyState === "complete") {
      if (window.queueMicrotask) window.queueMicrotask(inspectLoadedFrame);
      else window.setTimeout(inspectLoadedFrame, 0);
    }
  } catch (_) {
    // The regular load event handles frames that are not yet readable.
  }
});
