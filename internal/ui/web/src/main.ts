import { mount } from 'svelte';
import { get } from 'svelte/store';
import App from './App.svelte';
import { drafts, updateReady } from './state';

mount(App, { target: document.getElementById('app')! });

function syncVisualViewport() {
  const vv = window.visualViewport;
  const height = Math.floor(vv ? vv.height : window.innerHeight);
  const top = Math.max(0, Math.round(vv ? vv.offsetTop : 0));
  const root = document.documentElement;
  if (height > 0) root.style.setProperty('--vvh', `${height}px`);
  root.style.setProperty('--vv-top', `${top}px`);
  const keyboardOpen = vv ? window.innerHeight - vv.height > 120 : false;
  root.dataset.keyboard = keyboardOpen ? '1' : '0';
  if (window.scrollY !== 0 || window.scrollX !== 0) {
    window.scrollTo(0, 0);
  }
}

syncVisualViewport();
window.visualViewport?.addEventListener('resize', syncVisualViewport);
window.visualViewport?.addEventListener('scroll', syncVisualViewport);
window.addEventListener('resize', syncVisualViewport);
window.addEventListener('orientationchange', () => {
  syncVisualViewport();
  setTimeout(syncVisualViewport, 150);
});
window.addEventListener('focusin', () => {
  setTimeout(syncVisualViewport, 50);
  setTimeout(syncVisualViewport, 250);
});
window.addEventListener('focusout', () => {
  setTimeout(syncVisualViewport, 80);
});

if ('serviceWorker' in navigator) {
  const currentBundle = document.querySelector<HTMLScriptElement>('script[type="module"][src^="/assets/index-"]')?.getAttribute('src') ?? '';
  let reloading = false;
  navigator.serviceWorker.addEventListener('message', (event) => {
    if (!currentBundle || reloading || event.data?.type !== 'cockpit-sw-active') return;
    const shell = event.data.shell;
    if (Array.isArray(shell) && shell.includes(currentBundle)) return;
    const hasDraft = Object.values(get(drafts)).some((value) => value.trim().length > 0);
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
