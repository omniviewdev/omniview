import { act, render, screen, waitFor } from '@testing-library/react';
import { Component, lazy, Suspense, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { ExtensionAuthority } from './extensionAuthority';
import { ServesGate } from './ServesGate';
import { labelOf } from './slotLabels';

const chunk = vi.hoisted(() => ({ loads: 0, lost: true, drawn: 0 }));
vi.mock('./ServesFollowers', () => {
  chunk.loads++;
  if (chunk.lost) {
    throw new Error('chunk lost');
  }

  return {
    default: () => {
      chunk.drawn++;
      return null;
    },
  };
});

// A second reader of the same chunk, asked after the gate's and behind a boundary: when it has failed, so has the gate's.
// The import is dynamic because the failure of loading it is what is under test.
const Probe = lazy(async () => import('./ServesFollowers'));
class Failed extends Component<{ readonly children: ReactElement }, { readonly failed: boolean }> {
  static getDerivedStateFromError() {
    return { failed: true };
  }

  override state = { failed: false };
  override render(): ReactElement {
    return this.state.failed ? <p>the chunk failed</p> : this.props.children;
  }
}

const unloaded = vi.fn();
const asking = (asks: boolean) =>
  ({
    subscribeSlots: () => () => undefined,
    asks: () => asks,
    loads: () => 0,
    servedUnloaded: unloaded,
  }) as unknown as ExtensionAuthority;

describe('the followers of what placements ask of catalogs', () => {
  it('are loaded only when something asks, and take nothing with them when they fail', async () => {
    const quiet = render(<ServesGate authority={asking(false)} />);
    expect(chunk.loads).toBe(0);
    quiet.unmount();

    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(
      <>
        <ServesGate authority={asking(true)} />
        <Failed>
          <Suspense fallback={null}>
            <Probe authority={asking(true)} />
          </Suspense>
        </Failed>
        <p>the window</p>
      </>,
    );
    expect(await screen.findByText('the chunk failed')).toBeTruthy();
    expect(screen.getByText('the window')).toBeTruthy();
    // What waits for them is told that they will not come.
    expect(unloaded).toHaveBeenCalled();
    vi.restoreAllMocks();
  });

  it('that did not load leave what was asked unread, and are loaded again on Retry', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const authority = new ExtensionAuthority();
    const item = {
      id: 'pulse',
      label: 'Pulse',
      kind: 'item',
      protocol: 'host/status-item@1',
      requests: [],
    };
    await authority.replaceSources([
      {
        id: 'peer',
        generation: 'one',
        ordinaryReady: true,
        manifest: JSON.stringify({
          schemaVersion: 2,
          id: 'peer',
          points: [],
          offers: [item],
          bindings: [
            {
              offer: 'pulse',
              target: 'host/status-bar',
              when: [{ serves: [{ provider: 'acme', type: 'acme:cogs/*' }] }],
            },
          ],
        }),
      },
    ]);
    authority.setPlacement(
      {},
      {
        point: 'host/status-bar',
        owner: 'host',
        placement: 'status-bar',
        ready: true,
        visible: true,
        visit: {},
        subject: 'host',
        context: { plugin: 'owner', connection: 'c1' },
      },
    );
    const said = () =>
      labelOf('host/status-bar', {
        live: new Map(authority.slots().map((slot) => [slot.point, slot])),
        catalogue: authority.catalogue(),
        name: (plugin) => plugin,
        connection: (_plugin, connection) => connection,
      }).fill;
    render(<ServesGate authority={authority} />);
    await waitFor(() => {
      expect(said()).toBe("Couldn't read what c1 serves.");
    });
    chunk.lost = false;
    act(() => {
      authority.retryServed();
    });
    await waitFor(() => {
      expect(chunk.drawn).toBeGreaterThan(0);
    });
    expect(said()).toBe('Waiting to hear what c1 serves');
    authority.dispose();
    vi.restoreAllMocks();
  });
});
