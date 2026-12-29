import { afterEach, describe, expect, it, vi } from 'vitest';
import type { LinkedResource } from '@omniviewdev/kit';
import { openResource, provideResourceOpener, type ResourceOpener } from './openResource';

const GADGET: LinkedResource = {
  plugin: 'acme',
  connection: 'north',
  reference: {
    address: {
      provider: 'acme',
      type: 'gadgets',
      scope: [{ dimension: 'bay', value: 'east' }],
      id: 'bolt',
    },
  },
};
const CLICK = {
  type: 'click',
  button: 0,
  metaKey: true,
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
};

const withdrawals: Array<() => void> = [];
const provide = (opener: ResourceOpener): void => {
  withdrawals.push(provideResourceOpener(opener));
};

afterEach(() => {
  for (const withdraw of withdrawals.splice(0)) {
    withdraw();
  }
});

describe('openResource', () => {
  it('says the resource cannot be opened when the window has said nothing of how to open one', () => {
    expect(openResource(GADGET)).toBe('unavailable');
  });

  it("hands the resource and what the person did to the window's opener, and answers what it answered", () => {
    const open = vi.fn<ResourceOpener>(() => 'opened');
    provide(open);

    expect(openResource(GADGET, CLICK)).toBe('opened');
    expect(openResource(GADGET)).toBe('opened');
    expect(open.mock.calls).toEqual([
      [GADGET, CLICK],
      [GADGET, undefined],
    ]);
  });

  it('answers `unavailable` when the window found no page that shows it', () => {
    provide(() => 'unavailable');
    expect(openResource(GADGET)).toBe('unavailable');
  });

  it('stops asking an opener that the window withdrew, and one that was replaced does not withdraw the one that replaced it', () => {
    const first = vi.fn<ResourceOpener>(() => 'opened');
    const second = vi.fn<ResourceOpener>(() => 'opened');
    const withdrawFirst = provideResourceOpener(first);
    provide(second);

    withdrawFirst();
    expect(openResource(GADGET)).toBe('opened');
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);

    withdrawals.splice(0).forEach((withdraw) => {
      withdraw();
    });
    expect(openResource(GADGET)).toBe('unavailable');
  });
});
