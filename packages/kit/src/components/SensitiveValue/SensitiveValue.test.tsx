import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { act, fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { Activity, Profiler, StrictMode, useLayoutEffect, type ReactElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { HiddenValue, SensitiveValue, type SensitiveValueProps } from './SensitiveValue';
import * as examples from './SensitiveValue.examples';

// jsdom has no layout: a table mounts the rows its region has room for, and the example of a table (InTable) needs a region that has some.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

const SENTINEL = 'zq7-sentinel-4f91c2';
const NAME = 'DB_PASSWORD';

// The kit's TypeScript lib (ES2023) has no `Promise.withResolvers`: the resolvers are kept by hand.
type Gate<T> = {
  readonly promise: Promise<T>;
  readonly resolve: (value: T) => void;
  readonly reject: (reason: unknown) => void;
};
function gate<T>(): Gate<T> {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((onResolve, onReject) => {
    resolve = onResolve;
    reject = onReject;
  });
  return { promise, resolve, reject };
}

/** Lets what is waiting on a promise run, and the renders it causes: a few turns of the microtask queue inside act. */
const settle = async () => {
  await act(async () => {
    for (let turn = 0; turn < 10; turn += 1) {
      await Promise.resolve();
    }
  });
};

const press = async (name: string) => {
  fireEvent.click(screen.getByRole('button', { name }));
  await settle();
};

/** Every character the document holds: its text and the value of every attribute. */
const everything = () => document.documentElement.outerHTML;
const occurrences = (text: string) => text.split(SENTINEL).length - 1;
const root = () => document.querySelector<HTMLElement>('[data-ov-part="sensitive-value"]')!;
const toggle = (name: string) => screen.getByRole('button', { name });

const covered = (props: Partial<SensitiveValueProps> = {}) => (
  <SensitiveValue label={NAME} size={32} reveal={async () => SENTINEL} resetKey="v1" {...props} />
);

const clipboard = (writeText: ((text: string) => Promise<void>) | undefined) => {
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: writeText === undefined ? undefined : { writeText },
  });
};

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  clipboard(undefined);
});

describe('SensitiveValue covered', () => {
  it('holds no value and asks for none: a mask, the size, a Reveal button, and no call until the person presses it', async () => {
    const reveal = vi.fn(async () => SENTINEL);
    const { rerender } = render(covered({ reveal }));
    expect(screen.getByRole('img', { name: `${NAME}, hidden` }).textContent).toBe('••••••••');
    expect(root().querySelector('[data-ov-part="size"]')?.textContent).toBe('32 B');
    expect(toggle(`Reveal ${NAME}`)).toBeTruthy();
    expect(screen.queryByRole('button', { name: `Copy ${NAME}` })).toBeNull();
    rerender(covered({ reveal, size: 64, resetKey: 'v2' }));
    fireEvent.focus(toggle(`Reveal ${NAME}`));
    fireEvent.mouseOver(toggle(`Reveal ${NAME}`));
    await settle();
    expect(reveal).not.toHaveBeenCalled();
    expect(occurrences(everything())).toBe(0);
  });

  it('draws the same mask for a value of any size: it does not tell how long the value is', () => {
    const masks = [0, 5, 32, 5000].map((size) => {
      const { unmount } = render(covered({ size }));
      const mask = screen.getByRole('img', { name: `${NAME}, hidden` }).textContent;
      unmount();
      return mask;
    });
    expect(new Set(masks)).toEqual(new Set(['••••••••']));
  });

  it('writes the size beside the mask in bytes and binary units, and nothing when there is no size to write', () => {
    const cases: ReadonlyArray<readonly [number | undefined, string | undefined]> = [
      [32, '32 B'],
      [1536, '1.5 KiB'],
      [0, '0 B'],
      [undefined, undefined],
      [Number.NaN, undefined],
      [-1, undefined],
      [Number.POSITIVE_INFINITY, undefined],
    ];
    for (const [size, written] of cases) {
      const { unmount } = render(covered({ size }));
      expect(root().querySelector('[data-ov-part="size"]')?.textContent, String(size)).toBe(
        written,
      );
      unmount();
    }
  });

  it('carries the mark that tells a snapshot to leave it out, covered and shown alike', async () => {
    render(covered());
    expect(root().hasAttribute('data-ov-sensitive')).toBe(true);
    await press(`Reveal ${NAME}`);
    expect(root().hasAttribute('data-ov-sensitive')).toBe(true);
  });

  it('draws no button when there is nothing to reveal it with, and still the mask', () => {
    render(covered({ reveal: undefined }));
    expect(screen.queryAllByRole('button')).toHaveLength(0);
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
  });
});

describe('SensitiveValue reveal', () => {
  it('reads the value on a press, once, and shows it in one place: a read-only field named for what it holds', async () => {
    const reveal = vi.fn(async () => SENTINEL);
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    expect(reveal).toHaveBeenCalledTimes(1);
    const field = screen.getByRole('textbox', { name: NAME });
    expect(field.textContent).toBe(SENTINEL);
    expect(field.getAttribute('aria-readonly')).toBe('true');
    expect(field.hasAttribute('data-ov-selectable')).toBe(true);
    expect(field.getAttribute('tabindex')).toBe('0');
    expect(occurrences(everything())).toBe(1);
    expect(screen.queryByRole('img', { name: `${NAME}, hidden` })).toBeNull();
    expect(toggle(`Hide ${NAME}`)).toBeTruthy();
    expect(toggle(`Copy ${NAME}`)).toBeTruthy();
  });

  it('puts the value in no attribute, no name, no tip and no description, and in nothing a tooltip would copy', async () => {
    render(covered());
    await press(`Reveal ${NAME}`);
    for (const element of document.querySelectorAll('*')) {
      for (const attribute of element.getAttributeNames()) {
        expect(element.getAttribute(attribute), `${element.tagName} ${attribute}`).not.toContain(
          SENTINEL,
        );
      }
    }

    const field = screen.getByRole('textbox', { name: NAME });
    for (const node of [field, ...field.querySelectorAll('*')]) {
      for (const marker of ['data-ov-clip', 'data-ov-full', 'data-ov-tip']) {
        expect(node.hasAttribute(marker), marker).toBe(false);
      }
    }

    expect(
      screen.getAllByRole('button').map((button) => button.getAttribute('aria-label')),
    ).toEqual([`Hide ${NAME}`, `Copy ${NAME}`]);
  });

  it('is busy while it waits, reads once for a press and a press again, and shows the mask until the value comes', async () => {
    const pending = gate<string>();
    const reveal = vi.fn(async () => pending.promise);
    render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    expect(toggle(`Reveal ${NAME}`).getAttribute('aria-busy')).toBe('true');
    expect(root().getAttribute('data-ov-state')).toBe('pending');
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    expect(reveal).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
    await act(async () => {
      pending.resolve(SENTINEL);
      await Promise.resolve();
    });
    await settle();
    expect(screen.getByRole('textbox', { name: NAME }).textContent).toBe(SENTINEL);
    expect(toggle(`Hide ${NAME}`).hasAttribute('aria-busy')).toBe(false);
  });

  it('covers the value on Hide and takes it out of the page, on the same button, which keeps the focus', async () => {
    render(covered());
    toggle(`Reveal ${NAME}`).focus();
    const button = toggle(`Reveal ${NAME}`);
    await press(`Reveal ${NAME}`);
    expect(toggle(`Hide ${NAME}`)).toBe(button);
    expect(document.activeElement).toBe(button);
    await press(`Hide ${NAME}`);
    expect(occurrences(everything())).toBe(0);
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
    expect(toggle(`Reveal ${NAME}`)).toBe(button);
    expect(document.activeElement).toBe(button);
    expect(screen.queryByRole('button', { name: `Copy ${NAME}` })).toBeNull();
  });

  it('keeps nothing between presses: it reads again for the next Reveal', async () => {
    const reveal = vi.fn(async () => SENTINEL);
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    await press(`Hide ${NAME}`);
    await press(`Reveal ${NAME}`);
    expect(reveal).toHaveBeenCalledTimes(2);
  });

  it('reads the value that the latest render passes, not one it was given before', async () => {
    const stale = vi.fn(async () => 'old');
    const fresh = vi.fn(async () => SENTINEL);
    const { rerender } = render(covered({ reveal: stale }));
    rerender(covered({ reveal: fresh }));
    await press(`Reveal ${NAME}`);
    expect(stale).not.toHaveBeenCalled();
    expect(fresh).toHaveBeenCalledTimes(1);
  });

  it('shows the dash of an empty value, named for it, in place of an empty field', async () => {
    render(covered({ reveal: async () => '' }));
    await press(`Reveal ${NAME}`);
    expect(screen.getByRole('img', { name: 'Empty value' }).textContent).toBe('—');
    expect(screen.queryByRole('textbox')).toBeNull();
  });

  it('marks a value of several lines, which its field holds whole', async () => {
    render(covered({ reveal: async () => `${SENTINEL}\nsecond line` }));
    await press(`Reveal ${NAME}`);
    const field = screen.getByRole('textbox', { name: NAME });
    expect(field.getAttribute('aria-multiline')).toBe('true');
    expect(field.textContent).toBe(`${SENTINEL}\nsecond line`);
  });
});

describe('SensitiveValue coverage again', () => {
  it('covers the value in the very commit that carries a new key: no render shows it under the key it was not read for', async () => {
    const seen: string[] = [];
    const watched = (resetKey: string) => (
      <Profiler id="value" onRender={() => seen.push(document.body.innerHTML)}>
        {covered({ resetKey })}
      </Profiler>
    );
    const { rerender } = render(watched('v1'));
    await press(`Reveal ${NAME}`);
    expect(occurrences(everything())).toBe(1);
    seen.length = 0;
    rerender(watched('v2'));
    await settle();
    expect(seen.length).toBeGreaterThan(0);
    expect(seen.filter((html) => occurrences(html) > 0)).toEqual([]);
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
    expect(toggle(`Reveal ${NAME}`)).toBeTruthy();
  });

  it('keeps the value while the key stays the same, whatever else changes', async () => {
    const { rerender } = render(covered());
    await press(`Reveal ${NAME}`);
    rerender(covered({ size: 64, mono: true }));
    await settle();
    expect(occurrences(everything())).toBe(1);
  });

  it('drops a value that arrives after the key changed, and does not show it under the new one', async () => {
    const pending = gate<string>();
    const { rerender } = render(covered({ reveal: async () => pending.promise }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(covered({ reveal: async () => pending.promise, resetKey: 'v2' }));
    await settle();
    await act(async () => {
      pending.resolve(SENTINEL);
      await Promise.resolve();
    });
    await settle();
    expect(occurrences(everything())).toBe(0);
    expect(root().getAttribute('data-ov-state')).toBe('covered');
    expect(toggle(`Reveal ${NAME}`).hasAttribute('aria-busy')).toBe(false);
  });

  it('drops a read that was out when the key changed, even when the key changes back before it ends', async () => {
    const pending = gate<string>();
    const reveal = async () => pending.promise;
    const { rerender } = render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(covered({ reveal, resetKey: 'v2' }));
    await settle();
    rerender(covered({ reveal, resetKey: 'v1' }));
    await settle();
    await act(async () => {
      pending.resolve(SENTINEL);
      await Promise.resolve();
    });
    await settle();
    expect(occurrences(everything())).toBe(0);
    expect(root().getAttribute('data-ov-state')).toBe('covered');
  });

  it('works in strict mode, which sets up and cleans up its effects once before the part is used', async () => {
    render(<StrictMode>{covered()}</StrictMode>);
    await press(`Reveal ${NAME}`);
    expect(occurrences(everything())).toBe(1);
    await press(`Hide ${NAME}`);
    expect(occurrences(everything())).toBe(0);
  });

  it('drops a value that arrives after the part is gone, without a word of complaint', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const pending = gate<string>();
    const { unmount } = render(covered({ reveal: async () => pending.promise }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    unmount();
    await act(async () => {
      pending.resolve(SENTINEL);
      await Promise.resolve();
    });
    expect(occurrences(everything())).toBe(0);
    expect(error).not.toHaveBeenCalled();
  });

  it('covers the value when the part is hidden with its page, and does not bring it back when the page is shown again', async () => {
    const page = (shown: boolean) => (
      <Activity mode={shown ? 'visible' : 'hidden'}>{covered()}</Activity>
    );
    const { rerender } = render(page(true));
    await press(`Reveal ${NAME}`);
    expect(occurrences(everything())).toBe(1);
    rerender(page(false));
    await settle();
    expect(occurrences(everything())).toBe(0);
    rerender(page(true));
    await settle();
    expect(occurrences(everything())).toBe(0);
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
    expect(toggle(`Reveal ${NAME}`)).toBeTruthy();
  });

  it('drops a value that arrives while its page is hidden', async () => {
    const pending = gate<string>();
    const page = (shown: boolean) => (
      <Activity mode={shown ? 'visible' : 'hidden'}>
        {covered({ reveal: async () => pending.promise })}
      </Activity>
    );
    const { rerender } = render(page(true));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(page(false));
    await settle();
    await act(async () => {
      pending.resolve(SENTINEL);
      await Promise.resolve();
    });
    await settle();
    rerender(page(true));
    await settle();
    expect(occurrences(everything())).toBe(0);
  });
});

describe('SensitiveValue cancels what it asked for', () => {
  /** A read that keeps the signal it is handed and ends when the signal does, as a call that honours it does (the answer never comes after an abort). */
  const honouring = () => {
    const signals: AbortSignal[] = [];
    const reveal = vi.fn(async (signal: AbortSignal) => {
      signals.push(signal);
      return new Promise<string>((_resolve, reject) => {
        signal.addEventListener('abort', () => {
          reject(signal.reason instanceof Error ? signal.reason : new Error('aborted'));
        });
      });
    });
    return { reveal, signals };
  };

  it('hands the read a signal that is not aborted while the read is out', async () => {
    const { reveal, signals } = honouring();
    render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    expect(signals).toHaveLength(1);
    expect(signals[0]?.aborted).toBe(false);
  });

  it('aborts the signal of a read that is out when the key changes: the call is cancelled, not only its answer ignored', async () => {
    const { reveal, signals } = honouring();
    const { rerender } = render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(covered({ reveal, resetKey: 'v2' }));
    await settle();
    expect(signals[0]?.aborted).toBe(true);
    expect(root().getAttribute('data-ov-state')).toBe('covered');
  });

  it('aborts it when the part leaves', async () => {
    const { reveal, signals } = honouring();
    const { unmount } = render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    unmount();
    await settle();
    expect(signals[0]?.aborted).toBe(true);
  });

  it('aborts it when the page the part is in is hidden', async () => {
    const { reveal, signals } = honouring();
    const page = (shown: boolean) => (
      <Activity mode={shown ? 'visible' : 'hidden'}>{covered({ reveal })}</Activity>
    );
    const { rerender } = render(page(true));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(page(false));
    await settle();
    expect(signals[0]?.aborted).toBe(true);
  });

  it('keeps the signal of a value for as long as the value is shown, and aborts it on Hide: the signal is the value’s time', async () => {
    const signals: AbortSignal[] = [];
    const reveal = vi.fn(async (signal: AbortSignal) => {
      signals.push(signal);
      return SENTINEL;
    });
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    expect(signals[0]?.aborted).toBe(false);
    await press(`Hide ${NAME}`);
    expect(signals[0]?.aborted).toBe(true);
  });

  it('aborts the signal of a value that is shown when the key changes', async () => {
    const signals: AbortSignal[] = [];
    const reveal = vi.fn(async (signal: AbortSignal) => {
      signals.push(signal);
      return SENTINEL;
    });
    const { rerender } = render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    rerender(covered({ reveal, resetKey: 'v2' }));
    await settle();
    expect(signals[0]?.aborted).toBe(true);
  });

  it('gives each press a signal of its own: the next read is not handed the aborted one', async () => {
    const signals: AbortSignal[] = [];
    const reveal = vi.fn(async (signal: AbortSignal) => {
      signals.push(signal);
      return SENTINEL;
    });
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    await press(`Hide ${NAME}`);
    await press(`Reveal ${NAME}`);
    expect(signals).toHaveLength(2);
    expect(signals[0]).not.toBe(signals[1]);
    expect(signals[0]?.aborted).toBe(true);
    expect(signals[1]?.aborted).toBe(false);
  });

  it('does not take the end of a read that it cancelled for a failure: no problem is shown, and the part is covered and ready to be pressed again', async () => {
    const { reveal } = honouring();
    const { rerender } = render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(covered({ reveal, resetKey: 'v2' }));
    await settle();
    expect(screen.queryByRole('img', { name: 'Couldn’t reveal' })).toBeNull();
    expect(screen.getByRole('status').textContent).toBe('');
    expect(toggle(`Reveal ${NAME}`).hasAttribute('aria-busy')).toBe(false);
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    expect(reveal).toHaveBeenCalledTimes(2);
  });

  it('aborts the signal of a read that failed when the next press makes another, so that nothing of the first is left running', async () => {
    const signals: AbortSignal[] = [];
    const reveal = vi.fn(async (signal: AbortSignal): Promise<string> => {
      signals.push(signal);
      if (signals.length === 1) {
        throw new Error('no');
      }

      return SENTINEL;
    });
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    expect(root().getAttribute('data-ov-state')).toBe('failed');
    await press(`Reveal ${NAME}`);
    expect(signals[0]?.aborted).toBe(true);
    expect(signals[1]?.aborted).toBe(false);
  });
});

describe('SensitiveValue failures', () => {
  it('says that it could not reveal, shows no value and no word of the failure, and lets the person try again', async () => {
    const reveal = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new Error(`denied ${SENTINEL}`))
      .mockResolvedValueOnce(SENTINEL);
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    expect(root().getAttribute('data-ov-state')).toBe('failed');
    expect(screen.getByRole('status').textContent).toBe('Couldn’t reveal');
    expect(screen.getByRole('img', { name: 'Couldn’t reveal' })).toBeTruthy();
    expect(occurrences(everything())).toBe(0);
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
    await press(`Reveal ${NAME}`);
    expect(reveal).toHaveBeenCalledTimes(2);
    expect(root().getAttribute('data-ov-state')).toBe('revealed');
    expect(screen.queryByRole('img', { name: 'Couldn’t reveal' })).toBeNull();
    expect(occurrences(everything())).toBe(1);
  });

  it('takes a call that throws at once for a failure, not for an error of the page', async () => {
    const reveal = vi.fn((): never => {
      throw new Error(`broken ${SENTINEL}`);
    });
    render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    expect(root().getAttribute('data-ov-state')).toBe('failed');
    expect(occurrences(everything())).toBe(0);
  });

  it('forgets a failure when the key changes', async () => {
    const reveal = vi.fn(async (): Promise<string> => {
      throw new Error('no');
    });
    const { rerender } = render(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    rerender(covered({ reveal, resetKey: 'v2' }));
    await settle();
    expect(root().getAttribute('data-ov-state')).toBe('covered');
  });
});

describe('SensitiveValue unavailable', () => {
  it('keeps Reveal where it is, focusable, with the reason as its description and its tip, a lock for its glyph, and does nothing when pressed', async () => {
    const reveal = vi.fn(async () => SENTINEL);
    render(covered({ reveal, unavailable: 'No access to Secret app-db' }));
    const button = toggle(`Reveal ${NAME}`);
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(button.getAttribute('data-ov-tip')).toBe('No access to Secret app-db');
    expect(button.querySelector('[data-ov-glyph="lock"]')).not.toBeNull();
    const describedBy = button.getAttribute('aria-describedby');
    expect(
      describedBy === null ? undefined : document.getElementById(describedBy)?.textContent,
    ).toBe('No access to Secret app-db');
    button.focus();
    expect(document.activeElement).toBe(button);
    await press(`Reveal ${NAME}`);
    expect(reveal).not.toHaveBeenCalled();
    expect(screen.getByRole('img', { name: `${NAME}, hidden` })).toBeTruthy();
  });

  it('says why even when there is nothing to call', () => {
    render(covered({ reveal: undefined, unavailable: 'No access to Secret app-db' }));
    expect(toggle(`Reveal ${NAME}`).getAttribute('aria-disabled')).toBe('true');
  });

  it('is available again when the reason goes', async () => {
    const reveal = vi.fn(async () => SENTINEL);
    const { rerender } = render(covered({ reveal, unavailable: 'No access' }));
    rerender(covered({ reveal }));
    await press(`Reveal ${NAME}`);
    expect(reveal).toHaveBeenCalledTimes(1);
  });
});

describe('SensitiveValue copy', () => {
  it('is offered while the value is shown and not before or after', async () => {
    render(covered());
    expect(screen.queryByRole('button', { name: `Copy ${NAME}` })).toBeNull();
    await press(`Reveal ${NAME}`);
    expect(toggle(`Copy ${NAME}`)).toBeTruthy();
    await press(`Hide ${NAME}`);
    expect(screen.queryByRole('button', { name: `Copy ${NAME}` })).toBeNull();
  });

  it('copies exactly the value, and says Copied only when the clipboard has taken it', async () => {
    const written = gate<void>();
    const writeText = vi.fn(async () => written.promise);
    clipboard(writeText);
    render(covered());
    await press(`Reveal ${NAME}`);
    fireEvent.click(toggle(`Copy ${NAME}`));
    await settle();
    expect(writeText).toHaveBeenCalledWith(SENTINEL);
    expect(screen.getByRole('status').textContent).toBe('');
    expect(toggle(`Copy ${NAME}`).querySelector('[data-ov-glyph="check"]')).toBeNull();
    await act(async () => {
      written.resolve();
      await Promise.resolve();
    });
    await settle();
    expect(screen.getByRole('status').textContent).toBe('Copied');
    expect(toggle(`Copy ${NAME}`).querySelector('[data-ov-glyph="check"]')).not.toBeNull();
    expect(occurrences(screen.getByRole('status').outerHTML)).toBe(0);
  });

  it('says that it could not copy when the clipboard refuses, and when there is no clipboard', async () => {
    clipboard(async () => {
      throw new Error('refused');
    });
    const { unmount } = render(covered());
    await press(`Reveal ${NAME}`);
    await press(`Copy ${NAME}`);
    expect(screen.getByRole('status').textContent).toBe('Couldn’t copy');
    expect(screen.queryByText('Copied')).toBeNull();
    unmount();
    clipboard(undefined);
    render(covered());
    await press(`Reveal ${NAME}`);
    await press(`Copy ${NAME}`);
    expect(screen.getByRole('status').textContent).toBe('Couldn’t copy');
  });

  it('says nothing when the value was covered before the clipboard answered', async () => {
    const written = gate<void>();
    clipboard(async () => written.promise);
    render(covered());
    await press(`Reveal ${NAME}`);
    fireEvent.click(toggle(`Copy ${NAME}`));
    await settle();
    await press(`Hide ${NAME}`);
    await act(async () => {
      written.resolve();
      await Promise.resolve();
    });
    await settle();
    expect(screen.getByRole('status').textContent).toBe('');
    expect(root().getAttribute('data-ov-state')).toBe('covered');
  });

  it('goes back to the copy glyph after a moment', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    clipboard(async () => undefined);
    render(covered());
    await press(`Reveal ${NAME}`);
    await press(`Copy ${NAME}`);
    expect(toggle(`Copy ${NAME}`).querySelector('[data-ov-glyph="check"]')).not.toBeNull();
    await act(async () => {
      vi.advanceTimersByTime(2500);
      await Promise.resolve();
    });
    expect(toggle(`Copy ${NAME}`).querySelector('[data-ov-glyph="copy"]')).not.toBeNull();
    expect(screen.getByRole('status').textContent).toBe('');
  });

  it('copies the bytes of a value that is not text as the base64 text it got, and says its size instead of showing it', async () => {
    const writeText = vi.fn(async () => undefined);
    clipboard(writeText);
    const encoded = btoa(String.fromCharCode(0xff, 0x00, 0xfe, 0x80));
    render(covered({ reveal: async () => encoded, encoding: 'base64' }));
    await press(`Reveal ${NAME}`);
    expect(screen.getByRole('textbox', { name: NAME }).textContent).toBe('binary · 4 B');
    expect(occurrences(everything())).toBe(0);
    await press(`Copy ${NAME}`);
    expect(writeText).toHaveBeenCalledWith(encoded);
  });

  it('shows and copies the text that base64 holds', async () => {
    const writeText = vi.fn(async () => undefined);
    clipboard(writeText);
    render(covered({ reveal: async () => btoa(SENTINEL), encoding: 'base64' }));
    await press(`Reveal ${NAME}`);
    expect(screen.getByRole('textbox', { name: NAME }).textContent).toBe(SENTINEL);
    expect(everything()).not.toContain(btoa(SENTINEL));
    await press(`Copy ${NAME}`);
    expect(writeText).toHaveBeenCalledWith(SENTINEL);
  });
});

/** A component that notes when a commit that it is in has reached its layout phase. */
function Layout({ onCommit }: { readonly onCommit: () => void }) {
  useLayoutEffect(() => {
    onCommit();
  });
  return null;
}

describe('SensitiveValue review: what the value was read for', () => {
  it('covers a value that is shown when the part is given another label, in the render that carries it: it was read for a name that is gone', async () => {
    const { rerender } = render(covered());
    await press(`Reveal ${NAME}`);
    expect(occurrences(everything())).toBe(1);
    rerender(covered({ label: 'API_TOKEN' }));
    await settle();
    expect(occurrences(everything())).toBe(0);
    expect(screen.getByRole('img', { name: 'API_TOKEN, hidden' })).toBeTruthy();
  });

  it('drops a read that was out when the label changed, and cancels it', async () => {
    const pending = gate<string>();
    const signals: AbortSignal[] = [];
    const reveal = async (signal: AbortSignal) => {
      signals.push(signal);
      return pending.promise;
    };

    const { rerender } = render(covered({ reveal }));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    rerender(covered({ reveal, label: 'API_TOKEN' }));
    await settle();
    await act(async () => {
      pending.resolve(SENTINEL);
      await Promise.resolve();
    });
    await settle();
    expect(signals[0]?.aborted).toBe(true);
    expect(occurrences(everything())).toBe(0);
    expect(screen.getByRole('img', { name: 'API_TOKEN, hidden' })).toBeTruthy();
  });
});

describe('SensitiveValue review: covered inside the commit', () => {
  it('has covered the value and cancelled its read by the end of the commit that carries a new key, before a passive effect has run: a press cannot land between the two and be lost', async () => {
    const signals: AbortSignal[] = [];
    const seen: boolean[] = [];
    const reveal = async (signal: AbortSignal) => {
      signals.push(signal);
      return new Promise<string>(() => undefined);
    };

    const tree = (resetKey: string) => (
      <>
        <SensitiveValue label={NAME} reveal={reveal} resetKey={resetKey} />
        <Layout
          onCommit={() => {
            seen.push(signals[0]?.aborted ?? false);
          }}
        />
      </>
    );
    const { rerender } = render(tree('v1'));
    fireEvent.click(toggle(`Reveal ${NAME}`));
    await settle();
    seen.length = 0;
    rerender(tree('v2'));
    expect(seen[0]).toBe(true);
  });

  it('blanks the field that held the value as soon as its page is hidden: a page that is not rendered again until the browser is idle does not keep the value in its tree meanwhile', async () => {
    const page = (shown: boolean) => (
      <Activity mode={shown ? 'visible' : 'hidden'}>{covered()}</Activity>
    );
    const { rerender } = render(page(true));
    await press(`Reveal ${NAME}`);
    const field = screen.getByRole('textbox', { name: NAME });
    expect(field.textContent).toBe(SENTINEL);
    rerender(page(false));
    await settle();
    expect(field.textContent).toBe('');
  });
});

describe('SensitiveValue review: the focus', () => {
  it('hands the focus to the toggle when a new key covers the value while the field has it: it does not fall to the page', async () => {
    const { rerender } = render(covered());
    await press(`Reveal ${NAME}`);
    const button = toggle(`Hide ${NAME}`);
    const field = screen.getByRole('textbox', { name: NAME });
    field.focus();
    expect(document.activeElement).toBe(field);
    rerender(covered({ resetKey: 'v2' }));
    await settle();
    expect(toggle(`Reveal ${NAME}`)).toBe(button);
    expect(document.activeElement).toBe(button);
  });

  it('hands it to the toggle when Copy has it, too', async () => {
    const { rerender } = render(covered());
    await press(`Reveal ${NAME}`);
    toggle(`Copy ${NAME}`).focus();
    rerender(covered({ resetKey: 'v2' }));
    await settle();
    expect(document.activeElement).toBe(toggle(`Reveal ${NAME}`));
  });

  it('leaves the focus where it is when the value is covered while something else has it', async () => {
    const { rerender } = render(
      <>
        <input aria-label="elsewhere" />
        {covered()}
      </>,
    );
    await press(`Reveal ${NAME}`);
    const other = screen.getByLabelText('elsewhere');
    other.focus();
    rerender(
      <>
        <input aria-label="elsewhere" />
        {covered({ resetKey: 'v2' })}
      </>,
    );
    await settle();
    expect(document.activeElement).toBe(other);
  });

  it('does not reach for the focus when the part leaves or its page is hidden: the toggle goes with it, and a tip must not open for it', async () => {
    const page = (shown: boolean) => (
      <Activity mode={shown ? 'visible' : 'hidden'}>{covered()}</Activity>
    );
    const { rerender, unmount } = render(page(true));
    await press(`Reveal ${NAME}`);
    screen.getByRole('textbox', { name: NAME }).focus();
    const focus = vi.spyOn(HTMLElement.prototype, 'focus');
    rerender(page(false));
    await settle();
    expect(focus).not.toHaveBeenCalled();
    rerender(page(true));
    await settle();
    await press(`Reveal ${NAME}`);
    screen.getByRole('textbox', { name: NAME }).focus();
    focus.mockClear();
    unmount();
    expect(focus).not.toHaveBeenCalled();
  });
});

describe('SensitiveValue review: a second copy', () => {
  it('says Copied again for a second copy and counts its moment from that copy: the live region changes, and the glyph stays for the whole moment', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    clipboard(async () => undefined);
    render(covered());
    await press(`Reveal ${NAME}`);
    const status = screen.getByRole('status');
    await press(`Copy ${NAME}`);
    expect(status.textContent).toBe('Copied');
    const records: MutationRecord[] = [];
    const changes = new MutationObserver((list) => {
      records.push(...list);
    });
    changes.observe(status, { childList: true, characterData: true, subtree: true });
    await act(async () => {
      vi.advanceTimersByTime(1500);
      await Promise.resolve();
    });
    await press(`Copy ${NAME}`);
    expect(records.length).toBeGreaterThan(0);
    expect(status.textContent.trim()).toBe('Copied');
    await act(async () => {
      vi.advanceTimersByTime(1000);
      await Promise.resolve();
    });
    expect(toggle(`Copy ${NAME}`).querySelector('[data-ov-glyph="check"]')).not.toBeNull();
    await act(async () => {
      vi.advanceTimersByTime(1500);
      await Promise.resolve();
    });
    expect(toggle(`Copy ${NAME}`).querySelector('[data-ov-glyph="copy"]')).not.toBeNull();
    expect(status.textContent).toBe('');
    changes.disconnect();
  });
});

describe('SensitiveValue review: gaps in what is pinned', () => {
  it('can still hide a value that is shown when the reason Reveal cannot run arrives: a value is never trapped on the screen', async () => {
    const { rerender } = render(covered());
    await press(`Reveal ${NAME}`);
    rerender(covered({ unavailable: 'No access' }));
    await settle();
    expect(toggle(`Hide ${NAME}`).getAttribute('aria-disabled')).toBeNull();
    await press(`Hide ${NAME}`);
    expect(occurrences(everything())).toBe(0);
    expect(toggle(`Reveal ${NAME}`).getAttribute('aria-disabled')).toBe('true');
  });

  it('says nothing when the value was covered by a new key before the clipboard answered', async () => {
    const written = gate<void>();
    clipboard(async () => written.promise);
    const { rerender } = render(covered());
    await press(`Reveal ${NAME}`);
    fireEvent.click(toggle(`Copy ${NAME}`));
    await settle();
    rerender(covered({ resetKey: 'v2' }));
    await settle();
    await act(async () => {
      written.resolve();
      await Promise.resolve();
    });
    await settle();
    expect(screen.getByRole('status').textContent).toBe('');
    expect(root().getAttribute('data-ov-state')).toBe('covered');
  });
});

describe('SensitiveValue props', () => {
  it('draws the code face on request, and the face of the page otherwise', () => {
    const { rerender } = render(covered());
    expect(root().hasAttribute('data-ov-mono')).toBe(false);
    rerender(covered({ mono: true }));
    expect(root().getAttribute('data-ov-mono')).toBe('true');
  });

  it('passes data attributes through but owns the name, the children and the styling', () => {
    const Loose = SensitiveValue as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label={NAME}
        resetKey="v1"
        data-testid="probe"
        data-ov-part="overridden"
        data-ov-sensitive="no"
        role="presentation"
        aria-label="Other"
        className="restyled"
        style={{ width: 1 }}
        tabIndex={0}
      >
        extra
      </Loose>,
    );
    const probe = screen.getByTestId('probe');
    expect(probe.getAttribute('data-ov-part')).toBe('sensitive-value');
    expect(probe.getAttribute('data-ov-sensitive')).toBe('');
    expect(probe.getAttribute('role')).toBeNull();
    expect(probe.getAttribute('class')).not.toContain('restyled');
    expect(probe.hasAttribute('style')).toBe(false);
    expect(probe.hasAttribute('tabindex')).toBe(false);
    expect(probe.textContent).not.toContain('extra');
  });

  it('is typed closed', () => {
    // @ts-expect-error the part needs the name that Reveal, Hide and Copy are built from
    const noLabel: SensitiveValueProps = { resetKey: 'a' };
    // @ts-expect-error a value is covered again by a key: the part needs one
    const noKey: SensitiveValueProps = { label: 'a' };
    // @ts-expect-error the encoding comes from a closed set
    const encoding: SensitiveValueProps = { label: 'a', resetKey: 'a', encoding: 'hex' };
    // @ts-expect-error a consumer cannot restyle a kit part
    const styled: SensitiveValueProps = { label: 'a', resetKey: 'a', className: 'x' };
    expect([noLabel, noKey, encoding, styled]).toHaveLength(4);
  });
});

describe('the SensitiveValue examples', () => {
  it('render, and axe finds no violation in any of them, covered or shown', async () => {
    clipboard(async () => undefined);
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(container.querySelectorAll('[data-ov-sensitive]').length, name).toBeGreaterThan(0);
      const options = {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      };
      const read = async () =>
        (await axe.run(container, options)).violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        );
      expect(await read(), `${name} covered`).toEqual([]);
      // The examples read after a moment, as a real read does: the moment is passed on a clock that is theirs for as long as it takes.
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
      const asked = screen
        .queryAllByRole('button', { name: /^Reveal / })
        .filter((button) => button.getAttribute('aria-disabled') !== 'true');
      for (const button of asked) {
        fireEvent.click(button);
      }

      await act(async () => {
        vi.advanceTimersByTime(1000);
        await Promise.resolve();
      });
      vi.useRealTimers();
      await settle();
      if (asked.length > 0 && name !== 'Failing') {
        expect(
          container.querySelectorAll('[data-ov-state="revealed"]').length,
          `${name} reads`,
        ).toBe(asked.length);
      }

      expect(await read(), `${name} shown`).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'SensitiveValue.module.css'), 'utf8');

describe('the SensitiveValue stylesheet', () => {
  it('writes only into the component layer', () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
  });

  it('never draws text from an attribute, so that no copy of a value is made of one', () => {
    expect(css).not.toMatch(/attr\(/u);
    expect(css).not.toMatch(/content:\s*(?!'')/u);
  });

  it('bounds a long value and lets it scroll, and wraps what it holds, so that nothing in a row is pushed out of it', () => {
    expect(declarationsOf(css, '.value')).toMatchObject({
      'overflow-y': 'auto',
      'white-space': 'pre-wrap',
      'overflow-wrap': 'anywhere',
      'min-inline-size': '0',
    });
    expect(declarationsOf(css, '.value')['max-block-size']).toBeDefined();
  });
});

it('draws a value that cannot be revealed as dots alone, named by why it is hidden', () => {
  render(<HiddenValue label="Hidden: may be secret" />);
  const dots = screen.getByRole('img', { name: 'Hidden: may be secret' });
  expect(dots.textContent).toBe('••••••••');
  expect(screen.queryByRole('button')).toBeNull();
});
