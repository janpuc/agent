import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { defineConfig } from 'vite';
import type { Plugin } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// Writes the service worker's precache list from the built files, so the app shell works offline
// after the first visit and each build of the shell or the worker gets its own cache version.
function precache(): Plugin {
  let outDir = '';
  return {
    name: 'cockpit-precache',
    apply: 'build',
    configResolved(config) { outDir = path.resolve(config.root, config.build.outDir); },
    writeBundle() {
      const files: string[] = [];
      const walk = (dir: string) => {
        for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
          const full = path.join(dir, entry.name);
          if (entry.isDirectory()) walk(full);
          else files.push('/' + path.relative(outDir, full).split(path.sep).join('/'));
        }
      };
      walk(outDir);
      const shell = files.filter(file => file !== '/sw.js' && !file.startsWith('/licenses/')).sort();
      const worker = path.join(outDir, 'sw.js');
      const source = fs.readFileSync(worker, 'utf8');
      // The worker's own source is part of the name, so a worker-only change still gets a new
      // cache and the old one is deleted on activate.
      const hash = createHash('sha256').update(source);
      for (const file of shell) hash.update(file).update(fs.readFileSync(path.join(outDir, file)));
      const cache = /^const CACHE = .*;$/m;
      const list = /^const SHELL = .*;$/m;
      if (!cache.test(source) || !list.test(source)) throw new Error('sw.js lost its CACHE or SHELL line');
      fs.writeFileSync(worker, source
        .replace(cache, `const CACHE = 'cockpit-${hash.digest('hex').slice(0, 12)}';`)
        .replace(list, `const SHELL = ${JSON.stringify(['/', ...shell])};`));
    }
  };
}

export default defineConfig({
  plugins: [svelte(), precache()],
  build: {
    outDir: '../assets/bundle',
    emptyOutDir: true,
    assetsInlineLimit: 0,
    sourcemap: false
  }
});
