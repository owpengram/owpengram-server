// Crypto checkout page (internal/app/cryptopay/checkout). The token in the
// URL is the only key; once the Stars are credited the page hands the app
// {"type":"owpengram_crypto","checkout":<token>} as the payment credentials
// (payment_form_submit), and payments.sendPaymentForm checks them.
(function () {
  'use strict';

  var parts = location.pathname.split('/');
  var token = parts[2] || '';
  var base = '/pay/' + encodeURIComponent(token);
  var starsName = document.body.getAttribute('data-stars') || 'Stars';
  var state = null;
  var submitted = false;
  var pollTimer = 0;
  var busy = false;

  function $(id) { return document.getElementById(id); }
  function show(id, on) { $(id).hidden = !on; }

  function api(method, path, body) {
    var opts = { method: method, headers: {}, cache: 'no-store', credentials: 'omit' };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    return fetch(base + path, opts).then(function (res) {
      return res.json().catch(function () { return {}; }).then(function (data) {
        if (!res.ok) {
          var err = new Error(data.message || 'Something went wrong. Try again in a minute.');
          err.code = data.error || '';
          throw err;
        }
        return data;
      });
    });
  }

  function showError(msg) {
    $('error').textContent = msg;
    show('error', !!msg);
  }

  // The apps' payment WebViews (Telegram Desktop, Android, iOS) listen on
  // TelegramWebviewProxy; the web client frames the page and listens for
  // postMessage.
  function submitForm() {
    if (submitted) { return; }
    submitted = true;
    var data = {
      title: 'Crypto',
      credentials: { type: 'owpengram_crypto', checkout: token }
    };
    try {
      if (window.TelegramWebviewProxy && window.TelegramWebviewProxy.postEvent) {
        window.TelegramWebviewProxy.postEvent('payment_form_submit', JSON.stringify(data));
      }
    } catch (e) { /* not in an app WebView */ }
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage(JSON.stringify({ eventType: 'payment_form_submit', eventData: data }), '*');
      }
    } catch (e) { /* not framed */ }
  }

  function fmtStars(n) {
    return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ',') + ' ' + starsName;
  }

  function statusText(inv) {
    var now = Date.now() / 1000;
    switch (inv.status) {
      case 'pending':
        if (inv.expires_at && inv.expires_at < now) {
          return ['warn', 'This address has expired. Choose a coin again to get a new one.'];
        }
        return ['', 'Waiting for your payment… This page updates by itself.'];
      case 'seen':
        return ['', 'Payment found, waiting for confirmations (' + inv.confirmations + ' of ' + inv.required + ')…'];
      case 'underpaid':
        return ['warn', 'Received ' + inv.received + ' ' + inv.symbol + ' so far. Send the remaining ' +
          (inv.remaining || '') + ' ' + inv.symbol + ' to the same address.'];
      case 'paid':
        return ['ok', 'Payment confirmed. Adding your ' + starsName + '…'];
      case 'expired':
        return ['warn', 'This address has expired. Choose a coin again to get a new one.'];
      default:
        return ['ok', 'Paid.'];
    }
  }

  function render(st) {
    state = st;
    showError('');
    $('title').textContent = (st.gift ? 'Gift ' : 'Buy ') + fmtStars(st.stars);
    $('price').textContent = st.usd + ' · pay with crypto';
    var inv = st.invoice;
    if (st.paid) {
      show('coins', false);
      show('invoice', false);
      show('paid', true);
      $('paid-text').textContent = st.gift
        ? fmtStars(st.stars) + ' have been sent as a gift.'
        : fmtStars(st.stars) + ' have been added to your balance.';
      if (inv && inv.tx_url) { $('tx-link').href = inv.tx_url; show('tx-link', true); }
      stopPolling();
      submitForm();
      return;
    }
    var choosing = !inv || inv.status === 'expired' || (inv.status === 'pending' && inv.expires_at < Date.now() / 1000);
    renderCoins(st);
    if (!inv) {
      show('invoice', false);
      show('coins', true);
      return;
    }
    show('coins', choosing);
    show('invoice', true);
    $('amount').textContent = inv.remaining || inv.amount;
    $('symbol').textContent = inv.symbol;
    $('pay-title').textContent = inv.remaining ? 'Send the remaining' : 'Send exactly';
    $('network').textContent = 'Network: ' + inv.chain;
    show('testnet', !!inv.testnet);
    $('address').value = inv.address;
    if (inv.qr) { $('qr').src = inv.qr; show('qr', true); } else { show('qr', false); }
    if (inv.payment_uri) { $('wallet-link').href = inv.payment_uri; show('wallet-link', true); } else { show('wallet-link', false); }
    var s = statusText(inv);
    $('status').className = 'status ' + s[0];
    $('status').textContent = s[1];
    show('change', inv.status === 'pending' && st.coins.length > 1 && st.invoices < st.max);
  }

  function renderCoins(st) {
    var list = $('coin-list');
    list.textContent = '';
    if (!st.coins.length) {
      var p = document.createElement('p');
      p.className = 'muted';
      p.textContent = 'Crypto payments are turned off on this server right now.';
      list.appendChild(p);
      return;
    }
    st.coins.forEach(function (c) {
      var b = document.createElement('button');
      b.type = 'button';
      var name = document.createElement('span');
      name.textContent = c.symbol;
      var net = document.createElement('span');
      net.className = 'muted small';
      net.textContent = c.chain + (c.testnet ? ' (testnet)' : '');
      b.appendChild(name);
      b.appendChild(net);
      b.setAttribute('aria-label', c.symbol + ', ' + net.textContent);
      b.addEventListener('click', function () { chooseCoin(c.key); });
      list.appendChild(b);
    });
  }

  function chooseCoin(key) {
    if (busy) { return; }
    busy = true;
    api('POST', '/invoice', { coin: key }).then(function (st) {
      render(st);
      startPolling();
    }).catch(function (e) { showError(e.message); }).then(function () { busy = false; });
  }

  function refresh() {
    return api('GET', '/state').then(render).catch(function (e) {
      showError(e.message);
      if (e.code === 'CHECKOUT_NOT_FOUND') { stopPolling(); show('coins', false); show('invoice', false); }
    });
  }

  function startPolling() {
    stopPolling();
    pollTimer = setInterval(function () {
      if (!document.hidden) { refresh(); }
    }, 5000);
  }

  function stopPolling() {
    if (pollTimer) { clearInterval(pollTimer); pollTimer = 0; }
  }

  function toast() {
    show('copied', true);
    setTimeout(function () { show('copied', false); }, 1400);
  }

  function copy(text) {
    function fallback() {
      var el = document.createElement('textarea');
      el.value = text;
      el.setAttribute('readonly', '');
      el.className = 'offscreen';
      document.body.appendChild(el);
      el.select();
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      document.body.removeChild(el);
      if (ok) { toast(); } else { $('address').select(); }
    }
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(toast, fallback);
    } else {
      fallback();
    }
  }

  document.addEventListener('click', function (ev) {
    var t = ev.target.closest ? ev.target.closest('[data-copy]') : null;
    if (!t || !state || !state.invoice) { return; }
    var inv = state.invoice;
    copy(t.getAttribute('data-copy') === 'amount' ? (inv.remaining || inv.amount) : inv.address);
  });
  $('address').addEventListener('focus', function () { this.select(); });
  $('check').addEventListener('click', function () {
    var b = this;
    b.disabled = true;
    api('POST', '/check').then(render).catch(function (e) { showError(e.message); })
      .then(function () { setTimeout(function () { b.disabled = false; }, 3000); });
  });
  $('change').addEventListener('click', function () { show('coins', true); });

  if (!/^[A-Za-z0-9_-]{43}$/.test(token)) {
    showError('This payment link is not valid.');
    return;
  }
  refresh().then(function () {
    if (state && !state.paid && state.invoice) { startPolling(); }
  });
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && state && !state.paid) { refresh(); }
  });
})();
