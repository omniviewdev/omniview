import { describe, expect, it, vi } from 'vitest';
import { createWindowMemory, RECENT_STATEMENTS } from './windowMemory';

describe('the statements run in a window', () => {
  it('are listed newest first, each once, by its text with line breaks as line feeds', () => {
    const { statements } = createWindowMemory();
    statements.ran('RETURN 1');
    statements.ran('RETURN 2');
    statements.ran('RETURN 1');
    statements.ran('MATCH (n)\r\nRETURN n');
    statements.ran('MATCH (n)\nRETURN n');

    expect(statements.list()).toEqual(['MATCH (n)\nRETURN n', 'RETURN 1', 'RETURN 2']);
  });

  it('are the last twenty: the oldest is dropped when a twenty-first is run', () => {
    const { statements } = createWindowMemory();
    for (let index = 1; index <= RECENT_STATEMENTS + 1; index += 1) {
      statements.ran(`RETURN ${index}`);
    }

    expect(RECENT_STATEMENTS).toBe(20);
    expect(statements.list()).toHaveLength(20);
    expect(statements.list()[0]).toBe('RETURN 21');
    expect(statements.list().at(-1)).toBe('RETURN 2');

    statements.ran('RETURN 2');
    expect(statements.list()).toHaveLength(20);
    expect(statements.list()[0]).toBe('RETURN 2');
    expect(statements.list().at(-1)).toBe('RETURN 3');
  });

  it('hold nothing for a statement that is only space', () => {
    const { statements } = createWindowMemory();
    statements.ran('  \n ');

    expect(statements.list()).toEqual([]);
  });

  it('are one list for every page of a window, and none of another window', () => {
    const window = createWindowMemory();
    const other = createWindowMemory();
    window.statements.ran('RETURN 1');

    expect(window.statements.list()).toEqual(['RETURN 1']);
    expect(other.statements.list()).toEqual([]);
  });

  it('answer the same list until one is run or the list is cleared, and tell whoever follows when that happens', () => {
    const { statements } = createWindowMemory();
    const told = vi.fn();
    const stop = statements.subscribe(told);
    statements.ran('RETURN 1');
    const held = statements.list();

    expect(statements.list()).toBe(held);
    expect(told).toHaveBeenCalledTimes(1);

    statements.clear();
    expect(statements.list()).toEqual([]);
    expect(told).toHaveBeenCalledTimes(2);

    statements.clear();
    expect(told).toHaveBeenCalledTimes(2);

    stop();
    statements.ran('RETURN 2');
    expect(told).toHaveBeenCalledTimes(2);
  });
});
