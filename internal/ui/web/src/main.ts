import { mount } from 'svelte';
import { get } from 'svelte/store';
import App from './App.svelte';
import { drafts, updateReady } from './state';

mount(App, { target: document.getElementById('app')! });

// Keep the fixed viewport shell matched to visualViewport so iOS Safari's on-screen keyboard and
// dynamic address bar shrink the shell instead of panning or scrolling the document.
function syncVisualViewport() {
  const vv = window.visualViewport;
  const height = Math.floor(vv ? vv.height : window.innerHeight);
  const top = Math.max(0, Math.round(vv ? vv.offsetTop : 0));
  const rootStyle = document.documentElement.style;
  if (height > 0) rootStyle.setProperty('--vvh', `${height}px`);
  rootStyle.setProperty('--vv-top', `${top}px`);
  if (window.scrollY !== 0 || window.scrollX !== 0) {
    window.scrollTo(0, 0);
  }
}
syncVisualViewport();
window.visualViewport?.addEventListener('resize', syncVisualViewport);
window.visualViewport?.addEventListener('scroll', syncVisualViewport);
window.addEventListener('resize', syncVisualViewport);
window.addEventListener('orientationchange', syncVisualViewport);

// Register service worker for app-shell caching. After a worker activates and claims windows, it
// posts its build SHELL list: if this tab's hashed bundle is in that list it is already current,
// otherwise reload cleanly unless the operator has an unsent draft.
if ('serviceWorker' in navigator) {
  const currentBundle = document.querySelector<HTMLScriptElement>('script[type="module"][src^="/assets/index-"]')?.getAttribute('src') ?? '';
  let reloading = false;
  navigator.serviceWorker.addEventListener('message', (event) => {
    if (!currentBundle || reloading || event.data?.type !== 'cockpit-sw-active') return;
    const shell = event.data.shell;
    if (Array.isArray(shell) && shell.includes(currentBundle)) return;
    const hasDraft = Object.values(get(drafts)).some(value => value.trim().length > 0);
    if (hasDraft) {
      updateReady.set(true);
      return;
    }
    reloading = true;
    location.reload();
  });
  navigator.serviceWorker.register('/sw.js', { updateViaCache: 'none' }).then((reg) => {
    const check = () => { void reg.update().catch(() => {}); };
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible') check();
    });
    window.addEventListener('pageshow', (event) => {
      if (event.persisted) check();
    });
  }).catch(() => {});
}
