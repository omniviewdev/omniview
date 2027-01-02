import { describe, expect, it } from 'vitest';
import { createLineBuffer } from './logBuffer';
import type { LogLine } from './logTypes';

const line = (seq: number): LogLine => ({
  seq,
  source: '',
  timestamp: '',
  text: String(seq),
  level: undefined,
  origin: 'current',
});

describe('the lines that nobody has read yet', () => {
  it('are given once and in their order, however they are read and come', () => {
    const buffer = createLineBuffer();
    const read: number[] = [];
    let next = 1;
    for (const [come, asked] of [
      [5, 2],
      [0, 1],
      [300, 7],
      [1, 250],
      [3, 1000],
    ] as const) {
      for (let count = 0; count < come; count += 1) {
        buffer.push(line(next));
        next += 1;
      }

      const batch = buffer.read(asked);
      expect(batch.held).toBe(next - 1 - read.length - batch.lines.length);
      read.push(...batch.lines.map(({ seq }) => seq));
    }

    expect(read).toEqual(Array.from({ length: 309 }, (_, index) => index + 1));
    expect(buffer.readable()).toBe(false);
  });

  it('say a start that no line follows yet, once, and ask for no more than is taken', () => {
    const buffer = createLineBuffer();
    buffer.push(line(1));
    buffer.restart();
    expect(buffer.readable()).toBe(true);
    expect(buffer.read(5)).toEqual({ lines: [], dropped: 0, held: 0, fresh: true });
    expect(buffer.readable()).toBe(false);
    for (let seq = 1; seq <= 10_000; seq += 1) {
      buffer.push(line(seq));
    }

    expect(buffer.hasRoom()).toBe(false);
    expect(buffer.read(0)).toEqual({ lines: [], dropped: 0, held: 10_000 });
    buffer.read(1);
    expect(buffer.hasRoom()).toBe(true);
  });
});
