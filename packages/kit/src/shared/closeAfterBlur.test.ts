import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { closeAfterBlur } from './closeAfterBlur';

function part() {
  let focused = false;
  let open = true;
  const close = vi.fn(() => {
    open = false;
  });
  return {
    close,
    focus: (on: boolean) => {
      focused = on; 
    },
    gone: () => {
      open = false; 
    },
    blurred: () => {
      closeAfterBlur({ holdsFocus: () => focused, isOpen: () => open, close }); 
    },
  };
}

describe('closing after a blur', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('closes nothing in the blur itself, nor in its microtasks, and closes one task later', async () => {
    const { close, blurred } = part();
    blurred();
    await Promise.resolve();
    expect(close).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(close).toHaveBeenCalledOnce();
  });

  it('stays open when the focus is back by then', () => {
    const { close, focus, blurred } = part();
    blurred();
    focus(true);
    vi.runAllTimers();
    expect(close).not.toHaveBeenCalled();
  });

  it('closes when the window lost the focus, though its element stays the active one', () => {
    const { close, focus, blurred } = part();
    focus(true);
    blurred();
    vi.runAllTimers();
    expect(close).toHaveBeenCalledOnce();
  });

  it('closes a part once, and not one that is gone', () => {
    const twice = part();
    twice.blurred();
    twice.blurred();
    const gone = part();
    gone.blurred();
    gone.gone();
    vi.runAllTimers();
    expect(twice.close).toHaveBeenCalledOnce();
    expect(gone.close).not.toHaveBeenCalled();
  });
});
