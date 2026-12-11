// OpenEdge landing: motion layer. Vanilla, deferred, no dependencies except the vendored Lenis.
// Writes only CSS custom properties, classes and attributes; every animated property is
// transform or opacity. With prefers-reduced-motion everything is shown at rest.
(function () {
  'use strict';
  var doc = document, root = doc.documentElement, win = window;
  var mqRM = win.matchMedia('(prefers-reduced-motion: reduce)');
  var RM = mqRM.matches;
  var FINE = win.matchMedia('(hover: hover) and (pointer: fine)').matches;
  var hasIO = 'IntersectionObserver' in win;
  var $ = function (s, c) { return (c || doc).querySelector(s); };
  var $$ = function (s, c) { return Array.prototype.slice.call((c || doc).querySelectorAll(s)); };
  var clamp = function (v, a, b) { return v < a ? a : v > b ? b : v; };
  var easeOut = function (t) { return 1 - Math.pow(1 - t, 3); };

  // Stagger indexes (custom properties set from JS: the CSP forbids inline style attributes).
  $$('[data-stagger]').forEach(function (box) {
    $$('[data-reveal]', box).forEach(function (el, i) { el.style.setProperty('--i', i % 8); });
  });
  $$('.hero-inner > *').forEach(function (el, i) { el.style.setProperty('--i', i); });
  $$('.terminal .ln').forEach(function (el, i) { el.style.setProperty('--i', i); });

  // Reveal on scroll
  function onView(els, cb, opts) {
    if (!els.length) return;
    if (!hasIO) { els.forEach(function (el) { cb(el, true); }); return; }
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (e) {
        if (opts && opts.both) { cb(e.target, e.isIntersecting); return; }
        if (e.isIntersecting) { cb(e.target, true); io.unobserve(e.target); }
      });
    }, opts || { rootMargin: '0px 0px -8% 0px', threshold: 0.12 });
    els.forEach(function (el) { io.observe(el); });
  }
  onView($$('[data-reveal]'), function (el) { el.classList.add('is-in'); });
  onView($$('.terminal'), function (el) { el.classList.add('is-in'); });

  // Counters
  var counters = $$('[data-count]');
  if (!RM) {
    counters.forEach(function (el) { el.textContent = '0'; });
    onView(counters, function (el) {
      var to = parseInt(el.getAttribute('data-count'), 10), t0 = null, dur = 1600;
      function step(t) {
        if (t0 === null) t0 = t;
        var k = clamp((t - t0) / dur, 0, 1);
        el.textContent = String(Math.round(to * (1 - Math.pow(2, -10 * k)) / (1 - Math.pow(2, -10))));
        if (k < 1) requestAnimationFrame(step); else el.textContent = String(to);
      }
      requestAnimationFrame(step);
    }, { threshold: 0.6 });
  }

  // Smooth scrolling (Lenis) and same-page anchors that also move focus
  var header = $('.site-header');
  var lenis = null;
  // Smooth wheel scrolling only where there is a wheel: phones keep native scrolling and skip the download.
  var me = doc.currentScript;
  var lenisSrc = me && me.getAttribute('data-lenis');
  if (!RM && FINE && lenisSrc) {
    var ls = doc.createElement('script');
    ls.src = lenisSrc;
    ls.onload = function () {
      if (typeof win.Lenis === 'function') lenis = new win.Lenis({ lerp: 0.1, wheelMultiplier: 1, autoRaf: true });
    };
    doc.head.appendChild(ls);
  }
  doc.addEventListener('click', function (e) {
    var a = e.target.closest && e.target.closest('a[href^="#"]');
    if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey) return;
    var id = a.getAttribute('href').slice(1);
    var target = id ? doc.getElementById(id) : null;
    if (!target) return;
    e.preventDefault();
    var off = -((header ? header.offsetHeight : 64) + 12);
    if (lenis) lenis.scrollTo(target, { offset: off, duration: 1.2 });
    else win.scrollTo({ top: target.getBoundingClientRect().top + win.scrollY + off, behavior: RM ? 'auto' : 'smooth' });
    if (history.pushState) history.pushState(null, '', '#' + id);
    if (!target.hasAttribute('tabindex')) target.setAttribute('tabindex', '-1');
    target.focus({ preventScroll: true });
  });

  // Scroll-linked transforms: positions are cached, the frame loop reads only scrollY.
  var stage = $('#hero-stage');
  var hero = $('.hero');
  var devices = $('.devices');
  var vh = win.innerHeight, devTop = 0, heroBottom = 0;
  function measure() {
    vh = win.innerHeight;
    var y = win.scrollY;
    if (devices) devTop = devices.getBoundingClientRect().top + y;
    if (hero) heroBottom = hero.getBoundingClientRect().bottom + y;
    schedule();
  }
  var mx = 0, my = 0, tx = 0, ty = 0, ticking = false, lastTilt = -1, lastP = -1, lastMx = 9, lastMy = 9;
  function frame() {
    ticking = false;
    var y = win.scrollY;
    if (header) header.classList.toggle('scrolled', y > 8);
    if (RM) return;
    if (stage && y < heroBottom) {
      var tilt = 16 * (1 - easeOut(clamp(y / (vh * 0.65), 0, 1)));
      mx += (tx - mx) * 0.08; my += (ty - my) * 0.08;
      if (Math.abs(tilt - lastTilt) > 0.01) { stage.style.setProperty('--tilt', tilt.toFixed(2)); lastTilt = tilt; }
      if (Math.abs(mx - lastMx) > 0.001 || Math.abs(my - lastMy) > 0.001) {
        stage.style.setProperty('--mx', mx.toFixed(3)); stage.style.setProperty('--my', my.toFixed(3));
        lastMx = mx; lastMy = my;
      }
      if (Math.abs(tx - mx) > 0.002 || Math.abs(ty - my) > 0.002) schedule();
    }
    if (devices) {
      var p = easeOut(clamp((y + vh - devTop) / (vh * 0.85), 0, 1));
      if (Math.abs(p - lastP) > 0.001) { devices.style.setProperty('--p', p.toFixed(3)); lastP = p; }
    }
  }
  function schedule() { if (!ticking) { ticking = true; requestAnimationFrame(frame); } }
  win.addEventListener('scroll', schedule, { passive: true });
  win.addEventListener('resize', measure, { passive: true });
  win.addEventListener('load', measure);
  if ('ResizeObserver' in win) new ResizeObserver(function () { measure(); }).observe(doc.body);
  requestAnimationFrame(measure);
  if (!RM && FINE && hero) {
    hero.addEventListener('pointermove', function (e) {
      tx = (e.clientX / win.innerWidth - 0.5) * 2;
      ty = (e.clientY / vh - 0.5) * 2;
      schedule();
    }, { passive: true });
    hero.addEventListener('pointerleave', function () { tx = 0; ty = 0; schedule(); });
  }

  // MES scrollytelling: the step in the middle of the viewport drives the sticky screen.
  var steps = $$('.story .step');
  var shots = $$('.story-screens img');
  var rail = $$('.story-rail i');
  var label = $('.story-label');
  function setStep(i) {
    steps.forEach(function (s, k) { s.classList.toggle('is-active', k === i); });
    shots.forEach(function (s, k) { s.classList.toggle('is-active', k === i); s.setAttribute('aria-hidden', k === i ? 'false' : 'true'); });
    rail.forEach(function (r, k) { r.classList.toggle('is-on', k <= i); });
    if (label && steps[i]) label.textContent = steps[i].getAttribute('data-label') || '';
  }
  if (steps.length) {
    setStep(0);
    if (hasIO) {
      var sio = new IntersectionObserver(function (entries) {
        entries.forEach(function (e) { if (e.isIntersecting) setStep(steps.indexOf(e.target)); });
      }, { rootMargin: '-45% 0px -50% 0px' });
      steps.forEach(function (s) { sio.observe(s); });
    }
  }

  // Module gallery: ARIA tabs over a 3D deck, auto-rotating until the visitor takes over.
  $$('[data-deck]').forEach(function (deck) {
    var tabs = $$('[role="tab"]', deck);
    var cards = $$('[role="tabpanel"]', deck);
    var toggle = $('.deck-toggle', deck);
    var n = cards.length, active = 0, timers = [], hovering = false, visible = false, stopped = RM;
    function show(i, focus) {
      var prev = active;
      active = (i + n) % n;
      timers.forEach(clearTimeout); timers = [];
      cards.forEach(function (c, k) {
        var pos = (k - active + n) % n;
        var on = pos === 0;
        if (k === prev && !on && pos > 2) {
          c.setAttribute('data-pos', 'out');
          timers.push(setTimeout(function () { c.setAttribute('data-pos', '3'); }, 750));
        } else {
          c.setAttribute('data-pos', String(Math.min(pos, 3)));
        }
        c.setAttribute('aria-hidden', on ? 'false' : 'true');
        if (on) c.removeAttribute('inert'); else c.setAttribute('inert', '');
      });
      tabs.forEach(function (t, k) {
        t.setAttribute('aria-selected', k === active ? 'true' : 'false');
        t.tabIndex = k === active ? 0 : -1;
      });
      if (focus) tabs[active].focus();
      var tabsBox = tabs[active].parentNode;
      var tl = tabs[active].offsetLeft, tw = tabs[active].offsetWidth;
      if (tl < tabsBox.scrollLeft || tl + tw > tabsBox.scrollLeft + tabsBox.clientWidth) {
        tabsBox.scrollTo({ left: tl - 12, behavior: RM ? 'auto' : 'smooth' });
      }
    }
    function sync() {
      deck.classList.toggle('autoplay', !stopped);
      deck.classList.toggle('paused', !stopped && (hovering || !visible));
      if (toggle) toggle.setAttribute('aria-pressed', stopped ? 'true' : 'false');
    }
    function stop() { stopped = true; sync(); }
    tabs.forEach(function (t, k) {
      t.addEventListener('click', function () { stop(); show(k); });
      t.addEventListener('keydown', function (e) {
        var key = e.key, to = null;
        if (key === 'ArrowRight') to = active + 1;
        else if (key === 'ArrowLeft') to = active - 1;
        else if (key === 'Home') to = 0;
        else if (key === 'End') to = n - 1;
        if (to === null) return;
        e.preventDefault(); stop(); show(to, true);
      });
      var bar = $('.tprog', t);
      if (bar) bar.addEventListener('animationend', function () { if (!stopped) show(active + 1); });
    });
    cards.forEach(function (c, k) { c.addEventListener('click', function () { if (k !== active) { stop(); show(k); } }); });
    deck.addEventListener('pointerenter', function () { hovering = true; sync(); });
    deck.addEventListener('pointerleave', function () { hovering = false; sync(); });
    deck.addEventListener('focusin', function () { hovering = true; sync(); });
    deck.addEventListener('focusout', function () { hovering = false; sync(); });
    if (toggle) {
      if (RM) toggle.hidden = true;
      toggle.addEventListener('click', function () { stopped = !stopped; hovering = false; sync(); });
    }
    onView([deck], function (el, inView) { visible = inView; sync(); }, { both: true, threshold: 0.35 });
    show(0); sync();
  });

  // UNS diagram: SMIL packets run only while the diagram is on screen.
  var svgs = $$('svg.uns');
  if (RM) svgs.forEach(function (s) { if (s.pauseAnimations) s.pauseAnimations(); });
  else onView(svgs, function (s, inView) {
    if (!s.pauseAnimations) return;
    if (inView) s.unpauseAnimations(); else s.pauseAnimations();
  }, { both: true, threshold: 0 });

  mqRM.addEventListener && mqRM.addEventListener('change', function () { location.reload(); });
})();
