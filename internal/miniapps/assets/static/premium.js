/* @PremiumBot mini app: Premium status, plans, Stars, and the free monthly
   claim. Buying posts the plan's invoice into the chat with the bot (the
   same invoice /premium sends); the payment itself happens there. */
(function () {
  'use strict';

  var app = window.MiniApp;
  var ui = window.UI;
  var h = ui.h;
  var API = '../api/premium/';
  var body = document.body;
  var PRODUCT = body.getAttribute('data-product') || 'OwpenGram';
  var PREMIUM = body.getAttribute('data-premium') || (PRODUCT + ' Premium');
  var STARS = body.getAttribute('data-stars') || 'Stars';
  var BOT = body.getAttribute('data-bot-username') || 'premiumbot';
  var state = null;

  function call(method, path, data) { return app.api(API, method, path, data); }
  function loadState() { return call('GET', 'state').then(function (s) { state = s; return s; }); }
  function fail(err) {
    app.HapticFeedback.notificationOccurred('error');
    return app.showAlert((err && err.message) || 'Something went wrong. Please try again.');
  }
  function stars(n) { return n + ' ' + STARS; }
  function planLabel(p) { return p.label || ui.plural(p.months, 'month', 'months'); }

  /* ---------- artwork (our own, drawn here) ---------- */

  var starId = 0;
  function starArt(size) {
    var id = 'pg' + (++starId);
    var wrap = h('div', { class: 'star-hero' });
    var sparkles = [[14, 30, 1.6], [26, 74, 1.1], [40, 18, 1], [78, 12, 1.4], [92, 40, 1], [86, 80, 1.7], [64, 92, 1], [8, 60, 1.2], [96, 64, 1.1], [32, 50, .9], [70, 58, .8]];
    var dots = sparkles.map(function (s) {
      return '<circle cx="' + s[0] + '" cy="' + s[1] + '" r="' + s[2] + '" fill="#b9a6ff" opacity="' + (0.35 + (s[2] - 0.8) * 0.5).toFixed(2) + '"/>';
    }).join('');
    wrap.innerHTML =
      '<svg class="sparkles" viewBox="0 0 100 100" preserveAspectRatio="xMidYMid meet" aria-hidden="true">' + dots + '</svg>' +
      '<svg class="star" viewBox="0 0 120 120" aria-hidden="true">' +
      '<defs><linearGradient id="' + id + 'a" x1="0" y1="0" x2="1" y2="1">' +
      '<stop offset="0" stop-color="#7ad0ff"/><stop offset=".5" stop-color="#8a7bff"/><stop offset="1" stop-color="#d36bff"/></linearGradient>' +
      '<linearGradient id="' + id + 'b" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ffffff" stop-opacity=".55"/><stop offset="1" stop-color="#ffffff" stop-opacity="0"/></linearGradient></defs>' +
      '<polygon points="60,18 71.17,46.63 101.85,48.40 78.07,67.87 85.86,97.60 60,81 34.14,97.60 41.93,67.87 18.15,48.40 48.83,46.63" fill="url(#' + id + 'a)" stroke="url(#' + id + 'a)" stroke-width="12" stroke-linejoin="round"/>' +
      '<polygon points="60,26 68.5,48.5 93,50.5 60,62 27,50.5 51.5,48.5" fill="url(#' + id + 'b)" stroke-linejoin="round"/>' +
      '</svg>';
    if (size === 'small') wrap.classList.add('small');
    return wrap;
  }

  function tile(iconName, gradient, title, sub, onclick) {
    return h('button', { class: 'tile', type: 'button', onclick: onclick }, [
      h('span', { class: 'tile-icon ' + gradient }, ui.icon(iconName, '')),
      h('span', null, [h('div', { class: 'tile-title', text: title }), sub ? h('div', { class: 'tile-sub', text: sub }) : null])
    ]);
  }

  /* The feature list (titles, texts and the limit numbers in them) comes
     from the server's configuration in state.features; only the icon of
     each feature id is drawn here. */
  var FEATURE_ICONS = {
    double_limits: ['folder', 'g-blue'],
    more_upload: ['upload', 'g-violet'],
    longer_texts: ['text', 'g-teal'],
    emoji_status: ['smile', 'g-orange'],
    peer_colors: ['palette', 'g-pink'],
    profile_badge: ['badge', 'g-gold'],
    ai_compose: ['sparkle', 'g-red'],
    business: ['briefcase', 'g-blue'],
    saved_tags: ['tag', 'g-orange'],
    infinite_reactions: ['heart', 'g-pink'],
    voice_to_text: ['mic', 'g-violet'],
    translations: ['globe', 'g-teal'],
    stories: ['story', 'g-green'],
    support: ['star', 'g-green']
  };
  function featureIcon(f) {
    var i = FEATURE_ICONS[f.id] || ['star', 'g-violet'];
    return h('span', { class: 'tile-icon ' + i[1] }, ui.icon(i[0], ''));
  }

  /* ---------- home ---------- */

  function home(root) {
    ui.load(root, loadState, function (s) {
      root.appendChild(starArt());
      var active = s.premium.active;
      root.appendChild(h('div', { class: 'hero' }, [
        h('div', { class: 'hero-title', text: active ? PREMIUM + ' is active' : PREMIUM }),
        h('p', { class: 'hero-sub', text: active
          ? 'Your subscription is active until ' + ui.formatDate(s.premium.until) + '. Manage it in the chat with @' + BOT + '.'
          : 'Higher limits, larger uploads, AI tools and more. All prices are in ' + STARS + '.' })
      ]));
      if (active) {
        var latest = (s.history || []).filter(function (e) { return e.status === 'active'; })[0];
        root.appendChild(ui.list([ui.row({
          avatar: h('span', { class: 'tile-icon g-violet' }, ui.icon('star', '')),
          title: 'Subscription', value: latest ? ui.plural(latest.months, 'month', 'months') : '', chevron: true,
          onclick: function () { ui.push(subscription, {}); }
        })]));
      } else {
        root.appendChild(h('button', {
          class: 'btn block', type: 'button', text: s.plans.length ? 'Get Premium' : 'Plans unavailable', disabled: !s.plans.length,
          onclick: function () { ui.push(plans, {}); }
        }));
      }
      var tiles = [tile('gift', 'g-pink', 'Gift Premium', 'To a friend', function () { ui.push(giftPremium, {}); })];
      if (s.stars.available) {
        tiles.push(tile('star', 'g-orange', 'Buy ' + STARS, 'Balance: ' + s.stars.balance, function () { ui.push(buyStars, {}); }));
        tiles.push(tile('users', 'g-green', 'Gift ' + STARS, 'To a friend', function () { ui.push(giftStars, {}); }));
      }
      if (s.claim.available) {
        tiles.push(tile('sparkle', 'g-violet', 'Free ' + STARS, '+' + s.claim.amount + ' every month', claim));
      } else {
        tiles.push(tile('clock', 'g-blue', 'History', 'Your purchases', function () { ui.push(history, {}); }));
      }
      root.appendChild(h('div', { class: 'tiles' }, tiles));
      var strip = h('div', { class: 'features-strip' }, (s.features || []).slice(0, 8).map(featureIcon));
      root.appendChild(h('button', { class: 'features-card', type: 'button', onclick: function () { ui.push(features, {}); } }, [
        h('div', { class: 'features-head' }, [h('span', { class: 'grow', text: 'Premium features' }), ui.icon('chevron', 'row-chevron')]),
        strip
      ]));
      if (s.claim.available) {
        root.appendChild(h('div', { class: 'section-title' }));
        root.appendChild(ui.list([ui.row({ icon: 'clock', title: 'Purchase History', value: s.history.length ? String(s.history.length) : '', chevron: true, onclick: function () { ui.push(history, {}); } })]));
      }
    });
  }

  /* ---------- plans ---------- */

  function plans(root) {
    ui.load(root, loadState, function (s) {
      root.appendChild(starArt());
      root.appendChild(ui.hero(null, s.premium.active ? 'Extend Premium' : 'Get ' + PREMIUM,
        s.premium.active ? 'The new period starts when the current one ends.' : 'Choose a plan. Prices are in ' + STARS + '.'));
      if (!s.plans.length) {
        root.appendChild(ui.note('Premium plans are not available right now. Please try again later.'));
        return;
      }
      var selected = s.plans[s.plans.length - 1];
      var rows = s.plans.map(function (p) {
        var r = ui.row({
          avatar: h('span', { class: 'radio' }), title: planLabel(p), sub: ui.plural(p.days, 'day', 'days'),
          right: h('span', { class: 'price', text: stars(p.stars) }), cls: 'plan',
          onclick: function () { selected = p; app.HapticFeedback.selectionChanged(); paint(); }
        });
        r.plan = p;
        return r;
      });
      function paint() {
        rows.forEach(function (r) { r.classList.toggle('selected', r.plan === selected); });
        app.MainButton.setText('Subscribe for ' + stars(selected.stars));
      }
      root.appendChild(ui.list(rows));
      var bal = s.stars.available ? ' Your balance: ' + stars(s.stars.balance) + '.' : '';
      root.appendChild(ui.note('We post the invoice in the chat with @' + BOT + ' and you confirm the payment there.' + bal));
      ui.mainButton('Subscribe', function () {
        ui.busy(true);
        call('POST', 'invoice', { months: selected.months }).then(function () {
          ui.busy(false);
          app.HapticFeedback.notificationOccurred('success');
          return app.showPopup({
            title: 'Invoice sent',
            message: 'The invoice for ' + planLabel(selected) + ' is in the chat with @' + BOT + '. Tap “Pay” there to complete the purchase.',
            buttons: [{ id: 'chat', type: 'default', text: 'Go to Chat' }]
          }).then(function () { app.close(); });
        }, function (err) { ui.busy(false); fail(err); });
      });
      paint();
    });
  }

  /* ---------- subscription ---------- */

  function subscription(root) {
    var s = state;
    if (!s) { ui.replace(home, {}); return; }
    var latest = (s.history || []).filter(function (e) { return e.status === 'active'; })[0];
    root.appendChild(starArt());
    root.appendChild(ui.hero(null, latest ? ui.plural(latest.months, 'month', 'months') + ' of Premium' : PREMIUM,
      s.premium.active ? 'Valid until ' + ui.formatDate(s.premium.until) + '.' : 'Premium is not active.'));
    root.appendChild(h('p', { class: 'hero-sub center', text: 'Manage your subscription in the chat with @' + BOT + ': /status, /history, /premium.' }));
    ui.mainButton('Extend Premium', function () { ui.push(plans, {}); });
  }

  /* ---------- gifts and Stars ---------- */

  function giftPremium(root) {
    root.appendChild(ui.hero('gift', 'Gift Premium',
      'Open the profile of the person you want to surprise and choose “Gift Premium”, or go to Settings → ' + PREMIUM + ' → Gift Premium. You pick the recipient and pay there.'));
    var s = state;
    if (s && s.plans.length) {
      root.appendChild(ui.sectionTitle('Prices'));
      root.appendChild(ui.list(s.plans.map(function (p) {
        return ui.row({ title: planLabel(p), right: h('span', { class: 'price', text: stars(p.stars) }) });
      })));
      root.appendChild(ui.note('The gift is paid from your ' + STARS + ' balance.'));
    }
    ui.mainButton('Got It', function () { ui.pop(); });
  }

  function giftStars(root) {
    root.appendChild(ui.hero('users', 'Gift ' + STARS,
      'Go to Settings → My ' + STARS + ' → Gift ' + STARS + ' and pick a contact, or open the person’s profile and send them a gift. You confirm the payment there.'));
    ui.mainButton('Got It', function () { ui.pop(); });
  }

  function buyStars(root) {
    var s = state;
    root.appendChild(ui.hero('star', STARS, 'Use ' + STARS + ' to buy Premium, send gifts and pay bots.'));
    if (s && s.stars.available) {
      root.appendChild(h('div', { class: 'big-number', text: String(s.stars.balance) }));
      root.appendChild(h('p', { class: 'hero-sub center', text: 'Your balance' }));
    }
    root.appendChild(ui.note('To buy more, open Settings → My ' + STARS + ' and choose a package. The purchase happens in the app.'));
    ui.mainButton('Got It', function () { ui.pop(); });
  }

  function claim() {
    call('POST', 'claim', {}).then(function (res) {
      var next = res.next_at ? ui.formatDate(res.next_at) : '';
      if (res.outcome === 'granted') {
        app.HapticFeedback.notificationOccurred('success');
        app.showAlert('You claimed ' + stars(res.amount) + '! Your balance is now ' + res.balance + '.' + (next ? ' Next claim on ' + next + '.' : ''));
      } else if (res.outcome === 'already_claimed') {
        app.HapticFeedback.notificationOccurred('warning');
        app.showAlert('You already claimed your free ' + STARS + '.' + (next ? ' Next claim on ' + next + '.' : ''));
      } else {
        app.showAlert('The free ' + STARS + ' claim is not available for this account right now.');
      }
      ui.render();
    }, fail);
  }

  /* ---------- history and features ---------- */

  var SOURCES = { purchase: 'Purchase', gift: 'Gift', admin: 'Granted by the server' };
  var STATUSES = { active: 'Active', expired: 'Expired', revoked: 'Revoked', refunded: 'Refunded' };

  function history(root) {
    ui.load(root, loadState, function (s) {
      root.appendChild(ui.hero('clock', 'Purchase History', 'Your latest Premium periods.'));
      if (!s.history.length) {
        root.appendChild(ui.note('You have no Premium purchases yet.'));
        return;
      }
      root.appendChild(ui.list(s.history.map(function (e) {
        return ui.row({
          title: ui.plural(e.months, 'month', 'months') + ' · ' + (SOURCES[e.source] || e.source),
          sub: ui.formatDate(e.starts_at) + ' – ' + ui.formatDate(e.expires_at),
          value: STATUSES[e.status] || e.status
        });
      })));
    });
  }

  function features(root) {
    ui.load(root, function () { return state ? Promise.resolve(state) : loadState(); }, function (s) {
      root.appendChild(ui.hero('star', 'Premium features', 'What ' + PREMIUM + ' adds on this server.'));
      root.appendChild(ui.list((s.features || []).map(function (f) {
        return ui.row({ avatar: featureIcon(f), title: f.title, sub: f.text });
      })));
      ui.mainButton(s.premium.active ? 'Got It' : 'Get Premium', function () {
        if (s.premium.active) ui.pop(); else ui.push(plans, {});
      });
    });
  }

  /* ---------- start ---------- */

  var screens = { plans: plans, history: history, features: features, gift: giftPremium, stars: buyStars, giftstars: giftStars };
  ui.start(home, {});
  var sp = (app.initDataUnsafe.start_param || '').toLowerCase();
  if (sp === 'subscription') {
    loadState().then(function () { ui.push(subscription, {}); }, function () {});
  } else if (screens[sp]) {
    ui.push(screens[sp], {});
  }
  if (!app.initData) {
    document.getElementById('app').prepend(ui.note('Open this mini app from the chat with @' + BOT + '.', 'warn'));
  }
})();
