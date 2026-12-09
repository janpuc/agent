import { describe, test } from 'node:test';
import assert from 'node:assert/strict';
import { sortAttention, splitAttention } from './attention.ts';

describe('attention sorting', () => {
  test('orders decisions before replies and newest first', () => {
    const items = [
      { id: 'r1', kind: 'ready' as const, label: 'Reply', title: 'Done', subtitle: 'a / t1', at: '2026-12-09T12:00:00Z', projectId: 'a', conversationId: 'a__t1', messageId: '' },
      { id: 'd1', kind: 'decision' as const, label: 'Decision', title: 'Approve?', subtitle: 'b / t2', at: '2026-12-09T11:00:00Z', projectId: 'b', conversationId: 'b__t2', messageId: '' },
      { id: 'd2', kind: 'decision' as const, label: 'Decision', title: 'Approve 2?', subtitle: 'b / t3', at: '2026-12-09T13:00:00Z', projectId: 'b', conversationId: 'b__t3', messageId: '' },
    ];
    const sorted = sortAttention(items);
    assert.deepEqual(sorted.map((x) => x.id), ['d2', 'd1', 'r1']);
    const split = splitAttention(items);
    assert.equal(split.decisions.length, 2);
    assert.equal(split.replies.length, 1);
  });
});
