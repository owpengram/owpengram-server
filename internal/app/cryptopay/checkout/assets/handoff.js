// Checkout hand-off (internal/app/cryptopay/checkout). The apps need payment
// credentials before their Pay button: this page hands them
// {"type":"owpengram_crypto","checkout":<token>,"method":<method>}. With one
// way to pay it does so at once (showing the purchase); with several the buyer
// picks one first ("Choose how to pay"). The payment itself happens after
// Pay, on the chosen provider's page, which the apps open as the payment's
// verification page.
(function () {
  'use strict';

  var token = location.pathname.split('/')[2] || '';
  var fallback = document.getElementById('fallback');
  var body = document.body;
  if (!/^[A-Za-z0-9_-]{43}$/.test(token)) {
    fallback.hidden = false;
    return;
  }

  function handOff(method, title) {
    var data = {
      title: title || 'Payment',
      credentials: { type: 'owpengram_crypto', checkout: token, method: method }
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
  }

  var buttons = document.querySelectorAll('.method');
  var only = body.getAttribute('data-method');
  if (only) {
    Array.prototype.forEach.call(buttons, function (b) { b.classList.add('chosen'); b.disabled = true; });
    handOff(only, body.getAttribute('data-title'));
    return;
  }
  Array.prototype.forEach.call(buttons, function (b) {
    b.addEventListener('click', function () {
      Array.prototype.forEach.call(buttons, function (o) { o.classList.toggle('chosen', o === b); });
      handOff(b.getAttribute('data-method'), b.getAttribute('data-title'));
    });
  });
})();
