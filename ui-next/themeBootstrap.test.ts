import { WindowClient } from '@omniviewdev/runtime/api';
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { prepareFirstPaint } from './themeBootstrap';

vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  WindowClient: { FirstPaintReady: vi.fn(async () => Promise.resolve()) },
}));

// The host creates a window hidden and shows it when its page says it has painted (`FirstPaintReady`). A window that stays hidden (Settings, created ahead of its first open) never gets an animation frame, so the word is given
// from the commit that calls `handoff`, in the same task: style is resolved synchronously and nothing waits for a frame.

const root = document.documentElement;
const nativeBridge = { messageHandlers: { external: { postMessage: () => undefined } } };

/** The boot script's hand-off to the page: the backdrop it painted, and what disposes its paint. Answers the dispose. */
function boot(backdrop: string): Mock<() => void> {
  const dispose = vi.fn<() => void>();
  window.__OMNIVIEW_THEME_BOOT__ = { backdrop, dispose };
  return dispose;
}

beforeEach(() => {
  root.setAttribute('data-ov-boot-pending', '');
  vi.mocked(WindowClient.FirstPaintReady).mockClear();
});

afterEach(() => {
  root.removeAttribute('data-ov-boot-pending');
  root.style.removeProperty('--ov-bg-window');
  Reflect.deleteProperty(window, 'webkit');
  Reflect.deleteProperty(window, '__OMNIVIEW_THEME_BOOT__');
  vi.restoreAllMocks();
});

describe('the first paint handoff', () => {
  it('shows the page and tells the host, with the live window backdrop, in the task of the commit that asks: no animation frame is waited for', () => {
    const frames = vi.spyOn(window, 'requestAnimationFrame');
    Object.assign(window, { webkit: nativeBridge });
    const dispose = boot('#0d1117');
    root.style.setProperty('--ov-bg-window', '#1234ab');
    const container = document.createElement('div');
    container.hidden = true;

    const paint = prepareFirstPaint(container);
    paint.handoff();

    expect(container.hidden).toBe(false);
    expect(root).not.toHaveAttribute('data-ov-boot-pending');
    expect(dispose).toHaveBeenCalledTimes(1);
    expect(WindowClient.FirstPaintReady).toHaveBeenCalledExactlyOnceWith('#1234ab');
    expect(frames).not.toHaveBeenCalled();
  });

  it('falls back to the backdrop the boot script painted when the palette does not resolve, and says it once', () => {
    Object.assign(window, { webkit: nativeBridge });
    boot('#0d1117');
    const paint = prepareFirstPaint(document.createElement('div'));

    paint.handoff();
    paint.handoff();

    expect(WindowClient.FirstPaintReady).toHaveBeenCalledExactlyOnceWith('#0d1117');
  });

  it('asks nothing of a host in a browser, which has no window to show', () => {
    boot('#0d1117');
    const container = document.createElement('div');
    container.hidden = true;

    prepareFirstPaint(container).handoff();

    expect(container.hidden).toBe(false);
    expect(WindowClient.FirstPaintReady).not.toHaveBeenCalled();
  });
});
