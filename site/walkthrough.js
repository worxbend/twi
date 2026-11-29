/* Theme swatches keep their colour in data-c, because the page's CSP
   (style-src 'self') blocks style attributes in the markup. Writing
   element.style from this same-origin script is allowed. */
(function () {
  var swatches = document.querySelectorAll('.sw span[data-c]');
  for (var i = 0; i < swatches.length; i++) swatches[i].style.background = swatches[i].dataset.c;
})();

/* Animated walkthrough of the TUI. Pure DOM, no dependencies. The sequence
   mirrors the real key bindings, so it stays honest about how the app works:
   nothing here happens that twi does not do. */
(function () {
  var $ = function (id) { return document.getElementById(id); };
  var tw = $('tw');
  if (!tw) return;

  var rows = $('twRows'), act = $('twAct'), chans = $('twChans'), side = $('twSide'),
      picker = $('twPicker'), opts = $('twOpts'), pickerHead = $('twPickerHead'),
      draft = $('twDraft'), reply = $('twReply'), composer = $('twComposer'),
      status = $('twStatus'), chatName = $('twChatName'), foot = $('twFoot'),
      keycaps = $('twKeys'), sideCount = $('twSideCount'),
      stepEls = $('twSteps').children, toggle = $('twToggle'), note = $('twNote');

  var reduced = window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  var FOLLOWS = ['pixelforge', 'kbdgremlin', 'nightbuild', 'lofi_dev'];
  var STOP = {};
  var run = 0, playing = false, visible = true;

  function guard(id) { if (id !== run || !playing) throw STOP; }
  function wait(ms, id) {
    return new Promise(function (res, rej) {
      setTimeout(function () { try { guard(id); res(); } catch (e) { rej(e); } }, reduced ? Math.min(ms, 80) : ms);
    });
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }

  function step(i) {
    for (var k = 0; k < stepEls.length; k++) {
      stepEls[k].classList.toggle('on', k === i);
      if (k === i) stepEls[k].setAttribute('aria-current', 'step');
      else stepEls[k].removeAttribute('aria-current');
    }
  }
  function keys(list) {
    clear(keycaps);
    for (var i = 0; i < list.length; i++) keycaps.appendChild(el('span', null, list[i]));
    keycaps.classList.add('on');
  }
  function keysOff() { keycaps.classList.remove('on'); }

  async function type(text, id, speed) {
    var out = '';
    clear(draft);
    var span = el('span');
    draft.appendChild(span);
    for (var i = 0; i < text.length; i++) {
      out += text[i];
      span.textContent = out;
      await wait(speed || 42, id);
    }
  }
  function placeholder(text) {
    clear(draft);
    draft.appendChild(el('span', 'ph', text));
  }

  function chatRow(cls, who, text) {
    var r = el('div', 'tw-row ' + cls);
    r.appendChild(el('span', 't', '13:0' + (rows.children.length % 9) + ' '));
    r.appendChild(el('span', 'who', who + ': '));
    r.appendChild(document.createTextNode(text));
    rows.appendChild(r);
  }
  function actRow(text) {
    var r = el('div', 'tw-act-row', text);
    act.appendChild(r);
    while (act.children.length > 9) act.removeChild(act.firstChild);
  }
  function channelRow(name, active) {
    var r = el('div', 'tw-ch' + (active ? ' on' : ''));
    r.appendChild(document.createTextNode((active ? '> ' : '  ') + '#' + name));
    if (active) r.appendChild(el('span', 'x', '✕'));
    chans.appendChild(r);
  }
  function showOpts(sel) {
    clear(opts);
    for (var i = 0; i < FOLLOWS.length; i++) {
      opts.appendChild(el('div', 'tw-opt' + (i === sel ? ' on' : ''), '#' + FOLLOWS[i] + ' · followed'));
    }
  }

  function reset() {
    clear(rows); clear(act); clear(chans); clear(opts); keysOff();
    var empty = el('div', 'tw-empty');
    empty.appendChild(el('b', null, 'No channels open.'));
    empty.appendChild(el('div', null, '/channels or space c to open one'));
    empty.appendChild(el('div', null, 'ctrl+p for the command palette'));
    rows.appendChild(empty);
    side.hidden = true;
    picker.hidden = true;
    composer.classList.remove('focus');
    reply.hidden = true;
    chatName.textContent = '';
    status.textContent = 'no channel open';
    foot.textContent = 'ready';
    sideCount.textContent = '01';
    placeholder('/channels to open a channel…');
  }

  async function sequence(id) {
    reset();
    step(0);
    await wait(2200, id);

    // 2 — reach for the picker
    step(1);
    composer.classList.add('focus');
    await type('/channels', id);
    await wait(500, id);
    keys(['space', 'c']);
    await wait(700, id);
    keysOff();
    placeholder('');
    showOpts(0);
    pickerHead.textContent = 'Open channel: loading follows…';
    picker.hidden = false;
    await wait(700, id);
    pickerHead.textContent = 'Open channel (enter=open, esc=cancel)';

    // 3 — choose one
    step(2);
    for (var i = 1; i <= 1; i++) {
      keys(['j']);
      showOpts(i);
      await wait(560, id);
    }
    keysOff();
    keys(['enter']);
    await wait(420, id);
    keysOff();
    picker.hidden = true;
    composer.classList.remove('focus');
    clear(rows);
    chatName.textContent = ' · #kbdgremlin · 👥 6';
    status.textContent = 'LIVE 0:42 viewers=118 followers=2.4k | #kbdgremlin connected | channels=1';
    placeholder('Message #kbdgremlin…');
    actRow('13:02 · opened #kbdgremlin');
    var script = [
      ['a', 'rowan', 'ok that build actually compiles now'],
      ['b', 'juno', 'first try? in this economy'],
      ['a', 'rowan', 'third try, but who is counting'],
      ['b', 'juno', 'the CI is counting']
    ];
    for (var s = 0; s < script.length; s++) {
      chatRow(script[s][0], script[s][1], script[s][2]);
      actRow('13:0' + (s + 3) + ' ⇄ ' + script[s][1] + ' joined');
      await wait(620, id);
    }

    // 4 — sidebar
    step(3);
    keys(['space', 'e']);
    await wait(560, id);
    keysOff();
    clear(chans);
    channelRow('kbdgremlin', true);
    side.hidden = false;
    await wait(1500, id);

    // 5 — a second channel, joined on the same connection
    step(4);
    keys(['space', 'c']);
    await wait(560, id);
    keysOff();
    showOpts(3);
    picker.hidden = false;
    await wait(800, id);
    keys(['enter']);
    await wait(420, id);
    keysOff();
    picker.hidden = true;
    clear(chans);
    channelRow('kbdgremlin', false);
    channelRow('lofi_dev', true);
    sideCount.textContent = '02';
    chatName.textContent = ' · #lofi_dev · 👥 3';
    status.textContent = 'LIVE 0:44 viewers=118 | #lofi_dev connected | channels=2';
    placeholder('Message #lofi_dev…');
    actRow('13:07 · opened #lofi_dev');
    clear(rows);
    chatRow('a', 'mira', 'anyone else running this in a tiling wm');
    await wait(700, id);
    chatRow('b', 'juno', 'it reflows fine, i keep it in a 40-col split');
    await wait(1300, id);

    // 6 — write something
    step(5);
    keys(['i']);
    await wait(480, id);
    keysOff();
    composer.classList.add('focus');
    placeholder('');
    await type('same, the sidebar folds away with space e', id, 38);
    await wait(420, id);
    keys(['enter']);
    await wait(380, id);
    keysOff();
    chatRow('me', 'you', 'same, the sidebar folds away with space e');
    foot.textContent = 'sent';
    placeholder('Message #lofi_dev…');
    await wait(700, id);
    keys(['esc']);
    await wait(420, id);
    keysOff();
    composer.classList.remove('focus');
    await wait(2400, id);
  }

  async function loop() {
    var id = run;
    try {
      while (true) {
        await sequence(id);
        guard(id);
      }
    } catch (e) {
      if (e !== STOP) throw e;
    }
  }

  function play() {
    if (playing) return;
    playing = true;
    run++;
    toggle.textContent = 'Pause';
    loop();
  }
  function pause() {
    playing = false;
    run++;
    keysOff();
    toggle.textContent = 'Play';
  }

  toggle.addEventListener('click', function () {
    if (playing) { pause(); note.textContent = 'Paused.'; }
    else { note.textContent = 'Loops automatically.'; play(); }
  });

  reset();
  step(0);

  if (reduced) {
    // Respect the OS setting: show the starting state and let the user opt in.
    playing = false;
    toggle.textContent = 'Play';
    note.textContent = 'Animation off — reduced motion.';
    return;
  }

  if ('IntersectionObserver' in window) {
    new IntersectionObserver(function (entries) {
      var wasVisible = visible;
      visible = entries[0].isIntersecting;
      if (visible && !wasVisible && toggle.textContent === 'Pause') play();
      else if (!visible && playing) { playing = false; run++; keysOff(); }
    }, { threshold: 0.25 }).observe(tw);
  }
  play();
})();
