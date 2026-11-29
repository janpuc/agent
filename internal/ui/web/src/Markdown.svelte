<script lang="ts">
  import { Lexer } from 'marked';
  import type { Token, Tokens } from 'marked';

  let { text, bare = false }: { text: string; bare?: boolean } = $props();
  let nodes = $derived(Lexer.lex(text, { gfm: true }));
</script>

{#snippet render(tokens: Token[], flat = false)}
  {#each tokens as token}
    {#if token.type === 'paragraph' && !flat}
      <p class="prose">{@render render((token as Tokens.Paragraph).tokens, true)}</p>
    {:else if token.type === 'strong'}
      <strong>{@render render((token as Tokens.Strong).tokens, true)}</strong>
    {:else if token.type === 'em'}
      <em>{@render render((token as Tokens.Em).tokens, true)}</em>
    {:else if token.type === 'del'}
      <s>{@render render((token as Tokens.Del).tokens, true)}</s>
    {:else if token.type === 'codespan'}
      <!-- A path or id may wrap after a slash or underscore rather than mid word. -->
      <code>{#each token.text.split(/(?<=[/_])/) as part, i}{#if i}<wbr>{/if}{part}{/each}</code>
    {:else if token.type === 'code'}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (Scrollable code must be keyboard reachable.) -->
      <pre class="markdown-code" tabindex="0" aria-label="Code sample"><code>{token.text}</code></pre>
    {:else if token.type === 'blockquote'}
      <blockquote>{@render render((token as Tokens.Blockquote).tokens)}</blockquote>
    {:else if token.type === 'list'}
      {@const items = (token as Tokens.List).items}
      {#if token.ordered}
        <ol start={typeof token.start === 'number' ? token.start : 1}>{#each items as item}<li>{@render render(item.tokens, true)}</li>{/each}</ol>
      {:else}
        <ul>{#each items as item}<li>{@render render(item.tokens, true)}</li>{/each}</ul>
      {/if}
    {:else if token.type === 'heading'}
      <h3>{@render render((token as Tokens.Heading).tokens, true)}</h3>
    {:else if token.type === 'hr'}
      <hr>
    {:else if token.type === 'br'}
      <br>
    {:else if token.type === 'image'}
      {#if token.text}<span class="meta">[Image omitted: {token.text}]</span>{/if}
    {:else if token.type === 'html'}
      {token.raw}
    {:else if token.type === 'space'}
      <!-- Block separation is handled by CSS. -->
    {:else if 'tokens' in token && Array.isArray(token.tokens)}
      {@render render(token.tokens, true)}
    {:else}
      {'text' in token && typeof token.text === 'string' ? token.text : token.raw}
    {/if}
  {/each}
{/snippet}

{#if bare}
  {@render render(nodes, true)}
{:else}
  <div class="markdown">{@render render(nodes)}</div>
{/if}
