import { ExternalURLRefusedError } from '@omniviewdev/runtime/api';
import { describe, expect, it, vi } from 'vitest';
import { createExternalOpener, OPEN_TIMEOUT_MS } from './externalOpener';

// The host's opener is a fake here. What it refuses is tested where it is (`backend/pkg/opener`).

function setup(
  over: {
    readonly acting?: boolean | undefined;
    readonly focused?: boolean;
    readonly open?: (address: string) => Promise<void>;
    readonly lastPress?: () => number;
  } = {},
) {
  const open = vi.fn(over.open ?? (async () => undefined));
  // Each call is of a press of its own, unless a test says otherwise.
  let presses = 0;
  const lastPress =
    over.lastPress ??
    (() => {
      presses += 1;
      return presses;
    });
  const external = createExternalOpener({
    open,
    lastPress,
    userActivation: () => ('acting' in over ? over.acting : true),
    focused: () => over.focused ?? true,
  });
  return { open, external };
}

describe('an address a page opens', () => {
  it('goes to the host as it is', async () => {
    const { open, external } = setup();
    expect(await external('https://example.com/a?b=1')).toEqual({ ok: true });
    expect(open).toHaveBeenCalledExactlyOnceWith('https://example.com/a?b=1');
  });

  it.each(['scheme', 'userinfo', 'own-server', 'malformed', 'too-long'])(
    "says the host's own refusal: %s",
    async (reason) => {
      const { external } = setup({
        open: async () => Promise.reject(new ExternalURLRefusedError(reason)),
      });
      expect(await external('javascript:alert(1)')).toEqual({ ok: false, reason });
    },
  );

  it('says that the browser did not start, and the next press is taken', async () => {
    const { open, external } = setup();
    open.mockRejectedValueOnce(new Error('no browser'));
    expect(await external('https://example.com/')).toEqual({ ok: false, reason: 'failed' });
    expect(await external('https://example.com/')).toEqual({ ok: true });
  });

  it.each([
    ['no press is under way', { acting: false }, 'no-press'],
    ['the engine cannot tell a press', { acting: undefined }, 'no-press'],
    ['the window is not in front', { focused: false }, 'not-in-front'],
  ] as const)('is not asked for when %s', async (_, over, reason) => {
    const { open, external } = setup(over);
    expect(await external('https://example.com/')).toEqual({ ok: false, reason });
    expect(open).not.toHaveBeenCalled();
  });

  it('is one at a time: 100 presses open one', async () => {
    let finish: () => void = () => undefined;
    const { open, external } = setup({
      open: async () =>
        new Promise<void>((settle) => {
          finish = settle;
        }),
    });
    const answers = Array.from({ length: 100 }, async () => external('https://example.com/'));
    finish();
    const said = await Promise.all(answers);
    expect(open).toHaveBeenCalledTimes(1);
    expect(said.filter(({ ok }) => ok)).toHaveLength(1);
    expect(said.slice(1)).toEqual(
      Array.from({ length: 99 }, () => ({ ok: false, reason: 'busy' })),
    );
  });

  it('gives up on a host that does not answer, and takes the next press', async () => {
    vi.useFakeTimers();
    try {
      const { open, external } = setup();
      open.mockImplementationOnce(async () => new Promise(() => undefined));
      const first = external('https://example.com/');
      await vi.advanceTimersByTimeAsync(OPEN_TIMEOUT_MS - 1);
      expect(await external('https://example.com/')).toEqual({ ok: false, reason: 'busy' });
      await vi.advanceTimersByTimeAsync(1);
      expect(await first).toEqual({ ok: false, reason: 'timeout' });
      expect(await external('https://example.com/')).toEqual({ ok: true });
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('is one for each press: 100 calls after one press open one, and the next press opens the next', async () => {
    let press = 1;
    const { open, external } = setup({ lastPress: () => press });
    const said = [];
    for (let call = 0; call < 100; call += 1) {
      said.push(await external('https://example.com/'));
    }

    expect(open).toHaveBeenCalledTimes(1);
    expect(said.at(-1)).toEqual({ ok: false, reason: 'no-press' });
    press = 2;
    expect(await external('https://example.com/')).toEqual({ ok: true });
  });

  it('leaves the press for another try where the host refused', async () => {
    const { open, external } = setup({ lastPress: () => 1 });
    open.mockRejectedValueOnce(new ExternalURLRefusedError('malformed'));
    expect(await external('https://example.com/;')).toEqual({ ok: false, reason: 'malformed' });
    expect(await external('https://example.com/')).toEqual({ ok: true });
  });
});
