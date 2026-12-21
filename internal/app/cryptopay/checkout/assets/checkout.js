// Checkout page (internal/app/cryptopay/checkout), the full version: served
// while no provider takes payments (it says so) and for a checkout credited
// through the removed server wallet. The buyer picks a way to pay (or goes
// straight to the only one) and pays on that provider's hosted page. The
// token in the URL is the only key; once the Stars are credited the page
// hands the app {"type":"owpengram_crypto","checkout":<token>} as the
// payment credentials (payment_form_submit), and payments.sendPaymentForm
// checks them.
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
  var autoOpened = false; // the only method's page was opened automatically once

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
      title: 'Payment',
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

  function methods(st) { return (st && st.methods) || []; }

  function render(st) {
    state = st;
    showError('');
    $('eyebrow').textContent = st.gift ? 'Gift' : 'Buy';
    $('title').textContent = fmtStars(st.stars);
    $('price').textContent = st.usd;
    var inv = st.invoice;
    if (st.paid) {
      show('off', false);
      show('choose', false);
      show('provider', false);
      show('secure', false);
      show('paid', true);
      $('paid-text').textContent = st.gift
        ? fmtStars(st.stars) + ' have been sent as a gift.'
        : fmtStars(st.stars) + ' have been added to your balance.';
      if (inv && inv.tx_url) { $('tx-link').href = inv.tx_url; show('tx-link', true); }
      stopPolling();
      submitForm();
      return;
    }
    var open = inv && inv.provider && providerOpenable(inv);
    if (!methods(st).length && !open) {
      // No provider takes payments on this server.
      show('choose', false);
      show('provider', false);
      show('secure', false);
      show('off', true);
      stopPolling();
      return;
    }
    show('off', false);
    show('secure', true);
    if (!inv || !inv.provider) {
      show('provider', false);
      show('choose', true);
      return;
    }
    show('choose', inv.status === 'expired' && methods(st).length > 0);
    renderProvider(inv);
  }

  // Hosted provider: the buyer pays on the provider's page, which returns
  // here; this page then follows the payment.
  function providerOpenable(inv) {
    if (!inv) { return false; }
    var now = Date.now() / 1000;
    return inv.status === 'seen' || inv.status === 'underpaid' || inv.status === 'paid' ||
      (inv.status === 'pending' && !(inv.expires_at && inv.expires_at < now));
  }

  function providerStatus(inv) {
    switch (inv.status) {
      case 'pending':
        return ['', 'Waiting for your payment… This page updates by itself.'];
      case 'seen':
        return ['', 'Payment received' + (inv.pay_currency ? ' (' + inv.pay_currency + ')' : '') + ', waiting for it to complete…'];
      case 'underpaid':
        return ['warn', 'Only part of the amount was paid' + (inv.actually_paid ? ' (' + inv.actually_paid + ' ' + (inv.pay_currency || '') + ')' : '') +
          '. It is not credited automatically: contact support with this page\'s address.'];
      case 'paid':
        return ['warn', 'Payment received. It needs a manual check before your ' + starsName + ' are added: contact support if this takes long.'];
      case 'expired':
        return ['warn', 'This payment has expired or failed. Choose how to pay to start a new one.'];
      default:
        return ['', ''];
    }
  }

  function renderProvider(inv) {
    show('provider', true);
    show('np-sandbox', !!inv.testnet);
    var open = providerOpenable(inv);
    var s = providerStatus(inv);
    $('np-status').className = 'status ' + s[0];
    $('np-status').textContent = s[1];
    show('np-status', !!s[1]);
    $('np-title').textContent = open ? 'Pay ' + inv.amount : 'Payment';
    $('np-text').textContent = inv.provider_name ? 'Processed by ' + inv.provider_name + '.' : '';
    $('np-open').textContent = inv.pay_url ? 'Open the payment page' : 'Continue to payment';
    show('np-open', open && (inv.status === 'pending' || !inv.pay_url));
    show('np-check', inv.status !== 'expired');
  }

  function goTo(url) {
    if (!/^https:\/\//i.test(url || '')) {
      showError('The payment page could not be opened. Try again in a minute.');
      return;
    }
    location.assign(url);
  }

  function setBusy(on) {
    busy = on;
    Array.prototype.forEach.call(document.querySelectorAll('.method'), function (b) { b.disabled = on; });
    $('np-open').disabled = on;
  }

  function pay(method) {
    if (busy) { return; }
    setBusy(true);
    api('POST', '/invoice', { coin: method }).then(function (st) {
      render(st);
      startPolling();
      if (st.invoice && st.invoice.pay_url && !st.paid) { goTo(st.invoice.pay_url); }
    }).catch(function (e) { showError(e.message); }).then(function () { setBusy(false); });
  }

  function openProvider() {
    var inv = state && state.invoice;
    if (inv && inv.provider && inv.pay_url && providerOpenable(inv)) {
      goTo(inv.pay_url);
      return;
    }
    if (inv && inv.provider) { pay(inv.provider); }
  }

  function refresh() {
    return api('GET', '/state').then(render).catch(function (e) {
      showError(e.message);
      if (e.code === 'CHECKOUT_NOT_FOUND') {
        stopPolling();
        show('off', false); show('choose', false); show('provider', false); show('secure', false);
      }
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

  Array.prototype.forEach.call(document.querySelectorAll('.method'), function (b) {
    b.addEventListener('click', function () { pay(b.getAttribute('data-method')); });
  });
  $('np-open').addEventListener('click', openProvider);
  $('np-check').addEventListener('click', function () {
    var b = this;
    b.disabled = true;
    api('POST', '/check').then(render).catch(function (e) { showError(e.message); })
      .then(function () { setTimeout(function () { b.disabled = false; }, 5000); });
  });

  if (!/^[A-Za-z0-9_-]{43}$/.test(token)) {
    showError('This payment link is not valid.');
    show('off', false); show('choose', false); show('secure', false);
    return;
  }
  // With one way to pay a new checkout goes straight to its page. Once it
  // has an invoice (the buyer came back from the hosted page, whose return
  // URLs are this page, or reopened the form) the page follows the payment
  // and offers a button instead, so it never bounces back by itself.
  refresh().then(function () {
    if (state && !state.paid && state.invoice) { startPolling(); }
    var ms = methods(state);
    if (state && !state.paid && !state.invoice && ms.length === 1 && !autoOpened) {
      autoOpened = true;
      pay(ms[0].id);
    }
  });
  document.addEventListener('visibilitychange', function () {
    if (!document.hidden && state && !state.paid) { refresh(); }
  });
})();
