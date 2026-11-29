import assert from 'node:assert/strict';
import test from 'node:test';
import { needsCount, triageLabel } from './attention.ts';

test('one count of every attention kind, named in the summary', () => {
  const items = [{ kind: 'decision' }, { kind: 'ready' }] as const;
  assert.equal(needsCount(items), 2);
  assert.equal(triageLabel(items), '1\u00a0decision and 1\u00a0reply to read');
  assert.equal(triageLabel([{ kind: 'blocker' }, { kind: 'ready' }, { kind: 'ready' }, { kind: 'decision' }]),
    '1\u00a0blocker, 1\u00a0decision and 2\u00a0replies to read');
  assert.equal(needsCount([]), 0);
  assert.equal(triageLabel([]), '');
});
