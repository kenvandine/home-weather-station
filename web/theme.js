// Runs before first paint so that a saved theme does not flash.
try {
  const t = localStorage.getItem('theme');
  if (t) document.documentElement.dataset.theme = t;
} catch { /* storage is off; follow the system */ }
