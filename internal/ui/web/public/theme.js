// Run before stylesheets so saved scheme applies on first paint with zero flash.
(() => {
  let saved;
  try { saved = localStorage.getItem('agent-cockpit.theme'); } catch { /* ignore */ }
  const explicit = saved === 'light' || saved === 'dark';
  if (explicit) document.documentElement.dataset.theme = saved;
  const dark = explicit ? saved === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
  const cs = document.querySelector('meta[name="color-scheme"]');
  if (cs) cs.content = dark ? 'dark' : 'light';
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => {
    m.content = dark ? '#09090B' : '#FAFAF9';
  });
})();
