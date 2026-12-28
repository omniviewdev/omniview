import { act, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import { SlotOverlayGate } from './SlotOverlayGate';
import { createSlotSwitch } from './slotSwitch';

const chunk = vi.hoisted(() => ({ lost: true, loads: 0 }));
vi.mock('./SlotOverlay', () => {
  chunk.loads++;
  if (chunk.lost) {
    throw new Error('chunk lost');
  }

  return { SlotOverlay: () => <p>the overlay</p> };
});

describe('the slot overlay that cannot be loaded', () => {
  it('is said, turned off, and tried again at the next press', async () => {
    const slots = createSlotSwitch();
    const said = vi.fn();
    render(
      <SlotOverlayGate
        slots={slots}
        authority={{} as ExtensionAuthority}
        name={(plugin) => plugin}
        connection={(plugin) => plugin}
        onUnloaded={said}
      />,
    );
    act(() => {
      slots.set(true);
    });
    await waitFor(() => {
      expect(said).toHaveBeenCalledOnce();
    });
    expect(slots.getSnapshot()).toBe(false);
    chunk.lost = false;
    act(() => {
      slots.set(true);
    });
    expect(await screen.findByText('the overlay')).toBeTruthy();
    expect(said).toHaveBeenCalledOnce();
  });
});
