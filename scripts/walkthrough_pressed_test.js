#!/usr/bin/env node
// The walkthrough Play/Pause control is a latch on the reader's pause.
// aria-pressed is true only after that latch, not merely because frames stopped.
'use strict';

const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = path.join(__dirname, '..');
const failures = [];

function check(condition, message) {
  if (!condition) failures.push(message);
}

function makeEl() {
  const el = {
    hidden: false,
    textContent: '',
    className: '',
    dataset: {},
    style: {},
    attrs: {},
    children: [],
    listeners: {},
    get firstChild() { return this.children[0] || null; },
    appendChild(child) {
      this.children.push(child);
      return child;
    },
    removeChild(child) {
      const index = this.children.indexOf(child);
      if (index >= 0) this.children.splice(index, 1);
      return child;
    },
    setAttribute(name, value) { this.attrs[name] = String(value); },
    removeAttribute(name) { delete this.attrs[name]; },
    addEventListener(type, fn) { this.listeners[type] = fn; },
  };
  el.classList = {
    toggle() {},
    add() {},
    remove() {},
  };
  return el;
}

function installDom(reduced) {
  const ids = {};
  function byId(id) {
    if (!ids[id]) ids[id] = makeEl();
    return ids[id];
  }
  const steps = byId('twSteps');
  for (let i = 0; i < 6; i++) steps.children.push(makeEl());

  let observer = null;
  function IntersectionObserver(callback) {
    observer = { callback };
  }
  IntersectionObserver.prototype.observe = function () {};

  global.document = {
    getElementById: byId,
    querySelectorAll() { return []; },
    createElement: () => makeEl(),
    createTextNode(text) {
      const node = makeEl();
      node.textContent = text;
      return node;
    },
  };
  global.window = {
    matchMedia: () => ({ matches: reduced }),
    IntersectionObserver,
  };
  global.IntersectionObserver = IntersectionObserver;
  global.setTimeout = () => 0;
  return {
    ids,
    get observer() { return observer; },
  };
}

function loadWalkthrough() {
  const source = fs.readFileSync(path.join(root, 'site', 'walkthrough.js'), 'utf8');
  vm.runInThisContext(source, { filename: 'site/walkthrough.js' });
}

function pressed(toggle) {
  return toggle.attrs['aria-pressed'];
}

const page = fs.readFileSync(path.join(root, 'site', 'index.html'), 'utf8');
check(
  /<button class="demo-btn" id="twToggle" type="button" aria-pressed="false">Pause<\/button>/.test(page),
  'markup starts with Pause and aria-pressed false',
);

const running = installDom(false);
loadWalkthrough();
const toggle = running.ids.twToggle;
check(pressed(toggle) === 'false', `autoplay starts unpressed, got ${pressed(toggle)}`);
check(toggle.textContent === 'Pause', `autoplay label, got ${toggle.textContent}`);
check(running.observer, 'autoplay observes visibility');
running.observer.callback([{ isIntersecting: false }]);
check(pressed(toggle) === 'false', `off-screen stop stays unpressed, got ${pressed(toggle)}`);
check(toggle.textContent === 'Pause', `off-screen label, got ${toggle.textContent}`);
check(running.ids.twNote.textContent === 'Paused while off-screen.', `off-screen note, got ${running.ids.twNote.textContent}`);
toggle.listeners.click();
check(pressed(toggle) === 'true', `reader pause presses, got ${pressed(toggle)}`);
check(toggle.textContent === 'Play', `paused label, got ${toggle.textContent}`);
toggle.listeners.click();
check(pressed(toggle) === 'false', `reader play releases, got ${pressed(toggle)}`);
check(toggle.textContent === 'Pause', `resumed label, got ${toggle.textContent}`);

const reduced = installDom(true);
loadWalkthrough();
const reducedToggle = reduced.ids.twToggle;
check(pressed(reducedToggle) === 'true', `reduced motion starts pressed, got ${pressed(reducedToggle)}`);
check(reducedToggle.textContent === 'Play', `reduced motion label, got ${reducedToggle.textContent}`);
check(!reduced.observer, 'reduced motion does not start or observe');

if (failures.length) {
  for (const message of failures) console.error(`FAIL: ${message}`);
  process.exit(1);
}
console.log('walkthrough aria-pressed ok');
