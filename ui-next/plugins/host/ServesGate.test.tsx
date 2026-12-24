import { render, screen } from '@testing-library/react';
import { Component, lazy, Suspense, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import { ServesGate } from './ServesGate';

const chunk = vi.hoisted(() => ({ loads: 0 }));
vi.mock('./ServesFollowers', () => {
  chunk.loads++;
  throw new Error('chunk lost');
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
const asking = (asks: boolean) => ({ subscribeSlots: () => () => undefined, asks: () => asks, loads: () => 0, servedUnloaded: unloaded }) as unknown as ExtensionAuthority;

describe('the followers of what placements ask of catalogs', () => {
  it('are loaded only when something asks, and take nothing with them when they fail', async () => {
    const quiet = render(<ServesGate authority={asking(false)} />);
    expect(chunk.loads).toBe(0);
    quiet.unmount();

    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    render(<>
      <ServesGate authority={asking(true)} />
      <Failed><Suspense fallback={null}><Probe authority={asking(true)} /></Suspense></Failed>
      <p>the window</p>
    </>);
    expect(await screen.findByText('the chunk failed')).toBeTruthy();
    expect(screen.getByText('the window')).toBeTruthy();
    // What waits for them is told that they will not come.
    expect(unloaded).toHaveBeenCalled();
    vi.restoreAllMocks();
  });
});
