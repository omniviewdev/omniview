import { describe, expect, it } from 'vitest';
import { createLineBuffer } from './logBuffer';

/** A buffer, with lines pushed as `source:text`. */
function bufferOf(maxLines = 100, maxChars = 1000) {
  const buffer = createLineBuffer(maxLines, maxChars);
  return {
    buffer,
    push: (...lines: string[]) => {
      for (const each of lines) {
        const [source = '', text = ''] = each.split(':');
        buffer.push({
          source,
          text,
          timestamp: '',
          level: undefined,
          origin: 'current',
          replay: false,
        });
      }
      buffer.enforceBounds();
    },
    lost: (bySource: Record<string, number>) => {
      buffer.dropByHost(new Map(Object.entries(bySource)));
    },
    read: (max = 100) => {
      const { lines, ...rest } = buffer.read(max);
      return { texts: lines.map(({ seq, text }) => `${String(seq)} ${text}`), ...rest };
    },
  };
}

describe('the lines a session holds', () => {
  it('adds what the host dropped to what the bound drops, for each source', () => {
    const { buffer, push, lost, read } = bufferOf(3);
    lost({ a: 3, b: 2 });
    push('a:a1', 'b:b1', 'a:a2', 'b:b2');
    expect([buffer.received(), buffer.dropped(), buffer.held()]).toEqual([9, 6, 3]);
    expect(read()).toEqual({
      texts: ['7 b1', '8 a2', '9 b2'],
      dropped: 6,
      droppedBySource: { a: 4, b: 2 },
      held: 0,
    });
  });

  it('ends a read at every place the host dropped lines, whatever it is asked for, and the batch after it says them', () => {
    const { push, lost, read } = bufferOf();
    push('a:a1');
    lost({ a: 1 });
    lost({ a: 1 });
    push('b:b4');
    lost({ b: 1 });
    push('a:a6', 'b:b7');
    expect([read(), read(), read()]).toEqual([
      { texts: ['1 a1'], dropped: 0, held: 3 },
      { texts: ['4 b4'], dropped: 2, droppedBySource: { a: 2 }, held: 2 },
      { texts: ['6 a6', '7 b7'], dropped: 1, droppedBySource: { b: 1 }, held: 0 },
    ]);
  });

  it('says both losses before the first line when the lines before the drop of the host were let go of', () => {
    const { push, lost, read } = bufferOf(2);
    push('a:a1', 'a:a2');
    lost({ a: 3 });
    push('a:a6', 'a:a7');
    expect(read()).toEqual({
      texts: ['6 a6', '7 a7'],
      dropped: 5,
      droppedBySource: { a: 5 },
      held: 0,
    });
  });

  it('has something to read for a drop that no line follows', () => {
    const { buffer, push, lost, read } = bufferOf();
    push('a:a1');
    lost({ a: 3 });
    expect(read()).toMatchObject({ texts: ['1 a1'], dropped: 0, held: 0 });
    expect(buffer.readable()).toBe(true);
    expect(read()).toMatchObject({ texts: [], dropped: 3, droppedBySource: { a: 3 } });
    expect(buffer.readable()).toBe(false);
    expect(read()).toEqual({ texts: [], dropped: 0, held: 0 });
  });

  it('bounds the characters held, drops a line that alone is over the bound, and counts them out as they are read', () => {
    const { buffer, push, read } = bufferOf(100, 4);
    push('a:abc', 'a:toolong');
    expect(read()).toMatchObject({ texts: [], dropped: 2 });
    push('a:abc');
    expect(read().texts).toEqual(['3 abc']);
    push('a:abcd');
    expect([buffer.held(), buffer.dropped()]).toEqual([1, 2]);
  });

  it('gives at most the lines it is asked for, oldest first, and says what is left', () => {
    const { buffer, push, read } = bufferOf();
    push('a:1', 'a:2', 'a:3');
    expect(read(0)).toEqual({ texts: [], dropped: 0, held: 3 });
    expect(read(2)).toEqual({ texts: ['1 1', '2 2'], dropped: 0, held: 1 });
    expect(buffer.oldestSeq()).toBe(3);
    buffer.clear();
    expect([buffer.held(), buffer.received(), buffer.oldestSeq()]).toEqual([0, 3, Infinity]);
  });
});
