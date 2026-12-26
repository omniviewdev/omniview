import { expect, it, vi } from 'vitest';
import { countPresses, lastPress } from './presses';

// An engine lets nobody make a trusted event, so the listeners are told of one that says it is.
it('counts what a person presses, once, and not a script or a key that is held', () => {
  const listen = vi.spyOn(window, 'addEventListener');
  countPresses();
  countPresses();
  expect(listen.mock.calls.map(([type]) => type)).toEqual(['pointerdown', 'keydown']);
  const heard = Object.fromEntries(listen.mock.calls.map(([type, listener]) => [type, listener as (event: unknown) => void]));
  heard.pointerdown({ isTrusted: false });
  heard.keydown({ isTrusted: false, repeat: false });
  expect(lastPress()).toBe(0);
  heard.pointerdown({ isTrusted: true });
  heard.keydown({ isTrusted: true, repeat: false });
  heard.keydown({ isTrusted: true, repeat: true });
  expect(lastPress()).toBe(2);
});
