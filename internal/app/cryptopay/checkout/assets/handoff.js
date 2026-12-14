// NOWPayments checkout hand-off (internal/app/cryptopay/checkout). The apps
// need payment credentials before their Pay button: this page hands them
// {"type":"owpengram_crypto","checkout":<token>} at once and shows nothing.
// The payment itself happens after Pay, on NOWPayments' page, which the
// apps open as the payment's verification page.
(function () {
  'use strict';

  var token = location.pathname.split('/')[2] || '';
  var fallback = document.getElementById('fallback');
  if (!/^[A-Za-z0-9_-]{43}$/.test(token)) {
    fallback.hidden = false;
    return;
  }
  var data = {
    title: 'Crypto via NOWPayments',
    credentials: { type: 'owpengram_crypto', checkout: token }
  };
  var sent = false;
  // Telegram Desktop, Android and iOS listen on TelegramWebviewProxy; the
  // web client frames the page and listens for postMessage.
  try {
    if (window.TelegramWebviewProxy && window.TelegramWebviewProxy.postEvent) {
      window.TelegramWebviewProxy.postEvent('payment_form_submit', JSON.stringify(data));
      sent = true;
    }
  } catch (e) { /* not in an app WebView */ }
  try {
    if (window.parent && window.parent !== window) {
      window.parent.postMessage(JSON.stringify({ eventType: 'payment_form_submit', eventData: data }), '*');
      sent = true;
    }
  } catch (e) { /* not framed */ }
  // Opened outside an app (or the app did not take it): say what to do.
  setTimeout(function () { fallback.hidden = false; }, sent ? 4000 : 0);
})();
