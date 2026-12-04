// Runs before first paint (blocking, same-origin: the CSP allows it). Mirrors initialPreference in
// src/contexts/ThemeContext.tsx: only an `ab-theme-v2` choice counts; the legacy `ab-theme` is ignored.
(function () {
  var theme;
  try { theme = localStorage.getItem('ab-theme-v2'); } catch (e) { /* Blocked storage follows the OS. */ }
  if (theme !== 'dark' && theme !== 'light') theme = window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  document.documentElement.setAttribute('data-theme', theme);
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute('content', theme === 'dark' ? '#0d0d0f' : '#f5f5f7');
})();
