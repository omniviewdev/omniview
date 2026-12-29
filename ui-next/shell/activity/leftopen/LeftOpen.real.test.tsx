// The store of what was left open over the window's REAL action store and runner, and the answers of the host's own `List` (printed by `leftopen.Store`). Only the transport to the host is replaced.
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { Listing } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/leftopen/models';
import { createActionRunner } from '../../../plugins/host/actions/run';
import { createActionStore } from '../../../plugins/host/actions/store';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { listedOf } from '../../../plugins/host/leftopen/host';
import { createLeftOpen } from '../../../plugins/host/leftopen/model';

const native = vi.hoisted(() => ({
  startResourceAction: vi.fn(),
  watchHostActionReadiness: vi.fn(),
  withHostActionConnectionReady: vi.fn(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));

const OPEN =
  '{"revision":2,"dropped":0,"saved":true,"damaged":false,"entries":[{"id":"run1","state":"open","since":"2026-01-01T00:00:01Z","at":"2026-01-01T00:00:01Z","who":{"kind":"person"},"plugin":"acme","connection":{"id":"prod","name":"prod-eu"},"action":{"id":"suspend","label":"Suspend"},"reverse":{"id":"resume","label":"Resume"},"object":{"type":"task","scope":[],"name":"nightly"},"runId":"run1","target":{"reference":{"address":{"provider":"p","authority":"a","type":"task","scope":[],"id":"nightly"},"incarnation":"first"},"route":{"connection":"prod"}}}]}';

const resume = (provider = false): ActionDescriptor => ({
  id: 'resume',
  label: 'Resume',
  description: '',
  icon: '',
  scope: 'instance',
  streaming: false,
  effect: 'write',
  availability: {
    representation: 'native',
    reason: 'Not suspended.',
    when: [{ field: ['suspend'], op: 'equals', value: { kind: 'bool', value: true } }],
    ...(provider ? { provider: { operations: ['update'] } } : {}),
  },
});

const nothing = (): void => undefined;

beforeEach(() => {
  vi.resetAllMocks();
  native.startResourceAction.mockResolvedValue({ id: 'tracked' });
  native.watchHostActionReadiness.mockReturnValue(nothing);
  native.withHostActionConnectionReady.mockImplementation(
    async (_plugin: string, _route: unknown, run: () => unknown, before?: () => Promise<void>) => {
      await before?.();
      return run();
    },
  );
});

function window_(descriptor = resume(), askAccess?: Parameters<typeof createActionStore>[3]) {
  let text = OPEN;
  let changed = nothing;
  const store = createActionStore(async () => [descriptor], undefined, undefined, askAccess);
  const listeners = new Set<() => void>();
  const actions = {
    store,
    runner: createActionRunner(store),
    connectionReady: () => true,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const fail = vi.fn();
  const leftOpen = createLeftOpen({
    api: {
      list: async () => listedOf(Listing.createFrom(text)),
      dismiss: async () => undefined,
      subscribe: (listener) => {
        changed = listener;
        return nothing;
      },
    },
    actions,
    fail,
  });
  const stop = leftOpen.subscribe(nothing);
  return {
    leftOpen,
    actions,
    stop,
    /** The host says that the list changed, and what it is now. */
    change: (next: string) => {
      text = next;
      changed();
    },
    row: () => leftOpen.getSnapshot()[0],
  };
}

const offered = async (made: ReturnType<typeof window_>) =>
  vi.waitFor(() => {
    expect(made.row()?.run).toBeTypeOf('function');
  });

describe('the opposite, over the real action store and runner', () => {
  it('is offered for a row the host says is open, and is sent', async () => {
    const made = window_();
    await offered(made);
    expect(made.row().offReason).toBeUndefined();
    made.row().run?.();
    await vi.waitFor(() => {
      expect(native.startResourceAction).toHaveBeenCalledOnce();
    });
  });

  it('is not withdrawn by a read of the list while it is under way, nor when its own row has gone', async () => {
    const made = window_();
    await offered(made);
    const sent = Promise.withResolvers<{ id: string }>();
    native.startResourceAction.mockReturnValue(sent.promise);
    made.row().run?.();
    await vi.waitFor(() => {
      expect(native.startResourceAction).toHaveBeenCalledOnce();
    });
    const signal = () =>
      native.startResourceAction.mock.calls[0].find(
        (one: unknown): one is AbortSignal => one instanceof AbortSignal,
      );
    made.change(OPEN);
    made.change(OPEN.replace(/"entries":\[.*\]\}$/, '"entries":[]}'));
    await vi.waitFor(() => {
      expect(made.leftOpen.getSnapshot()).toEqual([]);
    });
    sent.resolve({ id: 'tracked' });
    await vi.waitFor(() => {
      expect(made.actions.runner.busy()).toBe(false);
    });
    expect(signal()?.aborted ?? false).toBe(false);
    expect(made.actions.runner.getSnapshot()?.kind).not.toBe('failure');
  });

  it('asks the rights of the provider only for a row that is looked at', async () => {
    const askAccess = vi.fn(async () => [
      { action: 'resume', state: 'denied' as const, reason: 'No patch.' },
    ]);
    const made = window_(resume(true), askAccess);
    await offered(made);
    expect(askAccess).not.toHaveBeenCalled();
    const leave = made.leftOpen.look('run1');
    await vi.waitFor(() => {
      expect(made.row().offReason).toContain('No patch.');
    });
    expect(askAccess).toHaveBeenCalledOnce();
    leave();
  });

  it('drops the choice of the filter with its last row', async () => {
    const made = window_();
    await offered(made);
    made.leftOpen.choose(true);
    made.change(OPEN.replace(/"entries":\[.*\]\}$/, '"entries":[]}'));
    await vi.waitFor(() => {
      expect(made.leftOpen.getSnapshot()).toEqual([]);
    });
    expect(made.leftOpen.isChosen()).toBe(false);
  });

  it('asks the rights of 28 rows four at a time, as the host answers them, and asks an unknown one again', async () => {
    let out = 0;
    let most = 0;
    let first = true;
    // The host lets one window have four of these questions out, and answers a fifth `unknown` without asking the plugin.
    const askAccess = vi.fn(async () => {
      out++;
      most = Math.max(most, out);
      const refused = out > 4 || first;
      first = false;
      await new Promise((resolve) => setTimeout(resolve, 5));
      out--;
      return [{ action: 'resume', state: refused ? ('unknown' as const) : ('allowed' as const) }];
    });
    const made = window_(resume(true), askAccess);
    const listing = JSON.parse(OPEN) as {
      entries: Array<
        Record<string, unknown> & {
          object: unknown;
          target: { reference: { address: Record<string, unknown> } };
        }
      >;
    };
    const [one] = listing.entries;
    listing.entries = Array.from({ length: 28 }, (_, at) => ({
      ...one,
      id: `run${String(at)}`,
      target: {
        ...one.target,
        reference: {
          ...one.target.reference,
          address: { ...one.target.reference.address, id: `n${String(at)}` },
        },
      },
    }));
    const rows = () => made.leftOpen.getSnapshot();
    // Looked at before any catalog came, as a table that draws its first rows.
    made.change(JSON.stringify(listing));
    await vi.waitFor(() => {
      expect(rows()).toHaveLength(28);
    });
    for (const row of rows()) {
      made.leftOpen.look(row.entry.id);
    }

    await vi.waitFor(
      () => {
        expect(rows().every((row) => row.run !== undefined && row.offReason === undefined)).toBe(
          true,
        );
      },
      { timeout: 4000 },
    );
    expect(most).toBeLessThanOrEqual(4);
    expect(askAccess).toHaveBeenCalledTimes(29);
  });
});
