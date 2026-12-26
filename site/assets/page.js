// The pasteuriser of the first screen, and the tabs of the screenshots. No library, no request.
(function () {
  'use strict';
  var it = document.documentElement.lang === 'it';
  var locale = it ? 'it-IT' : 'en-US';
  var fmt = function (v, d) { return v.toLocaleString(locale, { minimumFractionDigits: d, maximumFractionDigits: d, useGrouping: 'always' }); };

  /* The line: below 72 °C the diversion valve sends the milk back, the alarm
     comes up, the order stops growing and the OEE of the shift goes down. */
  var demo = document.getElementById('line-demo');
  if (demo) {
    var all = function (sel) { return Array.prototype.slice.call(demo.querySelectorAll(sel)); };
    var put = function (key, text) { all('[data-v="' + key + '"]').forEach(function (el) { if (el.textContent !== text) el.textContent = text; }); };
    var button = document.getElementById('line-valve');
    var say = demo.dataset;
    var s = { open: true, temp: 72.8, divert: false, raw: 0.74, good: 0.38, litres: 12480, since: 0, last: 0, oee: 84.1 };
    var past = [];
    for (var i = 0; i < 75; i++) past.push(72.8 + Math.sin(i / 5) * 0.12 + Math.sin(i / 1.7) * 0.08);
    var clock = 0;
    var mmss = function (sec) { var m = Math.floor(sec / 60), r = Math.floor(sec % 60); return (m < 10 ? '0' : '') + m + ':' + (r < 10 ? '0' : '') + r; };

    var level = function (name, share) {
      all('[data-level="' + name + '"]').forEach(function (r) {
        var h = +r.dataset.height, top = +r.dataset.top;
        r.setAttribute('height', (h * share).toFixed(1));
        r.setAttribute('y', (top + h * (1 - share)).toFixed(1));
      });
    };

    var draw = function () {
      demo.dataset.open = s.open ? '1' : '0';
      demo.dataset.divert = s.divert ? '1' : '0';
      put('temp', fmt(s.temp, 1) + ' °C');
      put('temp-raw', fmt(s.temp, 1));
      put('valve', s.open ? say.tValveOpen : say.tValveClosed);
      put('alarm', s.divert ? say.tAlarm : say.tOk);
      all('.alarm-row').forEach(function (r) { r.dataset.state = s.divert ? 'alarm' : 'ok'; });
      put('good', fmt(Math.floor(s.litres), 0));
      if (s.divert) put('back', say.tFor.replace('%s', mmss(s.since)));
      else if (s.last) put('back', say.tLast.replace('%s', mmss(s.last)));
      put('oee', fmt(s.oee, 1) + (it ? ' %' : '%'));
      level('raw', s.raw);
      level('good', s.good);
      // 300 x 64, from 58 to 76 °C: the limit of 72 is not at the top.
      var y = function (t) { return (64 - (Math.max(58, Math.min(76, t)) - 58) / 18 * 64).toFixed(1); };
      all('[data-v="spark"]').forEach(function (p) {
        p.setAttribute('points', past.map(function (t, n) { return (n * 300 / (past.length - 1)).toFixed(1) + ',' + y(t); }).join(' '));
      });
      button.textContent = s.open ? say.tClose : say.tOpen;
    };

    var STEP = 0.25;
    var tick = function () {
      clock += STEP;
      var goal = s.open ? 73.1 : 59, rate = s.open ? 0.11 : 0.055;
      s.temp += (goal - s.temp) * rate * STEP + (Math.random() - 0.5) * 0.07;
      var was = s.divert;
      if (s.temp < 72) s.divert = true;
      else if (s.temp > 72.4) s.divert = false;
      if (s.divert && !was) s.since = 0;
      if (!s.divert && was) s.last = s.since;
      if (s.divert) { s.since += STEP; s.oee = Math.max(61, s.oee - 0.045 * STEP * 4); }
      else {
        s.litres += 1.4 * STEP;
        s.oee = Math.min(84.1, s.oee + 0.02 * STEP * 4);
        s.raw = s.raw < 0.2 ? 0.86 : s.raw - 0.0006 * STEP;
        s.good = s.good > 0.9 ? 0.2 : s.good + 0.0006 * STEP;
      }
      if (Math.round(clock / STEP) % 4 === 0) { past.push(s.temp); past.shift(); }
      draw();
    };

    var toggle = function () { s.open = !s.open; draw(); };
    button.addEventListener('click', toggle);
    all('[data-valve="hot"]').forEach(function (v) { v.addEventListener('click', toggle); });
    draw();

    // Only while someone can see it.
    var timer = 0, seen = true;
    var run = function () {
      var go = seen && !document.hidden;
      if (go && !timer) timer = setInterval(tick, STEP * 1000);
      if (!go && timer) { clearInterval(timer); timer = 0; }
      demo.dataset.run = go ? '1' : '0';
    };
    if ('IntersectionObserver' in window) {
      new IntersectionObserver(function (e) { seen = e[e.length - 1].isIntersecting; run(); }).observe(demo);
    }
    document.addEventListener('visibilitychange', run);
    run();
  }

  /* Tabs: arrows, Home and End move, as in the app. */
  document.querySelectorAll('[data-tabs]').forEach(function (box) {
    var tabs = Array.prototype.slice.call(box.querySelectorAll('[role="tab"]'));
    var pick = function (n, focus) {
      tabs.forEach(function (t, k) {
        var on = k === n;
        t.setAttribute('aria-selected', String(on));
        t.tabIndex = on ? 0 : -1;
        document.getElementById(t.getAttribute('aria-controls')).toggleAttribute('data-off', !on);
      });
      if (focus) tabs[n].focus();
    };
    tabs.forEach(function (t, k) {
      t.addEventListener('click', function () { pick(k); });
      t.addEventListener('keydown', function (e) {
        var to = { ArrowRight: k + 1, ArrowDown: k + 1, ArrowLeft: k - 1, ArrowUp: k - 1, Home: 0, End: tabs.length - 1 }[e.key];
        if (to === undefined) return;
        e.preventDefault();
        pick((to + tabs.length) % tabs.length, true);
      });
    });
  });

  /* The menu of the phone closes once a section is picked. */
  document.querySelectorAll('details.menu').forEach(function (d) {
    d.addEventListener('click', function (e) { if (e.target.closest('a')) d.open = false; });
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape' && d.open) { d.open = false; d.querySelector('summary').focus(); } });
    document.addEventListener('click', function (e) { if (d.open && !d.contains(e.target)) d.open = false; });
  });
})();
