import { beforeEach, describe, expect, it, vi } from 'vitest';

// An engine lets nobody make a trusted event, so the listeners are told of one that says it is.
let press: (
  type: string,
  over?: { readonly isTrusted?: boolean; readonly repeat?: boolean },
) => void;
let counted: () => number;

beforeEach(async () => {
  vi.resetModules();
  const { countPresses, lastPress } = await import('./presses');
  const listen = vi.spyOn(window, 'addEventListener');
  countPresses();
  const heard = new Map(
    listen.mock.calls.map(([type, listener]) => [type, listener as (event: unknown) => void]),
  );
  countPresses();
  expect(listen).toHaveBeenCalledTimes(heard.size);
  listen.mockRestore();
  press = (type, over) => {
    heard.get(type)?.({
      type,
      isTrusted: true,
      ...(type === 'keydown' ? { repeat: false } : {}),
      ...over,
    });
  };

  counted = lastPress;
});

describe('the presses of a person', () => {
  it('are a pointer or a key that goes down, with the click it makes', () => {
    press('pointerdown');
    press('click');
    expect(counted()).toBe(1);
    press('keydown');
    press('click');
    expect(counted()).toBe(2);
    press('pointerdown');
    press('auxclick');
    expect(counted()).toBe(3);
  });

  it('are one for a key that is held, however often it clicks', () => {
    press('keydown');
    press('click');
    for (let repeat = 0; repeat < 5; repeat += 1) {
      press('keydown', { repeat: true });
      press('click');
    }

    expect(counted()).toBe(1);
  });

  it('are also a click that no pointer and no key came before, as an assistive tool makes: each is one', () => {
    press('click');
    press('click');
    expect(counted()).toBe(2);
    press('pointerdown');
    press('auxclick');
    press('click');
    expect(counted()).toBe(4);
  });

  it('are nothing that a script makes', () => {
    for (const type of ['pointerdown', 'keydown', 'click']) {
      press(type, { isTrusted: false });
    }

    expect(counted()).toBe(0);
    // Nor does a script take the place of the click that follows.
    press('pointerdown');
    press('click', { isTrusted: false });
    press('click');
    expect(counted()).toBe(1);
  });
});
