// Run before the stylesheets so the saved scheme applies on the first paint.
(() => {
  let saved;
  try { saved = localStorage.getItem('agent-cockpit.theme'); } catch { /* Use the system scheme. */ }
  const explicit = saved === 'light' || saved === 'dark';
  if (explicit) document.documentElement.dataset.theme = saved;
  const dark = explicit ? saved === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
  document.querySelector('meta[name="color-scheme"]').content = dark ? 'dark' : 'light';
  document.querySelector('meta[name="theme-color"]').content = dark ? '#0B0C0F' : '#F5F6F8';
})();
