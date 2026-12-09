<script lang="ts">
  import { marked } from 'marked';
  import { showToast } from '../state';

  let { text = '' }: { text?: string } = $props();

  const renderer = new marked.Renderer();
  renderer.link = ({ href, title, tokens }) => {
    const label = marked.Parser.parseInline(tokens);
    const safeHref = href && /^(https?:|mailto:|#)/i.test(href) ? href : '#';
    const titleAttr = title ? ` title="${title.replace(/"/g, '&quot;')}"` : '';
    return `<a href="${safeHref.replace(/"/g, '&quot;')}" target="_blank" rel="noopener noreferrer"${titleAttr}>${label}</a>`;
  };
  renderer.code = ({ text: codeText, lang }) => {
    const cleanLang = (lang || 'text').replace(/[^a-zA-Z0-9_+-]/g, '').slice(0, 24) || 'text';
    const esc = codeText.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
    return `<div class="code-wrap"><div class="code-head"><span>${cleanLang}</span><button type="button" class="code-copy" data-copy-code="1">Copy</button></div><pre><code>${esc}</code></pre></div>`;
  };
  renderer.html = ({ text: raw }) => raw.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

  const html = $derived(marked.parse(text || '', { async: false, gfm: true, breaks: false, renderer }) as string);

  function onClick(event: MouseEvent) {
    const target = event.target as HTMLElement | null;
    const btn = target?.closest<HTMLButtonElement>('button[data-copy-code]');
    if (!btn) return;
    const pre = btn.closest('.code-wrap')?.querySelector('pre');
    if (!pre) return;
    const content = pre.textContent ?? '';
    navigator.clipboard?.writeText(content).then(() => {
      btn.textContent = 'Copied';
      showToast('Code copied', 'ok');
      setTimeout(() => { btn.textContent = 'Copy'; }, 1600);
    }).catch(() => {});
  }
</script>

<div class="markdown" role="presentation" onclick={onClick}>{@html html}</div>
