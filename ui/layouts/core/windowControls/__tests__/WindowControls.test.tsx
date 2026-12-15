import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { WindowControls } from '../WindowControls';

const native = vi.hoisted(() => ({
  isMaximised: vi.fn(async () => false),
  minimise: vi.fn(async () => undefined),
  toggleMaximise: vi.fn(async () => undefined),
  close: vi.fn(async () => undefined),
}));

vi.mock('@omniviewdev/runtime/runtime', () => ({
  Window: {
    IsMaximised: native.isMaximised,
    Minimise: native.minimise,
    ToggleMaximise: native.toggleMaximise,
    Close: native.close,
  },
}));

// The bridge WebView2 gives the app's window on Windows; a browser has none.
const webView2 = { chrome: { webview: { postMessage: () => undefined } } };

afterEach(() => {
  cleanup();
  Reflect.deleteProperty(window, 'chrome');
  vi.useRealTimers();
  native.isMaximised.mockReset().mockResolvedValue(false);
  native.minimise.mockClear();
  native.toggleMaximise.mockClear();
  native.close.mockClear();
});

describe('WindowControls', () => {
  it('draws nothing in a browser, which has no window of its own', () => {
    render(<WindowControls />);

    expect(screen.queryByRole('group', { name: 'Window controls' })).not.toBeInTheDocument();
    expect(native.isMaximised).not.toHaveBeenCalled();
  });

  it('minimises, maximises and closes the app window on Windows', async () => {
    Object.assign(window, webView2);
    render(<WindowControls />);
    const controls = screen.getByRole('group', { name: 'Window controls' });
    await act(async () => undefined);

    expect(within(controls).getAllByRole('button').map((button) => button.getAttribute('aria-label'))).toEqual(['Minimize', 'Maximize', 'Close']);
    fireEvent.click(within(controls).getByRole('button', { name: 'Minimize' }));
    expect(native.minimise).toHaveBeenCalledOnce();
    fireEvent.click(within(controls).getByRole('button', { name: 'Maximize' }));
    expect(native.toggleMaximise).toHaveBeenCalledOnce();
    fireEvent.click(within(controls).getByRole('button', { name: 'Close' }));
    expect(native.close).toHaveBeenCalledOnce();
  });

  it('offers Restore while the window is maximised, and Maximize again once a resize restores it', async () => {
    vi.useFakeTimers();
    Object.assign(window, webView2);
    native.isMaximised.mockResolvedValue(true);
    render(<WindowControls />);
    await act(async () => undefined);
    expect(screen.getByRole('button', { name: 'Restore' })).toBeInTheDocument();

    native.isMaximised.mockResolvedValue(false);
    await act(async () => {
      window.dispatchEvent(new Event('resize'));
      await vi.advanceTimersByTimeAsync(100);
    });

    expect(screen.getByRole('button', { name: 'Maximize' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Restore' })).not.toBeInTheDocument();
  });
});
