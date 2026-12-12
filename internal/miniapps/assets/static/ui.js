/* Small UI kit shared by the built-in mini apps: DOM helpers, icons, a
   screen stack wired to the Back Button, and list/form building blocks.
   Everything is built with DOM calls (no inline styles), so the pages run
   under a strict Content-Security-Policy. */
(function () {
  'use strict';

  var app = window.MiniApp;
  var doc = document;

  function h(tag, attrs, children) {
    var el = doc.createElement(tag);
    attrs = attrs || {};
    Object.keys(attrs).forEach(function (k) {
      var v = attrs[k];
      if (v == null || v === false) return;
      if (k === 'class') el.className = v;
      else if (k === 'text') el.textContent = v;
      else if (k.slice(0, 2) === 'on' && typeof v === 'function') el.addEventListener(k.slice(2), v);
      else if (v === true) el.setAttribute(k, '');
      else el.setAttribute(k, String(v));
    });
    append(el, children);
    return el;
  }
  function append(el, children) {
    if (children == null) return el;
    if (!Array.isArray(children)) children = [children];
    children.forEach(function (c) {
      if (c == null || c === false) return;
      el.appendChild(typeof c === 'string' || typeof c === 'number' ? doc.createTextNode(String(c)) : c);
    });
    return el;
  }

  /* ---------- icons (24x24, stroke) ---------- */
  var P = {
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 7.6v.4"/>',
    slash: '<rect x="3.5" y="3.5" width="17" height="17" rx="4.5"/><path d="M14 7.5l-4 9"/>',
    apps: '<rect x="4" y="4" width="6.5" height="6.5" rx="2"/><rect x="13.5" y="4" width="6.5" height="6.5" rx="2"/><rect x="4" y="13.5" width="6.5" height="6.5" rx="2"/><rect x="13.5" y="13.5" width="6.5" height="6.5" rx="2"/>',
    sliders: '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2"/><circle cx="9" cy="17" r="2"/>',
    key: '<circle cx="8" cy="15" r="4"/><path d="M11 12l8-8M16 7l2 2M14 9l2 2"/>',
    game: '<rect x="3" y="7" width="18" height="11" rx="5"/><path d="M8 10.5v4M6 12.5h4M15.5 12h.01M17.5 14h.01"/>',
    coin: '<circle cx="12" cy="12" r="9"/><path d="M14.5 9.2c-.5-.8-1.4-1.2-2.5-1.2-1.5 0-2.6.8-2.6 2s1 1.7 2.6 2 2.6.8 2.6 2-1.1 2-2.6 2c-1.2 0-2.1-.5-2.6-1.3M12 6.5V8M12 16v1.5"/>',
    star: '<path d="M12 3.8l2.5 5.1 5.6.8-4 4 .9 5.6-5-2.6-5 2.6.9-5.6-4-4 5.6-.8z"/>',
    transfer: '<path d="M4 8h13l-3-3M20 16H7l3 3"/>',
    trash: '<path d="M5 7h14M10 7V5h4v2M7 7l1 12h8l1-12M10.5 11v5M13.5 11v5"/>',
    plus: '<circle cx="12" cy="12" r="9"/><path d="M12 8v8M8 12h8"/>',
    search: '<circle cx="11" cy="11" r="6.5"/><path d="M16 16l4 4"/>',
    chevron: '<path d="M9 5l7 7-7 7"/>',
    keyhole: '<circle cx="9" cy="12" r="4.5"/><path d="M13.5 12H21M18 12v3M20.5 12v2"/>',
    link: '<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>',
    gift: '<rect x="4" y="9" width="16" height="11" rx="2"/><path d="M3 9h18M12 9v11M12 9c-1.5-3-5-4-5-1.5S12 9 12 9zM12 9c1.5-3 5-4 5-1.5S12 9 12 9z"/>',
    clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
    users: '<circle cx="9" cy="9" r="3.5"/><path d="M3 19c.6-3 3-5 6-5s5.4 2 6 5M16 5.5a3.5 3.5 0 0 1 0 7M18 14c1.6.6 2.7 2.3 3 5"/>',
    lock: '<rect x="5" y="10.5" width="14" height="9.5" rx="2.5"/><path d="M8 10.5V8a4 4 0 0 1 8 0v2.5"/>',
    globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.6 3.7 5.6 3.7 9s-1.2 6.4-3.7 9c-2.5-2.6-3.7-5.6-3.7-9S9.5 5.6 12 3z"/>',
    pin: '<path d="M12 21s-6-5.6-6-11a6 6 0 0 1 12 0c0 5.4-6 11-6 11z"/><circle cx="12" cy="10" r="2.2"/>',
    copy: '<rect x="8" y="8" width="12" height="12" rx="2.5"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
    camera: '<path d="M4 8.5h3.5L9 6h6l1.5 2.5H20V19H4z"/><circle cx="12" cy="13" r="3.2"/>',
    upload: '<path d="M12 16V5M7.5 9.5L12 5l4.5 4.5M5 19h14"/>',
    badge: '<path d="M12 3l2.4 1.8 3 .1.9 2.9 2.4 1.8-.9 2.9.9 2.9-2.4 1.8-.9 2.9-3 .1L12 21l-2.4-1.8-3-.1-.9-2.9L3.3 14.4l.9-2.9-.9-2.9 2.4-1.8.9-2.9 3-.1z"/><path d="M8.8 12.2l2.2 2.2 4.2-4.6"/>',
    palette: '<path d="M12 3a9 9 0 1 0 0 18c1.2 0 1.8-.8 1.8-1.7 0-1.2-1-1.4-1-2.5 0-1 .8-1.8 1.8-1.8H17a4 4 0 0 0 4-4C21 6.6 17 3 12 3z"/><circle cx="7.5" cy="11" r="1.1"/><circle cx="10.5" cy="7.3" r="1.1"/><circle cx="15" cy="7.5" r="1.1"/>',
    smile: '<circle cx="12" cy="12" r="9"/><path d="M8.5 14.5c.9 1.3 2.1 2 3.5 2s2.6-.7 3.5-2M9 9.5h.01M15 9.5h.01"/>',
    text: '<path d="M5 6h14M5 11h14M5 16h9"/>',
    folder: '<path d="M3.5 7a2 2 0 0 1 2-2h4l2 2.2h7a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/>',
    sparkle: '<path d="M12 3.5l1.8 5 5 1.8-5 1.8-1.8 5-1.8-5-5-1.8 5-1.8z"/><path d="M19 15.5l.7 1.8 1.8.7-1.8.7-.7 1.8-.7-1.8-1.8-.7 1.8-.7z"/>',
    robot: '<rect x="5" y="8" width="14" height="11" rx="3.5"/><path d="M12 8V4.5M12 4.5h.01M9.3 13h.01M14.7 13h.01M9.5 16.2h5M3 12.5v3M21 12.5v3"/>',
    tag: '<path d="M3.5 12.5v-8a1 1 0 0 1 1-1h8l8 8-9 9z"/><circle cx="8" cy="8" r="1.5"/>',
    mic: '<rect x="9" y="3.5" width="6" height="11" rx="3"/><path d="M5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21"/>',
    heart: '<path d="M12 20s-7.5-4.6-7.5-10A4.3 4.3 0 0 1 12 7.4 4.3 4.3 0 0 1 19.5 10c0 5.4-7.5 10-7.5 10z"/>',
    briefcase: '<rect x="3.5" y="7.5" width="17" height="12" rx="2.5"/><path d="M9 7.5v-2A1.5 1.5 0 0 1 10.5 4h3A1.5 1.5 0 0 1 15 5.5v2M3.5 13h17"/>',
    story: '<circle cx="12" cy="12" r="8.5" stroke-dasharray="4 2.2"/><circle cx="12" cy="12" r="4.5"/>'
  };
  function icon(name, cls) {
    var span = doc.createElement('span');
    span.className = cls == null ? 'row-icon' : (cls || 'ico');
    span.innerHTML = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + (P[name] || '') + '</svg>';
    return span;
  }
  function chevron() {
    var s = icon('chevron', 'row-chevron');
    return s;
  }

  /* ---------- avatars ---------- */
  function initials(name) {
    var parts = String(name || '?').trim().split(/\s+/).filter(Boolean);
    var first = parts[0] ? Array.from(parts[0])[0] : '?';
    var second = parts[1] ? Array.from(parts[1])[0] : '';
    return (first + second).toUpperCase();
  }
  function avatar(name, id, big) {
    var n = 0;
    String(id || name || '').split('').forEach(function (ch) { n = (n * 31 + ch.charCodeAt(0)) % 7; });
    return h('span', { class: 'avatar c' + n + (big ? ' big' : ''), 'aria-hidden': 'true', text: initials(name) });
  }

  /* ---------- rows and sections ---------- */
  // row({icon, title, sub, value, chevron, onclick, cls, badge, right})
  function row(o) {
    var tag = o.onclick ? 'button' : 'div';
    var el = h(tag, { class: 'row' + (o.icon || o.avatar ? ' with-icon' : '') + (o.cls ? ' ' + o.cls : ''), type: o.onclick ? 'button' : null });
    if (o.onclick) el.addEventListener('click', o.onclick);
    if (o.avatar) el.appendChild(o.avatar);
    else if (o.icon) el.appendChild(icon(o.icon));
    var main = h('div', { class: 'row-main' });
    var title = h('div', { class: 'row-title' });
    if (o.titleNode) title.appendChild(o.titleNode); else title.textContent = o.title || '';
    if (o.badge) title.appendChild(h('span', { class: 'badge' + (o.badgeMuted ? ' muted' : ''), text: o.badge }));
    main.appendChild(title);
    if (o.sub) main.appendChild(h('div', { class: 'row-sub', text: o.sub }));
    el.appendChild(main);
    if (o.value != null) el.appendChild(h('span', { class: 'row-value', text: o.value }));
    if (o.right) el.appendChild(o.right);
    if (o.chevron) el.appendChild(chevron());
    return el;
  }
  function list(rows) { return h('div', { class: 'list' }, rows); }
  function sectionTitle(text, action) {
    return h('div', { class: 'section-title' }, [h('span', { class: 'grow', text: text }), action || null]);
  }
  function note(text, cls) { return h('div', { class: 'note' + (cls ? ' ' + cls : '') }, text); }
  function hero(iconName, title, sub) {
    return h('div', { class: 'hero' }, [
      iconName ? icon(iconName, 'hero-icon') : null,
      h('div', { class: 'hero-title', text: title }),
      sub ? h('p', { class: 'hero-sub' }, sub) : null
    ]);
  }
  function switchControl(checked, onchange) {
    var input = h('input', { type: 'checkbox', role: 'switch' });
    input.checked = !!checked;
    input.addEventListener('change', function () { onchange(input.checked, input); });
    return h('label', { class: 'switch' }, [input, h('span', { class: 'track' })]);
  }
  // field({value, placeholder, max, multiline, prefix, oninput})
  function field(o) {
    var input = o.multiline ? h('textarea', { rows: o.rows || 3 }) : h('input', { type: o.type || 'text' });
    if (o.placeholder) input.setAttribute('placeholder', o.placeholder);
    if (o.autocomplete === false) { input.setAttribute('autocomplete', 'off'); input.setAttribute('autocapitalize', 'off'); input.setAttribute('spellcheck', 'false'); }
    input.value = o.value || '';
    var wrap = h('label', { class: 'field' + (o.prefix ? ' with-prefix' : '') }, [o.prefix ? h('span', { class: 'prefix', text: o.prefix }) : null, input]);
    var counter = null;
    if (o.max) {
      counter = h('span', { class: 'counter' });
      wrap.appendChild(counter);
    }
    function update() {
      if (counter) {
        var left = o.max - Array.from(input.value).length;
        counter.textContent = String(left);
        counter.classList.toggle('over', left < 0);
      }
      if (o.oninput) o.oninput(input.value);
    }
    input.addEventListener('input', update);
    update();
    wrap.input = input;
    return wrap;
  }
  function toast(text) {
    var t = h('div', { class: 'toast', role: 'status', text: text });
    doc.body.appendChild(t);
    setTimeout(function () { t.remove(); }, 2200);
  }
  function spinner() { return h('div', { class: 'boot' }, h('div', { class: 'spinner' })); }
  function errorState(err, retry) {
    return h('div', { class: 'state' }, [
      h('div', { class: 'state-title', text: 'Something went wrong' }),
      h('div', { text: (err && err.message) || 'Please try again.' }),
      retry ? h('button', { class: 'btn block', type: 'button', text: 'Try again', onclick: retry }) : null
    ]);
  }

  /* ---------- screens ---------- */
  var root = null;
  var stack = [];
  var mainHandler = null;

  function mainButton(text, handler, opts) {
    if (mainHandler) app.MainButton.offClick(mainHandler);
    mainHandler = handler;
    app.MainButton.onClick(handler);
    app.MainButton.setParams({ text: text, is_visible: true, is_active: !(opts && opts.disabled), is_progress_visible: false });
  }
  function hideMainButton() {
    if (mainHandler) app.MainButton.offClick(mainHandler);
    mainHandler = null;
    app.MainButton.setParams({ is_visible: false, is_progress_visible: false });
  }
  function busy(on) {
    if (on) app.MainButton.showProgress(); else app.MainButton.hideProgress();
  }

  function render() {
    var top = stack[stack.length - 1];
    if (!top) return;
    hideMainButton();
    root.textContent = '';
    if (stack.length > 1) app.BackButton.show(); else app.BackButton.hide();
    top.screen(root, top.args || {});
    window.scrollTo(0, 0);
  }
  function push(screen, args) { stack.push({ screen: screen, args: args }); render(); }
  function replace(screen, args) { stack.pop(); push(screen, args); }
  function pop() {
    if (stack.length <= 1) return;
    stack.pop();
    render();
  }
  function reset(screen, args) { stack = [{ screen: screen, args: args }]; render(); }

  function start(screen, args) {
    root = doc.getElementById('app');
    app.BackButton.onClick(pop);
    app.ready();
    app.expand();
    push(screen, args);
  }

  // load(promise, onData): shows a spinner until the data arrives, then lets
  // the screen render; errors show a retry state.
  function load(container, fetcher, onData) {
    container.textContent = '';
    container.appendChild(spinner());
    var mine = stack[stack.length - 1];
    fetcher().then(function (data) {
      if (stack[stack.length - 1] !== mine) return;
      container.textContent = '';
      onData(data);
    }, function (err) {
      if (stack[stack.length - 1] !== mine) return;
      container.textContent = '';
      container.appendChild(errorState(err, function () { load(container, fetcher, onData); }));
    });
  }

  function formatDate(unix) {
    if (!unix) return '';
    var d = new Date(unix * 1000);
    try {
      return d.toLocaleDateString('en-US', { year: 'numeric', month: 'long', day: 'numeric' });
    } catch (e) {
      return d.toISOString().slice(0, 10);
    }
  }
  function plural(n, one, many) { return n + ' ' + (n === 1 ? one : many); }

  window.UI = {
    h: h, append: append, icon: icon, avatar: avatar, row: row, list: list, sectionTitle: sectionTitle,
    note: note, hero: hero, switchControl: switchControl, field: field, toast: toast, spinner: spinner,
    errorState: errorState, mainButton: mainButton, hideMainButton: hideMainButton, busy: busy,
    push: push, pop: pop, replace: replace, reset: reset, start: start, load: load, render: render,
    formatDate: formatDate, plural: plural
  };
})();
