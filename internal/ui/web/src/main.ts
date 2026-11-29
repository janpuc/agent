import { mount } from 'svelte';
import App from './App.svelte';

mount(App, { target: document.getElementById('app')! });

// Register service worker for app-shell caching.
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js');
}
