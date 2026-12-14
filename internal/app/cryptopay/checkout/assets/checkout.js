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
  var npAuto = false; // the hosted page was opened automatically once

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
    $('price').textContent = st.usd + (st.provider ? ' · pay with crypto via NOWPayments' : ' · pay with crypto');
    var inv = st.invoice;
    if (st.paid) {
      show('coins', false);
      show('invoice', false);
      show('provider', false);
      show('paid', true);
      $('paid-text').textContent = st.gift
        ? fmtStars(st.stars) + ' have been sent as a gift.'
        : fmtStars(st.stars) + ' have been added to your balance.';
      if (inv && inv.tx_url) { $('tx-link').href = inv.tx_url; show('tx-link', true); }
      stopPolling();
      submitForm();
      return;
    }
    if (st.provider && (!inv || inv.provider)) {
      renderProvider(st, inv);
      return;
    }
    show('provider', false);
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

  // Hosted provider (NOWPayments): the buyer pays on the provider's page,
  // which returns here; this page then follows the payment like any other.
  function providerOpenable(inv) {
    if (!inv) { return false; }
    var now = Date.now() / 1000;
    return inv.status === 'seen' || inv.status === 'underpaid' || inv.status === 'paid' ||
      (inv.status === 'pending' && !(inv.expires_at && inv.expires_at < now));
  }

  function providerStatus(inv) {
    switch (inv.status) {
      case 'pending':
        return ['', 'Waiting for your payment on NOWPayments… This page updates by itself.'];
      case 'seen':
        return ['', 'Payment received by NOWPayments' + (inv.pay_currency ? ' (' + inv.pay_currency + ')' : '') + ', waiting for it to complete…'];
      case 'underpaid':
        return ['warn', 'NOWPayments reports a partial payment' + (inv.actually_paid ? ' (' + inv.actually_paid + ' ' + (inv.pay_currency || '') + ')' : '') +
          '. It is not credited automatically: contact support with this page\'s address.'];
      case 'paid':
        return ['warn', 'Payment received. It needs a manual check before your ' + starsName + ' are added: contact support if this takes long.'];
      case 'expired':
        return ['warn', 'This payment has expired or failed. Start a new one.'];
      default:
        return ['', ''];
    }
  }

  function renderProvider(st, inv) {
    show('coins', false);
    show('invoice', false);
    show('provider', true);
    show('np-sandbox', !!(inv && inv.testnet));
    var open = providerOpenable(inv);
    if (!inv) {
      $('np-title').textContent = 'Pay on NOWPayments';
      show('np-status', false);
      $('np-open').textContent = 'Continue to payment';
      show('np-open', true);
      show('np-check', false);
      return;
    }
    var s = providerStatus(inv);
    $('np-status').className = 'status ' + s[0];
    $('np-status').textContent = s[1];
    show('np-status', !!s[1]);
    $('np-title').textContent = open ? 'Pay ' + inv.amount + ' on NOWPayments' : 'Pay on NOWPayments';
    $('np-open').textContent = open ? (inv.pay_url ? 'Open the payment page' : 'Continue to payment') : 'Start a new payment';
    show('np-open', inv.status === 'pending' || inv.status === 'expired' || (open && !inv.pay_url));
    show('np-check', inv.status !== 'expired');
  }

  function goTo(url) {
    if (!/^https:\/\//i.test(url || '')) {
      showError('The payment page could not be opened. Try again in a minute.');
      return;
    }
    location.assign(url);
  }

  function openProvider() {
    var inv = state && state.invoice;
    if (inv && inv.provider && inv.pay_url && providerOpenable(inv)) {
      goTo(inv.pay_url);
      return;
    }
    if (busy) { return; }
    busy = true;
    $('np-open').disabled = true;
    api('POST', '/invoice', { coin: 'nowpayments' }).then(function (st) {
      npAuto = true;
      render(st);
      startPolling();
      if (st.invoice && st.invoice.pay_url && !st.paid) { goTo(st.invoice.pay_url); }
    }).catch(function (e) { showError(e.message); }).then(function () {
      busy = false;
      $('np-open').disabled = false;
    });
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
      if (e.code === 'CHECKOUT_NOT_FOUND') { stopPolling(); show('coins', false); show('invoice', false); show('provider', false); }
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
  $('np-open').addEventListener('click', openProvider);
  $('np-check').addEventListener('click', function () {
    var b = this;
    b.disabled = true;
    api('POST', '/check').then(render).catch(function (e) { showError(e.message); })
      .then(function () { setTimeout(function () { b.disabled = false; }, 5000); });
  });

  if (!/^[A-Za-z0-9_-]{43}$/.test(token)) {
    showError('This payment link is not valid.');
    return;
  }
  // A new checkout goes straight to the hosted page. Once it has an
  // invoice (the buyer came back from the hosted page, whose return URLs
  // are this page, or reopened the form) the page follows the payment and
  // offers a button instead, so it never bounces back by itself.
  refresh().then(function () {
    if (state && !state.paid && state.invoice) { startPolling(); }
    if (state && state.provider && !state.paid && !state.invoice && !npAuto) {
      npAuto = true;
      openProvider();
    }
  });
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && state && !state.paid) { refresh(); }
  });
})();
