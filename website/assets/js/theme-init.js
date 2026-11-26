/* Apply the saved theme (or the system preference) before the first paint. */
(function () {
  try {
    var key = 'routenest-site-theme';
    var saved = localStorage.getItem(key);
    var dark = saved === 'dark' || (saved !== 'light' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
    document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light');
  } catch (e) {
    document.documentElement.setAttribute('data-theme', 'light');
  }
})();
