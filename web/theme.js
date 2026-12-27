// Runs before first paint so that a saved theme does not flash. An empty name
// follows the system.
function showTheme(name) {
  if (name) document.documentElement.dataset.theme = name; else delete document.documentElement.dataset.theme;
  // The bar around an installed app takes the page's colour.
  for (const m of document.querySelectorAll('meta[name="theme-color"]')) {
    m.content = (name || m.dataset.scheme) === 'dark' ? '#0c1217' : '#edf1f4';
  }
}
try { showTheme(localStorage.getItem('theme')); } catch { /* storage is off; follow the system */ }
