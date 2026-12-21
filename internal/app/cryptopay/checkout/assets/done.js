// The payment provider's return page (internal/app/cryptopay/checkout): it
// waits until the checkout is credited and then tells the app the payment
// is done. The apps show the provider's page as the payment's verification
// page and close it on their own signal: Telegram Desktop and iOS on a t.me
// navigation, the web client on web_app_open_tg_link; Android closes it
// when the payment receipt from the form's bot arrives, so there the page
// only waits.
(function () {
  'use strict';

  var token = location.pathname.split('/')[2] || '';
  var base = '/pay/' + encodeURIComponent(token);
  // NOWPayments appends the payment id to its return URL; the server reads
  // that payment from NOWPayments (it never trusts the id) and credits it
  // even if NOWPayments' notification never arrives.
  var npMatch = /[?&]NP_id=(\d{1,32})(?:&|$)/.exec(location.search || '');
  var check = '/check' + (npMatch ? '?NP_id=' + npMatch[1] : '');
  var body = document.body;
  var bot = body.getAttribute('data-bot') || '';
  var starsName = body.getAttribute('data-stars') || 'Stars';
  var ua = navigator.userAgent || '';
  var android = /Android/i.test(ua);
  var ios = /iPhone|iPad|iPod/i.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
  var framed = false;
  try { framed = window.parent !== window; } catch (e) { framed = true; }
  var appView = !!(window.TelegramWebviewProxy && window.TelegramWebviewProxy.postEvent);
  var timer = 0;
  var polls = 0;
  var finished = false;

  function $(id) { return document.getElementById(id); }

  function api(method, path) {
    return fetch(base + path, { method: method, cache: 'no-store', credentials: 'omit' }).then(function (res) {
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

  function fmtStars(n) {
    return String(n).replace(/\B(?=(\d{3})+(?!\d))/g, ',') + ' ' + starsName;
  }

  function providerName(inv) {
    return (inv && inv.provider_name) || 'the payment provider';
  }

  function waiting(title, text, cls, payURL) {
    $('wait-title').textContent = title;
    $('spinner').hidden = cls === 'warn';
    $('status').className = 'status' + (cls ? ' ' + cls : '');
    $('status').textContent = text;
    var back = $('back');
    if (payURL && /^https:\/\//i.test(payURL)) {
      back.href = payURL;
      back.hidden = false;
    } else {
      back.hidden = true;
    }
  }

  function finish() {
    if (finished) { return; }
    finished = true;
    if (framed) {
      try {
        window.parent.postMessage(JSON.stringify({ eventType: 'web_app_open_tg_link', eventData: { path_full: '/' + bot } }), '*');
      } catch (e) { /* not framed after all */ }
      return;
    }
    if (android) {
      // The app closes this page itself (payment receipt message).
      setTimeout(function () { $('paid-hint').hidden = false; }, 4000);
      return;
    }
    // Telegram Desktop injects TelegramWebviewProxy; the iOS verification
    // page is a plain in-app WebView (no "Safari/" in its user agent).
    if (bot && (appView || (ios && !/Safari\//.test(ua)))) {
      location.replace('https://t.me/' + encodeURIComponent(bot));
      return;
    }
    $('paid-hint').hidden = false;
  }

  function render(st) {
    var inv = st.invoice;
    if (st.paid) {
      stop();
      $('wait').hidden = true;
      $('paid').hidden = false;
      $('paid-text').textContent = st.gift
        ? fmtStars(st.stars) + ' have been sent as a gift.'
        : fmtStars(st.stars) + ' have been added to your balance.';
      setTimeout(finish, 600);
      return;
    }
    if (!inv) {
      waiting('Checking your payment…', 'This page updates by itself.', '', '');
      return;
    }
    switch (inv.status) {
      case 'paid':
        waiting('Payment confirmed', 'Adding your ' + starsName + '…', 'ok', '');
        break;
      case 'seen':
        waiting('Payment found', 'Waiting for ' + providerName(inv) + ' to confirm it… This page updates by itself.', '', '');
        break;
      case 'underpaid':
        waiting('Partly paid', 'Only part of the amount was paid' +
          (inv.actually_paid ? ' (' + inv.actually_paid + ' ' + (inv.pay_currency || '') + ')' : '') +
          '. Pay the rest on the payment page, or contact support.', 'warn', inv.pay_url);
        break;
      case 'expired':
        waiting('Not paid', 'This payment has expired or failed. Close this page and start again.', 'warn', '');
        stop();
        break;
      default:
        waiting('Not paid yet', 'If you have paid, this page updates by itself once ' + providerName(inv) + ' confirms it.', '', inv.pay_url);
    }
  }

  function refresh() {
    polls++;
    var req = polls % 4 === 0 ? api('POST', check) : api('GET', '/state');
    return req.then(render).catch(function (e) {
      if (e.code === 'CHECKOUT_NOT_FOUND') {
        stop();
        $('wait').hidden = true;
        $('error').textContent = e.message;
        $('error').hidden = false;
      }
    });
  }

  function stop() {
    if (timer) { clearInterval(timer); timer = 0; }
  }

  if (!/^[A-Za-z0-9_-]{43}$/.test(token)) {
    $('wait').hidden = true;
    $('error').textContent = 'This payment link is not valid.';
    $('error').hidden = false;
    return;
  }
  api('POST', check).then(render).catch(function () { return refresh(); });
  timer = setInterval(function () {
    if (!document.hidden) { refresh(); }
  }, 3000);
})();
