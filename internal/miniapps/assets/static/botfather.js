/* @BotFather mini app. Every change goes through /miniapps/api/botfather/,
   which calls the same service functions as the chat commands. */
(function () {
  'use strict';

  var app = window.MiniApp;
  var ui = window.UI;
  var h = ui.h;
  var API = '../api/botfather/';
  var limits = { bots: 20, name: 64, about: 120, description: 512, commands: 100, command_description: 256, inline_placeholder: 128, menu_button_text: 64, menu_button_url: 512 };

  function call(method, path, body) { return app.api(API, method, path, body); }
  function getBot(id) {
    return call('GET', 'bots/' + id).then(function (d) { if (d.limits) limits = d.limits; return d.bot; });
  }
  function fail(err) {
    app.HapticFeedback.notificationOccurred('error');
    return app.showAlert((err && err.message) || 'Something went wrong. Please try again.');
  }
  function soon() { ui.toast('Not available on this server yet'); }

  /* ---------- home: my bots ---------- */

  function home(root) {
    root.appendChild(ui.hero('robot', 'BotFather',
      'BotFather is the one bot to rule them all. Use it to create new bot accounts and manage your existing bots.'));
    var input = h('input', { type: 'search', placeholder: 'Search', 'aria-label': 'Search bots' });
    var search = h('label', { class: 'search' }, [ui.icon('search', ''), input]);
    var content = h('div');
    root.appendChild(search);
    root.appendChild(content);
    ui.load(content, function () { return call('GET', 'bots'); }, function (data) {
      if (data.limits) limits = data.limits;
      var bots = data.bots || [];
      var listEl = ui.list([]);
      var createRow = ui.row({
        icon: 'plus', title: 'Create a New Bot', cls: 'link',
        onclick: function () {
          if (bots.length >= limits.bots) {
            fail({ message: 'That I cannot do. You have reached the limit of ' + limits.bots + ' bots per account.' });
            return;
          }
          ui.push(newBotName, {});
        }
      });
      function draw() {
        var q = input.value.trim().toLowerCase().replace(/^@/, '');
        listEl.textContent = '';
        listEl.appendChild(createRow);
        var shown = 0;
        bots.forEach(function (b) {
          if (q && b.name.toLowerCase().indexOf(q) < 0 && b.username.toLowerCase().indexOf(q) < 0) return;
          shown++;
          listEl.appendChild(ui.row({
            avatar: ui.avatar(b.name, b.id), title: b.name, sub: '@' + b.username, chevron: true,
            onclick: function () { ui.push(botPage, { id: b.id }); }
          }));
        });
        if (q && !shown) listEl.appendChild(ui.row({ title: 'No bots match “' + input.value.trim() + '”', cls: 'disabled' }));
      }
      input.addEventListener('input', draw);
      content.appendChild(ui.sectionTitle('My bots'));
      content.appendChild(listEl);
      content.appendChild(ui.note(bots.length
        ? ui.plural(bots.length, 'bot', 'bots') + ' of ' + limits.bots + '. Tap a bot to manage it.'
        : 'You don’t have any bots yet. Create one to get a token for the Bot API.'));
      draw();
    });
  }

  /* ---------- new bot: name, then username ---------- */

  function newBotName(root, args) {
    root.appendChild(ui.hero('plus', 'New Bot', 'Alright, a new bot. How are we going to call it? Please choose a name for your bot.'));
    var name = ui.field({ value: args.name || '', placeholder: 'Bot name', max: limits.name, oninput: update });
    root.appendChild(ui.list([name]));
    root.appendChild(ui.note('The name is shown in chats and in the bot’s profile. You can change it later.'));
    function valid() {
      var n = Array.from(name.input.value.trim()).length;
      return n > 0 && n <= limits.name;
    }
    // field() calls oninput once while building, before `name` is assigned.
    function update() { if (name) app.MainButton.setParams({ is_active: valid() }); }
    ui.mainButton('Next', function () {
      if (!valid()) return;
      app.HapticFeedback.impactOccurred('light');
      ui.push(newBotUsername, { name: name.input.value.trim() });
    }, { disabled: !valid() });
    name.input.focus();
  }

  function newBotUsername(root, args) {
    root.appendChild(ui.hero('robot', args.name,
      'Good. Now let’s choose a username for your bot. It must end in “bot”. Like this, for example: TetrisBot or tetris_bot.'));
    var check = h('div', { class: 'check' });
    var timer = null;
    var seq = 0;
    var username = ui.field({
      placeholder: 'username', prefix: '@', autocomplete: false,
      oninput: function (value) {
        clearTimeout(timer);
        check.textContent = '';
        check.className = 'check';
        var v = value.trim().replace(/^@/, '');
        if (!v) return;
        timer = setTimeout(function () {
          var mine = ++seq;
          call('GET', 'username?username=' + encodeURIComponent(v)).then(function (res) {
            if (mine !== seq) return;
            check.className = 'check ' + (res.ok ? 'ok' : 'bad');
            check.textContent = res.ok ? '@' + v + ' is available.' : res.message;
          }, function () { /* the create call reports it */ });
        }, 450);
      }
    });
    root.appendChild(ui.list([username]));
    root.appendChild(check);
    root.appendChild(ui.note('5–32 characters: Latin letters, digits and underscores, starting with a letter. Reserved and taken names are refused.'));
    ui.mainButton('Create Bot', function () {
      var v = username.input.value.trim().replace(/^@/, '');
      if (!v) return;
      ui.busy(true);
      call('POST', 'bots', { name: args.name, username: v }).then(function (res) {
        ui.busy(false);
        app.HapticFeedback.notificationOccurred('success');
        ui.reset(home, {});
        ui.push(botCreated, { bot: res.bot, token: res.token });
      }, function (err) {
        ui.busy(false);
        check.className = 'check bad';
        check.textContent = err.message;
        if (err.code === 'NAME_INVALID') { ui.pop(); }
        fail(err);
      });
    });
    username.input.focus();
  }

  function botCreated(root, args) {
    var bot = args.bot;
    root.appendChild(h('div', { class: 'profile' }, [ui.avatar(bot.name, bot.id, true),
      h('div', { class: 'profile-name', text: 'Done!' }),
      h('div', { class: 'profile-username', text: 'Congratulations on your new bot @' + bot.username + '.' })]));
    root.appendChild(tokenBox(args.token, false));
    root.appendChild(h('div', { class: 'btn-row' }, [
      h('button', { class: 'btn', type: 'button', text: 'Copy Token', onclick: function () { copy(args.token); } })
    ]));
    root.appendChild(ui.note('Use this token to access the HTTP API. Keep your token secure and store it safely, it can be used by anyone to control your bot.'));
    ui.mainButton('Open Bot Settings', function () { ui.replace(botPage, { id: bot.id }); });
  }

  /* ---------- bot page ---------- */

  function copy(text) {
    app.copyText(text).then(function (ok) {
      if (ok) { app.HapticFeedback.notificationOccurred('success'); ui.toast('Copied to clipboard'); } else { ui.toast('Could not copy. Select the token to copy it.'); }
    });
  }
  function tokenBox(token, masked) {
    var code = h('code', { text: token || 'No token' });
    var box = h('div', { class: 'token' + (masked ? ' masked' : ''), role: 'button', tabindex: '0', title: 'Tap to show or hide the token' }, [ui.icon('keyhole', ''), code]);
    box.addEventListener('click', function () { box.classList.toggle('masked'); app.HapticFeedback.selectionChanged(); });
    box.setToken = function (t) { code.textContent = t; };
    return box;
  }

  function botPage(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      root.appendChild(h('div', { class: 'profile' }, [ui.avatar(bot.name, bot.id, true),
        h('div', { class: 'profile-name', text: bot.name }),
        h('div', { class: 'profile-username', text: '@' + bot.username })]));
      var token = bot.token;
      var box = tokenBox(token, true);
      root.appendChild(box);
      root.appendChild(h('div', { class: 'btn-row' }, [
        h('button', { class: 'btn', type: 'button', text: 'Copy', onclick: function () { copy(token); } }),
        h('button', {
          class: 'btn danger', type: 'button', text: 'Revoke', onclick: function () {
            app.showConfirm('Revoke the token of @' + bot.username + '? The old token stops working immediately and the bot’s sessions are logged out.', 'Revoke', true).then(function (ok) {
              if (!ok) return;
              call('POST', 'bots/' + bot.id + '/revoke', {}).then(function (res) {
                token = res.token;
                box.setToken(token);
                box.classList.remove('masked');
                app.HapticFeedback.notificationOccurred('success');
                if (res.warning) app.showAlert(res.warning); else ui.toast('Token revoked. Here is the new one.');
              }, fail);
            });
          }
        })
      ]));
      var apiNote = 'Access the API using this token. Keep your token secure and store it safely, anyone can use it to control your bot.';
      if (bot.bot_api_url) apiNote += ' Bot API on this server: ' + bot.bot_api_url + '/bot<token>/<method>.';
      root.appendChild(ui.note(apiNote));

      root.appendChild(ui.sectionTitle('Settings'));
      root.appendChild(ui.list([
        ui.row({ icon: 'info', title: 'Edit Info', chevron: true, onclick: function () { ui.push(editInfo, { id: bot.id }); } }),
        ui.row({ icon: 'slash', title: 'Commands', value: bot.commands.length ? String(bot.commands.length) : 'None', chevron: true, onclick: function () { ui.push(commands, { id: bot.id }); } }),
        ui.row({ icon: 'apps', title: 'Mini Apps', value: bot.menu_button.type === 'web_app' ? 'On' : 'Off', chevron: true, onclick: function () { ui.push(miniApps, { id: bot.id }); } }),
        ui.row({ icon: 'sliders', title: 'Bot Settings', chevron: true, onclick: function () { ui.push(botSettings, { id: bot.id }); } }),
        ui.row({
          icon: 'key', title: 'Login Widget', value: 'In chat', chevron: true, onclick: function () {
            app.showAlert('Login with this server for websites and apps is set up in the chat with @BotFather: send /setlogin, then /logininfo to see the configuration.');
          }
        }),
        ui.row({ icon: 'game', title: 'Games', badge: 'Soon', badgeMuted: true, cls: 'disabled', onclick: soon })
      ]));

      root.appendChild(ui.sectionTitle('Monetization'));
      root.appendChild(ui.list([
        ui.row({ icon: 'coin', title: 'Payments', badge: 'Soon', badgeMuted: true, cls: 'disabled', onclick: soon }),
        ui.row({ icon: 'star', title: document.body.getAttribute('data-stars') || 'Stars', badge: 'Soon', badgeMuted: true, cls: 'disabled', onclick: soon })
      ]));
      root.appendChild(ui.note('Payment settings for bots are not available on this server yet.'));

      root.appendChild(ui.sectionTitle('Actions'));
      root.appendChild(ui.list([
        ui.row({ icon: 'transfer', title: 'Transfer Ownership', badge: 'Soon', badgeMuted: true, cls: 'disabled', onclick: soon }),
        ui.row({
          icon: 'trash', title: 'Delete Bot', cls: 'danger', onclick: function () {
            app.showConfirm('Delete @' + bot.username + '? This cannot be undone: the token stops working and every session of the bot is terminated.', 'Delete', true).then(function (ok) {
              if (!ok) return;
              call('POST', 'bots/' + bot.id + '/delete', { confirm: bot.username }).then(function () {
                app.HapticFeedback.notificationOccurred('success');
                ui.toast('@' + bot.username + ' has been deleted.');
                ui.reset(home, {});
              }, fail);
            });
          }
        })
      ]));
    });
  }

  /* ---------- edit info ---------- */

  function editInfo(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      root.appendChild(h('div', { class: 'profile' }, [ui.avatar(bot.name, bot.id, true)]));
      root.appendChild(h('div', { class: 'center' }, h('button', {
        class: 'btn plain', type: 'button', disabled: true, title: 'Not available on this server yet'
      }, [ui.icon('camera', ''), ' Set New Photo', h('span', { class: 'badge muted', text: 'Soon' })])));
      var name = ui.field({ value: bot.name, placeholder: 'Name', max: limits.name });
      var about = ui.field({ value: bot.about, placeholder: 'About (optional)', max: limits.about, multiline: true, rows: 2 });
      var desc = ui.field({ value: bot.description, placeholder: 'Description (optional)', max: limits.description, multiline: true, rows: 4 });
      root.appendChild(ui.sectionTitle('Info'));
      root.appendChild(ui.list([name, about]));
      root.appendChild(ui.note('People will see the about text on the bot’s profile page and when the bot is shared.'));
      root.appendChild(ui.sectionTitle('Description'));
      root.appendChild(ui.list([desc]));
      root.appendChild(ui.note('People will see this in the chat with the bot, under “What can this bot do?”.'));
      root.appendChild(h('div', { class: 'section-title' }));
      root.appendChild(ui.list([ui.row({ title: 'Username', value: '@' + bot.username })]));
      root.appendChild(ui.note('A bot’s username cannot be changed here yet.'));
      ui.mainButton('Update', function () {
        var body = {};
        if (name.input.value.trim() !== bot.name) body.name = name.input.value.trim();
        if (about.input.value.trim() !== bot.about) body.about = about.input.value.trim();
        if (desc.input.value.trim() !== bot.description) body.description = desc.input.value.trim();
        if (!Object.keys(body).length) { ui.pop(); return; }
        ui.busy(true);
        call('POST', 'bots/' + bot.id + '/info', body).then(function () {
          ui.busy(false);
          app.HapticFeedback.notificationOccurred('success');
          ui.toast('Bot info updated.');
          ui.pop();
        }, function (err) { ui.busy(false); fail(err); });
      });
    });
  }

  /* ---------- commands ---------- */

  function commands(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      root.appendChild(ui.hero('slash', 'Commands',
        'A command is a simple /keyword that tells the bot what to do. People see the list when they type “/” in the chat with the bot.'));
      root.appendChild(ui.sectionTitle('List'));
      var rows = [ui.row({
        title: 'Add a Command', cls: 'link', onclick: function () {
          if (bot.commands.length >= limits.commands) { fail({ message: 'A bot can have at most ' + limits.commands + ' commands.' }); return; }
          ui.push(commandEdit, { bot: bot, index: -1 });
        }
      })];
      bot.commands.forEach(function (c, i) {
        rows.push(ui.row({
          titleNode: h('span', null, [h('span', { class: 'cmd', text: '/' + c.command }), c.description]),
          chevron: true, onclick: function () { ui.push(commandEdit, { bot: bot, index: i }); }
        }));
      });
      root.appendChild(ui.list(rows));
      root.appendChild(ui.note(bot.commands.length
        ? ui.plural(bot.commands.length, 'command', 'commands') + ' of ' + limits.commands + '. Changes are visible to everyone right away.'
        : 'The bot has no commands yet.'));
    });
  }

  function commandEdit(root, args) {
    var bot = args.bot;
    var editing = args.index >= 0 ? bot.commands[args.index] : null;
    root.appendChild(ui.hero('slash', editing ? '/' + editing.command : 'New Command',
      'Commands use 1–32 lowercase Latin letters, digits and underscores.'));
    var cmd = ui.field({ value: editing ? editing.command : '', placeholder: 'command', prefix: '/', autocomplete: false, max: 32 });
    var desc = ui.field({ value: editing ? editing.description : '', placeholder: 'Description', max: limits.command_description });
    root.appendChild(ui.list([cmd, desc]));
    function save(list) {
      ui.busy(true);
      return call('POST', 'bots/' + bot.id + '/commands', { commands: list }).then(function () {
        ui.busy(false);
        app.HapticFeedback.notificationOccurred('success');
        ui.pop();
      }, function (err) { ui.busy(false); fail(err); });
    }
    if (editing) {
      root.appendChild(h('div', { class: 'section-title' }));
      root.appendChild(ui.list([ui.row({
        icon: 'trash', title: 'Delete Command', cls: 'danger', onclick: function () {
          app.showConfirm('Delete /' + editing.command + '?', 'Delete', true).then(function (ok) {
            if (!ok) return;
            save(bot.commands.filter(function (_, i) { return i !== args.index; }));
          });
        }
      })]));
    }
    ui.mainButton('Save', function () {
      var item = { command: cmd.input.value.trim().replace(/^\//, '').toLowerCase(), description: desc.input.value.trim() };
      if (!item.command || !item.description) { fail({ message: 'Enter both the command and its description.' }); return; }
      var list = bot.commands.slice();
      var dup = list.some(function (c, i) { return c.command === item.command && i !== args.index; });
      if (dup) { fail({ message: '/' + item.command + ' is already in the list.' }); return; }
      if (editing) list[args.index] = item; else list.push(item);
      save(list);
    });
    cmd.input.focus();
  }

  /* ---------- mini apps ---------- */

  function miniApps(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      root.appendChild(ui.hero('apps', 'Mini Apps',
        'Use JavaScript to build interfaces that open right inside the app. A mini app is a web page your bot shows in a panel.'));
      var mbOn = bot.menu_button.type === 'web_app';
      var main = bot.main_app && bot.main_app.active;
      root.appendChild(ui.list([
        ui.row({ title: 'Menu Button', value: mbOn ? bot.menu_button.text : 'Disabled', chevron: true, onclick: function () { ui.push(menuButton, { id: bot.id }); } }),
        ui.row({ title: 'Main App', value: main ? 'Enabled' : 'Disabled' })
      ]));
      root.appendChild(ui.note(main
        ? 'The main app opens ' + bot.main_app.url + ' from the bot’s profile and its menu button.'
        : 'The main app follows the menu button: give the menu button an https:// URL to enable it.'));
      root.appendChild(ui.sectionTitle('Direct Links'));
      root.appendChild(ui.list([ui.row({ icon: 'plus', title: 'Create Direct Link', badge: 'Soon', badgeMuted: true, cls: 'disabled', onclick: soon })]));
      root.appendChild(ui.note('Named direct links to mini apps are not available on this server yet.'));
    });
  }

  function menuButton(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      var on = bot.menu_button.type === 'web_app';
      root.appendChild(ui.hero('apps', 'Menu Button', 'The menu button sits next to the message field in the chat with @' + bot.username + ' and opens your mini app.'));
      var text = ui.field({ value: on ? bot.menu_button.text : 'Open', placeholder: 'Button text', max: limits.menu_button_text });
      var url = ui.field({ value: on ? bot.menu_button.url : '', placeholder: 'https://example.com/app', autocomplete: false, type: 'url' });
      var fields = ui.list([text, url]);
      function toggle(v) { on = v; fields.hidden = !on; }
      root.appendChild(ui.list([ui.row({ title: 'Open a Mini App', right: ui.switchControl(on, toggle) })]));
      root.appendChild(h('div', { class: 'section-title' }));
      root.appendChild(fields);
      root.appendChild(ui.note('Off: the button shows the bot’s commands. On: it opens the URL, which must start with https://.'));
      toggle(on);
      ui.mainButton('Save', function () {
        var body = on ? { type: 'web_app', text: text.input.value.trim(), url: url.input.value.trim() } : { type: 'default' };
        ui.busy(true);
        call('POST', 'bots/' + bot.id + '/menu-button', body).then(function () {
          ui.busy(false);
          app.HapticFeedback.notificationOccurred('success');
          ui.toast('Menu button updated.');
          ui.pop();
        }, function (err) { ui.busy(false); fail(err); });
      });
    });
  }

  /* ---------- bot settings ---------- */

  function setSetting(bot, body, control) {
    app.HapticFeedback.selectionChanged();
    return call('POST', 'bots/' + bot.id + '/settings', body).then(function () {
      ui.toast('Saved.');
    }, function (err) {
      if (control) control.checked = !control.checked;
      fail(err);
    });
  }

  function botSettings(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      root.appendChild(ui.sectionTitle('Mode Settings'));
      root.appendChild(ui.list([ui.row({
        title: 'Inline Mode', value: bot.inline_placeholder ? 'On' : 'Off', chevron: true,
        onclick: function () { ui.push(inlineMode, { id: bot.id }); }
      })]));
      root.appendChild(ui.note('Allows the bot to be invoked in any chat by typing @' + bot.username + ' at the start of a message.'));
      root.appendChild(h('div', { class: 'section-title' }));
      root.appendChild(ui.list([ui.row({
        title: 'Allow Groups', right: ui.switchControl(bot.join_groups, function (v, el) { setSetting(bot, { join_groups: v }, el); })
      })]));
      root.appendChild(ui.note('Lets people add the bot to groups. Off: group invitations are blocked.'));
      root.appendChild(h('div', { class: 'section-title' }));
      root.appendChild(ui.list([ui.row({
        title: 'Group Privacy', right: ui.switchControl(bot.privacy, function (v, el) { setSetting(bot, { privacy: v }, el); })
      })]));
      root.appendChild(ui.note('On: in groups the bot only receives messages that start with “/” or mention it. Off: it receives every message.'));
    });
  }

  function inlineMode(root, args) {
    ui.load(root, function () { return getBot(args.id); }, function (bot) {
      var on = !!bot.inline_placeholder;
      var geo = !!bot.inline_geo;
      var placeholder = ui.field({ value: bot.inline_placeholder, placeholder: 'Placeholder, e.g. Search GIFs…', max: limits.inline_placeholder });
      var geoSwitch = ui.switchControl(geo, function (v) { geo = v; });
      var details = h('div', null, [
        h('div', { class: 'section-title' }), ui.list([placeholder]),
        ui.note('People see this placeholder when they type @' + bot.username + ' in the message field.'),
        h('div', { class: 'section-title' }), ui.list([ui.row({ title: 'Location Requests', right: geoSwitch })]),
        ui.note('Ask people for their location with each inline query.')
      ]);
      function toggle(v) { on = v; details.hidden = !on; }
      root.appendChild(ui.sectionTitle('Inline Mode'));
      root.appendChild(ui.list([ui.row({ title: 'Inline Mode', right: ui.switchControl(on, toggle) })]));
      root.appendChild(details);
      toggle(on);
      ui.mainButton('Save', function () {
        var text = placeholder.input.value.trim();
        if (on && !text) { fail({ message: 'Enter a placeholder to turn inline mode on.' }); return; }
        ui.busy(true);
        call('POST', 'bots/' + bot.id + '/settings', { inline_placeholder: on ? text : '', inline_geo: on && geo }).then(function () {
          ui.busy(false);
          app.HapticFeedback.notificationOccurred('success');
          ui.toast(on ? 'Inline mode is on.' : 'Inline mode is off.');
          ui.pop();
        }, function (err) { ui.busy(false); fail(err); });
      });
    });
  }

  /* ---------- start ---------- */

  // start_param deep links: newbot, bot_<id>, bot_<id>_<info|commands|apps|settings|inline|menu>.
  var screens = { info: editInfo, commands: commands, apps: miniApps, settings: botSettings, inline: inlineMode, menu: menuButton };
  ui.start(home, {});
  var sp = (app.initDataUnsafe.start_param || '').toLowerCase();
  var m = /^bot_(\d+)(?:_([a-z]+))?$/.exec(sp);
  if (sp === 'newbot') {
    ui.push(newBotName, {});
  } else if (m) {
    ui.push(botPage, { id: m[1] });
    if (m[2] && screens[m[2]]) ui.push(screens[m[2]], { id: m[1] });
  }
  if (!app.initData) {
    document.getElementById('app').prepend(ui.note('Open this mini app from the chat with @BotFather.', 'warn'));
  }
})();
