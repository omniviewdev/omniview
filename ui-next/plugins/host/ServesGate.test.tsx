import { act, render, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import { ServesGate } from './ServesGate';

const chunk = vi.hoisted(() => ({ loads: 0 }));
vi.mock('./ServesFollowers', () => {
  chunk.loads++;
  throw new Error('chunk lost');
});

const asking = (needs: string) => ({ subscribeSlots: () => () => undefined, servedNeeds: () => needs }) as unknown as ExtensionAuthority;
const window_ = (needs: string) => render(<><ServesGate authority={asking(needs)} /><p>the window</p></>);

describe('the followers of what placements ask of catalogs', () => {
  it('are loaded only when something asks, and take nothing with them when they fail', async () => {
    const quiet = window_('');
    expect(chunk.loads).toBe(0);
    quiet.unmount();

    const shown = window_(JSON.stringify(['owner', 'c1']));
    await waitFor(() => {
      expect(chunk.loads).toBe(1);
    });
    await act(async () => undefined);
    expect(shown.getByText('the window')).toBeTruthy();
  });
});
