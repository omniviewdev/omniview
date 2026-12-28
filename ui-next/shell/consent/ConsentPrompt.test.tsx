import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../palette/testing';
import { ConsentPrompt, MODAL_RETRY_MS, type ConsentPromptProps } from './ConsentPrompt';
import { ConsentSheet } from './ConsentSheet';
import type { ConsentChoice, ConsentHost } from './consentHost';
import { INTERACTIVE_MS, RECHECK_MS, type ConsentRecord, type Sends } from './consentRules';
import { createInteractiveGate } from './windowInteractive';

// The sheet over a host in memory and fake timers: when it comes, when it stays away, and what its choices are.

const NOW = Date.UTC(2026, 11, 20, 12, 0, 0);

const fresh: ConsentRecord = {
  level: 'local',
  locked: false,
  promptAllowed: true,
  answeredVersion: 0,
  currentVersion: 1,
  changed: '',
  promptedAt: 0,
  promptCount: 0,
};

type Fake = {
  readonly host: ConsentHost;
  readonly answers: ConsentChoice[];
  readonly dismissals: { count: number };
  readonly reads: { count: number };
};

function fakeHost(
  record: ConsentRecord | undefined,
  answer?: ConsentHost['answer'],
  sends: Sends = { telemetry: true, reports: true },
): Fake {
  const answers: ConsentChoice[] = [];
  const dismissals = { count: 0 };
  const reads = { count: 0 };
  return {
    answers,
    dismissals,
    reads,
    host: {
      read: async () => {
        reads.count += 1;
        return record;
      },
      sends: async () => sends,
      answer:
        answer ??
        (async (level) => {
          answers.push(level);
        }),
      dismiss: async () => {
        dismissals.count += 1;
      },
    },
  };
}

beforeAll(installDialog);
beforeEach(() => {
  vi.useFakeTimers({ now: NOW });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});
afterAll(() => {
  document.body.replaceChildren();
});

const clock = () => Date.now();
const sheet = () =>
  screen.queryByRole('dialog', { name: 'Help make Omniview faster', hidden: true });

async function advance(ms: number): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
  // The sheet is a chunk of its own, asked for when it is due and drawn once it is here.
  await act(async () => {
    await vi.dynamicImportSettled();
  });
}

function mount(
  fake: Fake,
  extra: {
    interactive?: boolean;
    modalOpen?: () => boolean;
    loadSheet?: ConsentPromptProps['loadSheet'];
  } = {},
) {
  const element = (interactive: boolean) => (
    <ConsentPrompt
      interactive={interactive}
      host={fake.host}
      modalOpen={extra.modalOpen ?? (() => false)}
      now={clock}
      loadSheet={extra.loadSheet}
    />
  );
  const view = render(element(extra.interactive ?? true));
  return {
    ...view,
    setInteractive: (value: boolean) => {
      view.rerender(element(value));
    },
  };
}

describe('when the sheet shows', () => {
  it('waits 10 seconds of an interactive window', async () => {
    const fake = fakeHost(fresh);
    const view = mount(fake, { interactive: false });
    await advance(INTERACTIVE_MS * 3);
    expect(sheet()).toBeNull();
    expect(fake.reads.count).toBe(0);

    view.setInteractive(true);
    await advance(INTERACTIVE_MS - 1);
    expect(sheet()).toBeNull();
    await advance(1);
    expect(sheet()).not.toBeNull();
  });

  it('keeps waiting while another modal is open, and shows when it closes', async () => {
    let open = true;
    mount(fakeHost(fresh), { modalOpen: () => open });
    await advance(INTERACTIVE_MS + MODAL_RETRY_MS * 3);
    expect(sheet()).toBeNull();

    open = false;
    await advance(MODAL_RETRY_MS);
    expect(sheet()).not.toBeNull();
  });

  it.each([
    ['off', { level: 'off' }],
    ['a locked level', { level: 'crash', locked: true }],
    ['a policy that turns it off', { promptAllowed: false }],
    ['an answer at this version', { answeredVersion: 1, level: 'all' }],
    ['a local answer to an older version', { answeredVersion: 1, currentVersion: 2 }],
  ])('stays away for %s', async (_name, over) => {
    mount(fakeHost({ ...fresh, ...over }));
    await advance(INTERACTIVE_MS * 5);
    expect(sheet()).toBeNull();
  });

  it('stays away when the host cannot say', async () => {
    mount(fakeHost(undefined));
    await advance(INTERACTIVE_MS * 5);
    expect(sheet()).toBeNull();
  });

  it('comes back after Not now only once 14 days passed, and not a third time', async () => {
    const early = fakeHost({ ...fresh, promptCount: 1, promptedAt: NOW - RECHECK_MS + 60_000 });
    mount(early);
    await advance(INTERACTIVE_MS);
    expect(sheet()).toBeNull();
    cleanup();

    mount(fakeHost({ ...fresh, promptCount: 1, promptedAt: NOW - RECHECK_MS }));
    await advance(INTERACTIVE_MS);
    expect(sheet()).not.toBeNull();
    cleanup();

    mount(fakeHost({ ...fresh, promptCount: 2, promptedAt: NOW - 3 * RECHECK_MS }));
    await advance(INTERACTIVE_MS);
    expect(sheet()).toBeNull();
  });

  it('asks a person above local again when the catalogue changed, and says what changed', async () => {
    mount(
      fakeHost({
        ...fresh,
        level: 'error',
        answeredVersion: 1,
        currentVersion: 2,
        changed: 'Startup timings are now shared at the performance level.',
      }),
    );
    await advance(INTERACTIVE_MS);
    const dialog = sheet();
    expect(dialog).not.toBeNull();
    expect(
      within(dialog!).getByText('Startup timings are now shared at the performance level.'),
    ).toBeTruthy();
  });

  it('waits for a modal that was opened while its chunk was loading', async () => {
    let arrive!: () => void;
    const chunk = new Promise<void>((resolve) => {
      arrive = resolve;
    });
    let open = false;
    mount(fakeHost(fresh), {
      modalOpen: () => open,
      loadSheet: async () => {
        await chunk;
        return ConsentSheet;
      },
    });
    await advance(INTERACTIVE_MS);

    open = true;
    await act(async () => {
      arrive();
    });
    expect(sheet()).toBeNull();

    open = false;
    await advance(MODAL_RETRY_MS);
    expect(sheet()).not.toBeNull();
  });

  it('does not say what changed on the first run', async () => {
    mount(fakeHost({ ...fresh, changed: 'ignored' }));
    await advance(INTERACTIVE_MS);
    expect(screen.queryByText('ignored')).toBeNull();
  });
});

describe('what a build cannot send', () => {
  it('is not asked about: the sheet stays away where nothing can be sent', async () => {
    mount(fakeHost(fresh, undefined, { telemetry: false, reports: false }));
    await advance(INTERACTIVE_MS * 3);
    expect(sheet()).toBeNull();
  });

  it.each([
    [
      'usage data only',
      { telemetry: true, reports: false },
      ['Keep it on this computer', 'Share errors', 'Share errors and performance data'],
    ],
    [
      'crash reports only',
      { telemetry: false, reports: true },
      ['Keep it on this computer', 'Share crash reports'],
    ],
  ])('is not a choice: a build that sends %s offers that', async (_name, sends, titles) => {
    mount(fakeHost(fresh, undefined, sends));
    await advance(INTERACTIVE_MS);
    const radios = screen.getAllByRole('radio', { hidden: true });
    expect(radios).toHaveLength(titles.length);
    titles.forEach((title, index) => {
      expect(radios[index]?.textContent?.startsWith(title)).toBe(true);
    });
  });
});

describe('the choices', () => {
  it('are four of equal weight, and only the level in effect is chosen', async () => {
    for (const [level, chosen] of [
      ['local', 'Keep it on this computer'],
      ['error', 'Share crash reports and errors'],
      ['all', 'Share crash reports, errors and performance data'],
    ] as const) {
      mount(fakeHost({ ...fresh, level }));
      await advance(INTERACTIVE_MS);
      const radios = screen.getAllByRole('radio', { hidden: true });
      expect(radios).toHaveLength(4);
      expect(
        radios
          .filter((radio) => radio.getAttribute('aria-checked') === 'true')
          .map((radio) => radio.textContent),
      ).toEqual([expect.stringContaining(chosen)]);
      cleanup();
    }
  });

  it('save the chosen level and close', async () => {
    const fake = fakeHost(fresh);
    mount(fake);
    await advance(INTERACTIVE_MS);
    fireEvent.click(
      screen.getByRole('radio', { name: /Share crash reports and errors/, hidden: true }),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    await advance(0);
    expect(fake.answers).toEqual(['error']);
    expect(sheet()).toBeNull();
  });

  it('keep the sheet open and say so when saving fails', async () => {
    const fake = fakeHost(fresh, async () => {
      throw new Error('no');
    });
    mount(fake);
    await advance(INTERACTIVE_MS);
    fireEvent.click(screen.getByRole('button', { name: 'Save', hidden: true }));
    await advance(0);
    expect(sheet()).not.toBeNull();
    expect(screen.getByText('Couldn’t save your choice. Try again.')).toBeTruthy();
  });

  it('record Not now and close', async () => {
    const fake = fakeHost(fresh);
    mount(fake);
    await advance(INTERACTIVE_MS);
    expect(screen.getByRole('button', { name: 'Not now', hidden: true })).toHaveFocus();
    fireEvent.click(screen.getByRole('button', { name: 'Not now', hidden: true }));
    await advance(0);
    expect(fake.dismissals.count).toBe(1);
    expect(fake.answers).toEqual([]);
    expect(sheet()).toBeNull();
  });
});

describe('the interactive gate', () => {
  it('tells its listeners once', () => {
    const gate = createInteractiveGate();
    const heard = vi.fn();
    gate.subscribe(heard);
    gate.settle();
    gate.settle();
    expect(heard).toHaveBeenCalledTimes(1);
    expect(gate.get()).toBe(true);
  });
});

describe('Escape', () => {
  it('is Not now', async () => {
    const fake = fakeHost(fresh);
    mount(fake);
    await advance(INTERACTIVE_MS);
    fireEvent(sheet()!, new Event('cancel', { bubbles: true, cancelable: true }));
    await advance(0);
    expect(fake.dismissals.count).toBe(1);
    expect(sheet()).toBeNull();
  });
});
