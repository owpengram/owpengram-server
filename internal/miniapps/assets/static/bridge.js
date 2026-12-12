/*
 * Mini App bridge for the built-in bots' web apps.
 *
 * A small, dependency-free implementation of the documented Mini App events
 * protocol (https://core.telegram.org/api/web-events,
 * https://core.telegram.org/bots/webapps). Nothing is loaded from elsewhere.
 *
 * Outgoing events:  window.TelegramWebviewProxy.postEvent (Android, iOS,
 *                   Desktop), window.external.notify (legacy Windows), or
 *                   window.parent.postMessage (Web, inside an iframe).
 * Incoming events:  window.Telegram.WebView.receiveEvent (Android, iOS),
 *                   window.TelegramGameProxy.receiveEvent (Desktop), and
 *                   "message" events from the parent frame (Web).
 *
 * Outside a client (a plain browser tab) there is no transport: the Main
 * Button, Back Button and popups are drawn in the page instead.
 */
(function () {
  'use strict';

  var w = window;
  var doc = document;

  /* ---------- local listeners (app side) ---------- */

  var local = {};
  function on(name, fn) { (local[name] = local[name] || []).push(fn); }
  function emit(name, arg) { (local[name] || []).forEach(function (fn) { fn(arg); }); }

  function parseParams(str) {
    var out = {};
    str = (str || '').replace(/^[#?]/, '');
    if (!str) return out;
    str.split('&').forEach(function (pair) {
      if (!pair) return;
      var i = pair.indexOf('=');
      var key = i < 0 ? pair : pair.slice(0, i);
      var value = i < 0 ? '' : pair.slice(i + 1);
      try {
        key = decodeURIComponent(key.replace(/\+/g, ' '));
        value = decodeURIComponent(value.replace(/\+/g, ' '));
      } catch (e) {
        return;
      }
      out[key] = value;
    });
    return out;
  }

  // Launch parameters: the fragment (Telegram's convention) wins over the
  // query (this server's requestWebView puts them there). They are kept in
  // sessionStorage so an in-place reload keeps working.
  var launch = {};
  (function () {
    var fromQuery = parseParams(w.location.search);
    var fromHash = parseParams(w.location.hash);
    Object.keys(fromQuery).forEach(function (k) { if (k.indexOf('tgWebApp') === 0) launch[k] = fromQuery[k]; });
    Object.keys(fromHash).forEach(function (k) { if (k.indexOf('tgWebApp') === 0) launch[k] = fromHash[k]; });
    var storeKey = 'owpg_miniapp_launch';
    try {
      if (launch.tgWebAppData) {
        w.sessionStorage.setItem(storeKey, JSON.stringify(launch));
      } else {
        var saved = JSON.parse(w.sessionStorage.getItem(storeKey) || 'null');
        if (saved && saved.tgWebAppData) launch = saved;
      }
    } catch (e) { /* storage may be blocked in a sandboxed frame */ }
  })();

  var initData = launch.tgWebAppData || '';
  var initDataUnsafe = {};
  (function () {
    var p = parseParams(initData);
    Object.keys(p).forEach(function (k) {
      if (k === 'user' || k === 'receiver' || k === 'chat') {
        try { initDataUnsafe[k] = JSON.parse(p[k]); } catch (e) { /* ignore */ }
      } else {
        initDataUnsafe[k] = p[k];
      }
    });
  })();

  var isIframe = false;
  try { isIframe = w.parent != null && w !== w.parent; } catch (e) { isIframe = true; }

  function hasProxy() {
    return !!(w.TelegramWebviewProxy && typeof w.TelegramWebviewProxy.postEvent === 'function');
  }
  function hasNotify() {
    try { return !!(w.external && 'notify' in w.external); } catch (e) { return false; }
  }
  var embedded = hasProxy() || hasNotify() || isIframe;

  function postEvent(type, data) {
    try {
      if (hasProxy()) {
        w.TelegramWebviewProxy.postEvent(type, JSON.stringify(data));
        return true;
      }
      if (hasNotify()) {
        w.external.notify(JSON.stringify({ eventType: type, eventData: data }));
        return true;
      }
      if (isIframe) {
        w.parent.postMessage(JSON.stringify({ eventType: type, eventData: data }), '*');
        return true;
      }
    } catch (e) { /* no transport */ }
    return false;
  }

  var handlers = {};
  function onEvent(type, fn) { (handlers[type] = handlers[type] || []).push(fn); }
  function offEvent(type, fn) {
    var list = handlers[type] || [];
    var i = list.indexOf(fn);
    if (i >= 0) list.splice(i, 1);
  }
  function receiveEvent(type, data) {
    if (typeof data === 'string') {
      try { data = JSON.parse(data); } catch (e) { /* keep the string */ }
    }
    (handlers[type] || []).slice().forEach(function (fn) {
      try { fn(data || {}); } catch (e) { if (w.console) w.console.error(e); }
    });
  }

  w.Telegram = w.Telegram || {};
  w.Telegram.WebView = w.Telegram.WebView || {};
  w.Telegram.WebView.receiveEvent = receiveEvent;
  w.TelegramGameProxy = w.TelegramGameProxy || {};
  w.TelegramGameProxy.receiveEvent = receiveEvent;
  w.TelegramGameProxy_receiveEvent = receiveEvent;
  w.addEventListener('message', function (ev) {
    if (!isIframe || ev.source !== w.parent) return;
    var msg = ev.data;
    if (typeof msg === 'string') {
      try { msg = JSON.parse(msg); } catch (e) { return; }
    }
    if (msg && typeof msg.eventType === 'string') receiveEvent(msg.eventType, msg.eventData);
  });

  /* ---------- theme ---------- */

  var themeKeys = ['bg_color', 'text_color', 'hint_color', 'link_color', 'button_color', 'button_text_color',
    'secondary_bg_color', 'header_bg_color', 'bottom_bar_bg_color', 'accent_text_color', 'section_bg_color',
    'section_header_text_color', 'section_separator_color', 'subtitle_text_color', 'destructive_text_color'];
  var themeParams = {};
  var colorScheme = 'dark';

  function isLight(hex) {
    var m = /^#?([0-9a-f]{6})$/i.exec(hex || '');
    if (!m) return null;
    var n = parseInt(m[1], 16);
    var r = (n >> 16) & 255, g = (n >> 8) & 255, b = n & 255;
    return (0.299 * r + 0.587 * g + 0.114 * b) > 150;
  }

  function applyTheme(params) {
    var root = doc.documentElement;
    params = params || {};
    themeKeys.forEach(function (k) {
      var v = params[k];
      if (typeof v === 'string' && /^#[0-9a-f]{3,8}$/i.test(v)) {
        themeParams[k] = v;
        root.style.setProperty('--tg-theme-' + k.replace(/_/g, '-'), v);
      }
    });
    var light = isLight(themeParams.bg_color);
    if (light === null) {
      light = !!(w.matchMedia && w.matchMedia('(prefers-color-scheme: light)').matches);
    }
    colorScheme = light ? 'light' : 'dark';
    root.setAttribute('data-scheme', colorScheme);
    emit('themeChanged');
  }

  (function () {
    var forced = parseParams(w.location.search).theme;
    if (launch.tgWebAppThemeParams) {
      try { applyTheme(JSON.parse(launch.tgWebAppThemeParams)); return; } catch (e) { /* fall through */ }
    }
    if (forced === 'light' || forced === 'dark') {
      colorScheme = forced;
      doc.documentElement.setAttribute('data-scheme', forced);
      return;
    }
    applyTheme({});
  })();

  onEvent('theme_changed', function (d) { applyTheme(d.theme_params); });

  /* ---------- viewport ---------- */

  function setViewport(height, stable) {
    if (!height) return;
    doc.documentElement.style.setProperty('--tg-viewport-height', height + 'px');
    if (stable) doc.documentElement.style.setProperty('--tg-viewport-stable-height', height + 'px');
  }
  onEvent('viewport_changed', function (d) { setViewport(d.height, d.is_state_stable); });

  /* ---------- Back Button ---------- */

  var backVisible = false;
  var backHandlers = [];
  var inPageBack = null;
  function renderInPageBack() {
    if (embedded) return;
    if (!inPageBack) {
      inPageBack = doc.createElement('button');
      inPageBack.type = 'button';
      inPageBack.className = 'mb-back';
      inPageBack.setAttribute('aria-label', 'Back');
      inPageBack.textContent = '‹ Back';
      inPageBack.addEventListener('click', function () { receiveEvent('back_button_pressed', {}); });
      doc.body.appendChild(inPageBack);
    }
    inPageBack.hidden = !backVisible;
    doc.body.classList.toggle('has-back-button', backVisible);
  }
  var BackButton = {
    get isVisible() { return backVisible; },
    show: function () { backVisible = true; postEvent('web_app_setup_back_button', { is_visible: true }); renderInPageBack(); return BackButton; },
    hide: function () { backVisible = false; postEvent('web_app_setup_back_button', { is_visible: false }); renderInPageBack(); return BackButton; },
    onClick: function (fn) { backHandlers.push(fn); return BackButton; },
    offClick: function (fn) { var i = backHandlers.indexOf(fn); if (i >= 0) backHandlers.splice(i, 1); return BackButton; }
  };
  onEvent('back_button_pressed', function () {
    backHandlers.slice().forEach(function (fn) { fn(); });
  });

  /* ---------- Main Button ---------- */

  var mb = { text: 'CONTINUE', color: '', text_color: '', is_visible: false, is_active: true, is_progress_visible: false };
  var mbHandlers = [];
  var inPageMain = null;
  function syncMainButton() {
    var params = {
      is_visible: !!mb.is_visible,
      is_active: !!mb.is_active,
      is_progress_visible: !!mb.is_progress_visible,
      text: mb.text,
      color: mb.color || themeParams.button_color || '#2481cc',
      text_color: mb.text_color || themeParams.button_text_color || '#ffffff'
    };
    postEvent('web_app_setup_main_button', params);
    if (embedded) return;
    if (!inPageMain) {
      inPageMain = doc.createElement('button');
      inPageMain.type = 'button';
      inPageMain.className = 'mb-main';
      inPageMain.addEventListener('click', function () {
        if (mb.is_active && !mb.is_progress_visible) receiveEvent('main_button_pressed', {});
      });
      doc.body.appendChild(inPageMain);
    }
    inPageMain.hidden = !mb.is_visible;
    inPageMain.disabled = !mb.is_active || mb.is_progress_visible;
    inPageMain.textContent = mb.is_progress_visible ? '…' : mb.text;
    doc.body.classList.toggle('has-main-button', !!mb.is_visible);
  }
  var MainButton = {
    get isVisible() { return mb.is_visible; },
    setText: function (t) { mb.text = String(t); syncMainButton(); return MainButton; },
    setParams: function (p) {
      Object.keys(p || {}).forEach(function (k) { mb[k] = p[k]; });
      syncMainButton();
      return MainButton;
    },
    show: function () { mb.is_visible = true; syncMainButton(); return MainButton; },
    hide: function () { mb.is_visible = false; syncMainButton(); return MainButton; },
    enable: function () { mb.is_active = true; syncMainButton(); return MainButton; },
    disable: function () { mb.is_active = false; syncMainButton(); return MainButton; },
    showProgress: function () { mb.is_progress_visible = true; syncMainButton(); return MainButton; },
    hideProgress: function () { mb.is_progress_visible = false; syncMainButton(); return MainButton; },
    onClick: function (fn) { mbHandlers.push(fn); return MainButton; },
    offClick: function (fn) { var i = mbHandlers.indexOf(fn); if (i >= 0) mbHandlers.splice(i, 1); return MainButton; }
  };
  onEvent('main_button_pressed', function () {
    if (!mb.is_active || mb.is_progress_visible) return;
    mbHandlers.slice().forEach(function (fn) { fn(); });
  });
  on('themeChanged', function () { if (mb.is_visible) syncMainButton(); });

  /* ---------- popups ---------- */

  var popupResolve = null;
  function inPagePopup(params) {
    return new Promise(function (resolve) {
      var overlay = doc.createElement('div');
      overlay.className = 'popup-overlay';
      var box = doc.createElement('div');
      box.className = 'popup';
      if (params.title) {
        var t = doc.createElement('div');
        t.className = 'popup-title';
        t.textContent = params.title;
        box.appendChild(t);
      }
      var m = doc.createElement('div');
      m.className = 'popup-message';
      m.textContent = params.message;
      box.appendChild(m);
      var row = doc.createElement('div');
      row.className = 'popup-buttons';
      params.buttons.forEach(function (b) {
        var btn = doc.createElement('button');
        btn.type = 'button';
        btn.className = 'popup-button' + (b.type === 'destructive' ? ' destructive' : '');
        btn.textContent = b.text || ({ ok: 'OK', close: 'Close', cancel: 'Cancel' })[b.type] || 'OK';
        btn.addEventListener('click', function () { overlay.remove(); resolve(b.id || ''); });
        row.appendChild(btn);
      });
      box.appendChild(row);
      overlay.appendChild(box);
      doc.body.appendChild(overlay);
    });
  }
  onEvent('popup_closed', function (d) {
    var r = popupResolve;
    popupResolve = null;
    if (r) r(d.button_id || '');
  });
  function showPopup(params) {
    params = params || {};
    var buttons = (params.buttons && params.buttons.length ? params.buttons : [{ type: 'close' }]).map(function (b, i) {
      return { id: b.id || String(i), type: b.type || 'default', text: b.text || '' };
    });
    var clean = { title: params.title || '', message: String(params.message || ''), buttons: buttons };
    if (!embedded) return inPagePopup(clean);
    if (popupResolve) popupResolve('');
    return new Promise(function (resolve) {
      popupResolve = resolve;
      if (!postEvent('web_app_open_popup', clean)) {
        popupResolve = null;
        inPagePopup(clean).then(resolve);
      }
    });
  }
  function showAlert(message) {
    return showPopup({ message: message, buttons: [{ id: 'ok', type: 'ok' }] }).then(function () {});
  }
  function showConfirm(message, okText, destructive) {
    return showPopup({
      message: message,
      buttons: [
        { id: 'ok', type: destructive ? 'destructive' : 'default', text: okText || 'OK' },
        { id: 'cancel', type: 'cancel' }
      ]
    }).then(function (id) { return id === 'ok'; });
  }

  /* ---------- haptics ---------- */

  var HapticFeedback = {
    impactOccurred: function (style) { postEvent('web_app_trigger_haptic_feedback', { type: 'impact', impact_style: style || 'light' }); return HapticFeedback; },
    notificationOccurred: function (type) { postEvent('web_app_trigger_haptic_feedback', { type: 'notification', notification_type: type || 'success' }); return HapticFeedback; },
    selectionChanged: function () { postEvent('web_app_trigger_haptic_feedback', { type: 'selection_change' }); return HapticFeedback; }
  };

  /* ---------- links, invoices, closing ---------- */

  function openLink(url) {
    var u;
    try { u = new URL(url, w.location.href); } catch (e) { return; }
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return;
    if (!postEvent('web_app_open_link', { url: u.toString() })) w.open(u.toString(), '_blank', 'noopener');
  }
  function openTelegramLink(url) {
    var path = url;
    try {
      var u = new URL(url, 'https://t.me');
      path = u.pathname + u.search;
    } catch (e) { /* treat as a path */ }
    if (path.charAt(0) !== '/') path = '/' + path;
    postEvent('web_app_open_tg_link', { path_full: path });
  }
  var invoiceCallbacks = {};
  onEvent('invoice_closed', function (d) {
    var cb = invoiceCallbacks[d.slug];
    delete invoiceCallbacks[d.slug];
    if (cb) cb(d.status);
  });
  function openInvoice(slug, cb) {
    if (!slug) return;
    if (cb) invoiceCallbacks[slug] = cb;
    postEvent('web_app_open_invoice', { slug: slug });
  }
  function close() { postEvent('web_app_close', {}); }
  function ready() { postEvent('web_app_ready'); }
  function expand() { postEvent('web_app_expand'); }

  function copyText(text) {
    function legacy() {
      var ta = doc.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.className = 'offscreen';
      doc.body.appendChild(ta);
      ta.select();
      var ok = false;
      try { ok = doc.execCommand('copy'); } catch (e) { ok = false; }
      ta.remove();
      return ok;
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).then(function () { return true; }, function () { return legacy(); });
    }
    return Promise.resolve(legacy());
  }

  /* ---------- API ---------- */

  function api(base, method, path, body) {
    var opts = { method: method, headers: { 'Authorization': 'tma ' + initData }, credentials: 'omit', cache: 'no-store' };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    return fetch(new URL(base + path, w.location.href).toString(), opts).then(function (res) {
      return res.text().then(function (text) {
        var data = {};
        try { data = text ? JSON.parse(text) : {}; } catch (e) { data = {}; }
        if (!res.ok) {
          var err = new Error(data.message || ('Request failed (' + res.status + ')'));
          err.code = data.error || 'HTTP_' + res.status;
          err.status = res.status;
          throw err;
        }
        return data;
      });
    });
  }

  w.MiniApp = {
    initData: initData,
    initDataUnsafe: initDataUnsafe,
    platform: launch.tgWebAppPlatform || 'unknown',
    version: launch.tgWebAppVersion || '6.0',
    get colorScheme() { return colorScheme; },
    themeParams: themeParams,
    isEmbedded: embedded,
    postEvent: postEvent,
    onEvent: onEvent,
    offEvent: offEvent,
    on: on,
    ready: ready,
    expand: expand,
    close: close,
    BackButton: BackButton,
    MainButton: MainButton,
    HapticFeedback: HapticFeedback,
    showPopup: showPopup,
    showAlert: showAlert,
    showConfirm: showConfirm,
    openLink: openLink,
    openTelegramLink: openTelegramLink,
    openInvoice: openInvoice,
    copyText: copyText,
    api: api
  };

  postEvent('web_app_request_theme');
  postEvent('web_app_request_viewport');
})();
