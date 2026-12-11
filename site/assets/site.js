// Runs in <head>: marks JS as available (for reveal styles) and applies the saved theme before paint.
// Theme toggle: follows the system until the visitor chooses, then remembers.
(function () {
  var root = document.documentElement;
  var KEY = 'openedge-theme';
  root.classList.add('js');
  var saved = null;
  try { saved = localStorage.getItem(KEY); } catch (e) { /* storage blocked */ }
  if (saved === 'light' || saved === 'dark') root.setAttribute('data-theme', saved);

  function current() {
    var t = root.getAttribute('data-theme');
    if (t) return t;
    return window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  function sync(btn) {
    var dark = current() === 'dark';
    btn.setAttribute('aria-pressed', String(dark));
    if (!root.getAttribute('data-theme')) root.setAttribute('data-theme', dark ? 'dark' : 'light');
  }
  document.addEventListener('DOMContentLoaded', function () {
    var btn = document.getElementById('theme-toggle');
    if (!btn) return;
    sync(btn);
    btn.addEventListener('click', function () {
      var next = current() === 'dark' ? 'light' : 'dark';
      root.setAttribute('data-theme', next);
      try { localStorage.setItem(KEY, next); } catch (e) { /* storage blocked */ }
      sync(btn);
    });
  });
})();
