import { afterEach, describe, expect, it, vi } from 'vitest';
import { eventOf, thousandRows } from './dispatch.fixture';
import { createKeymap } from './keymap';

// A keydown is one indexed lookup however many bindings there are: it reads one chord's list from a map, and picks the binding of its context from that list. It never scans the bindings.

afterEach(() => {
  vi.restoreAllMocks();
});

describe('dispatching a keydown', () => {
  it('reads one map entry, and none of the thousand bindings is looked at', () => {
    const rows = thousandRows();
    expect(rows).toHaveLength(1_000);
    const keymap = createKeymap({ platform: 'other', nativeWindow: true, defaults: rows });
    const last = rows.at(-1)!;
    const event = eventOf(last.chord);
    const get = vi.spyOn(Map.prototype, 'get');
    expect(keymap.find(event, ['global'])?.command).toBe(last.command);
    expect(get).toHaveBeenCalledTimes(1);
    // The route that asks again for the same press does not read the index again.
    expect(keymap.find(event, ['global', 'panel'])?.command).toBe(last.command);
    expect(get).toHaveBeenCalledTimes(1);
  });

  it('reads one more entry only where a chord says it is read by the letter a key made, and never more', () => {
    const rows = [
      ...thousandRows().slice(0, 999),
      {
        command: 'host.search',
        context: 'global' as const,
        chord: 'Mod+K',
        match: 'character' as const,
      },
    ];
    const keymap = createKeymap({ platform: 'mac', nativeWindow: true, defaults: rows });
    const get = vi.spyOn(Map.prototype, 'get');
    keymap.find(
      { code: 'KeyV', key: 'k', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false },
      ['global'],
    );
    expect(get).toHaveBeenCalledTimes(2);
  });
});
