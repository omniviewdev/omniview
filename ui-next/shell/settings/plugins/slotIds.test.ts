import { describe, expect, it } from 'vitest';
import { parseSlotKey, slotKeyOf } from './slotIds';

describe('the key a declared view name is looked up under', () => {
  it('qualifies a plugin name with the plugin whose page it is', () => {
    expect(slotKeyOf('acme', 'plugin:swatch')).toBe('plugin:acme:swatch');
    expect(parseSlotKey('plugin:acme:swatch')).toEqual({ pluginId: 'acme', id: 'swatch' });
  });

  it("names nothing on a plugin's page for a host slot, another plugin's name, or a malformed one", () => {
    for (const declared of [
      'host:keymap',
      'host:theme-picker',
      'plugin:other:swatch',
      'plugin:',
      'plugin:a/b',
      'swatch',
      '',
    ]) {
      expect(slotKeyOf('acme', declared), declared).toBeUndefined();
    }
  });

  it("leaves a name of the host's own pages as declared", () => {
    expect(slotKeyOf(undefined, 'host:keymap')).toBe('host:keymap');
    expect(slotKeyOf(undefined, undefined)).toBeUndefined();
  });
});
