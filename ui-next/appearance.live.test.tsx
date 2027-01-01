import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import type * as Kit from '@omniviewdev/kit';
import type { AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { Profiler, type ComponentProps } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { WindowAppearance, type AppearanceSource } from './appearance';
import {
  useLivePreview,
  type LivePreview,
  type PreviewChannel,
  type PreviewMessage,
} from './livePreview';
import { mount, settle, teardown } from './shell/settings/testing';

// What the window asks its theme to draw, as an attribute a test can read: how the theme draws it is the kit's own test.
vi.mock('@omniviewdev/kit', async (original) => {
  const kit = await original<typeof Kit>();
  return {
    ...kit,
    ThemeProvider: (props: ComponentProps<typeof kit.ThemeProvider>) => {
      if (props.transparency !== undefined) {
        document.documentElement.dataset.transparency = String(props.transparency);
      }

      return <kit.ThemeProvider {...props} />;
    },
  };
});

const SETTING = 'appearance.transparency';
const root = document.documentElement;
const painted = () => root.dataset.transparency;

function snapshot(
  revision: number,
  preferences: Partial<AppearanceSnapshot['preferences']> = {},
  material: Partial<AppearanceSnapshot['material']> = {},
): AppearanceSnapshot {
  return {
    revision,
    preferences: {
      transparency: 60,
      theme: 'light',
      themeMode: 'fixed',
      themeDark: 'void',
      themeLight: 'light',
      density: 'compact',
      reduceTransparency: false,
      textSize: '110',
      motion: 'system',
      tabLabels: 'full',
      ...preferences,
    },
    material: {
      glass: true,
      available: true,
      accentDark: '',
      accentLight: '',
      forcedOpaque: false,
      reason: '',
      ...material,
    },
  };
}

function client() {
  const read = vi.fn<AppearanceSource['read']>();
  let changed: ((revision: number) => void) | undefined;
  let reconnected: (() => void) | undefined;
  const source: AppearanceSource = {
    read,
    changed: (listener) => {
      changed = listener;
      return () => {
        changed = undefined;
      };
    },
    reconnect: (listener) => {
      reconnected = listener;
      return () => {
        reconnected = undefined;
      };
    },
  };
  return {
    source,
    read,
    change: (revision: number) => changed?.(revision),
    reconnect: () => reconnected?.(),
  };
}

afterEach(() => {
  cleanup();
  for (const name of root.getAttributeNames().filter((name) => name.startsWith('data-'))) {
    root.removeAttribute(name);
  }

  vi.restoreAllMocks();
});

/** The animation frames, held: a test runs them when it means a frame to pass. */
function frames() {
  const queue = new Map<number, FrameRequestCallback>();
  let next = 0;
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    next += 1;
    queue.set(next, callback);
    return next;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => queue.delete(id));
  return {
    pending: () => queue.size,
    run: () => {
      const due = [...queue.values()];
      queue.clear();
      act(() => {
        for (const callback of due) {
          callback(0);
        }
      });
    },
  };
}

function SinkProbe({ into }: { readonly into: { current: LivePreview | undefined } }) {
  into.current = useLivePreview();
  return null;
}

describe('live preview of the transparency', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  async function mountWithSink() {
    const fx = client();
    fx.read.mockResolvedValue(snapshot(1));
    const clock = frames();
    const sink: { current: LivePreview | undefined } = { current: undefined };
    const mounted = render(
      <WindowAppearance source={fx.source}>
        <SinkProbe into={sink} />
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(painted()).toBe('60');
    });
    clock.run();
    return { fx, clock, live: sink.current!, mounted };
  }

  it('paints the latest value once a frame and nothing in between', async () => {
    const { clock, live } = await mountWithSink();
    for (const value of [10, 20, 30.4]) {
      live.preview(SETTING, value);
    }

    expect(clock.pending()).toBe(1);
    expect(painted()).toBe('60');
    clock.run();
    expect(painted()).toBe('30');
  });

  it('previews the transparency and no other setting', async () => {
    const { clock, live } = await mountWithSink();
    expect(live.supports(SETTING)).toBe(true);
    expect(live.supports('appearance.theme')).toBe(false);
    live.preview('appearance.theme', 5);
    expect(clock.pending()).toBe(0);
  });

  it('keeps the preview over a snapshot that arrives during the drag, even at the saved value, until the gesture ends', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview(SETTING, 60);
    fx.read.mockResolvedValue(snapshot(2, { transparency: 40, density: 'comfortable' }));
    await act(async () => {
      fx.change(2);
    });
    clock.run();
    expect(root).toHaveAttribute('data-ov-density', 'comfortable');
    expect(painted()).toBe('60');
    live.end(SETTING);
    clock.run();
    expect(painted()).toBe('40');
  });

  it('shows the saved value again at once when the save failed, and holds the value until the host is read when it took', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview(SETTING, 30);
    clock.run();
    live.release(live.commit(SETTING)!, 'failed');
    clock.run();
    expect(painted()).toBe('60');
    live.preview(SETTING, 30);
    clock.run();
    fx.read.mockResolvedValue(snapshot(2, { transparency: 31 }));
    await act(async () => {
      live.release(live.commit(SETTING)!, 'saved');
    });
    expect(painted()).toBe('31');
  });

  it('keeps a value of unknown fate until the next read with news', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview(SETTING, 30);
    live.release(live.commit(SETTING)!, 'unknown');
    clock.run();
    expect(painted()).toBe('30');
    fx.read.mockResolvedValue(snapshot(2));
    await act(async () => {
      fx.change(2);
    });
    expect(painted()).toBe('60');
  });

  it.each(['saved', 'failed'] as const)(
    'ignores an earlier gesture that settles "%s" while a later one is under the thumb',
    async (outcome) => {
      const { clock, live } = await mountWithSink();
      live.preview(SETTING, 30);
      const first = live.commit(SETTING)!;
      live.preview(SETTING, 45);
      await act(async () => {
        live.release(first, outcome);
      });
      clock.run();
      expect(painted()).toBe('45');
    },
  );

  it('draws nothing of the window again for a preview', async () => {
    const fx = client();
    fx.read.mockResolvedValue(snapshot(1));
    const clock = frames();
    const commits = vi.fn();
    const sink: { current: LivePreview | undefined } = { current: undefined };
    render(
      <WindowAppearance source={fx.source}>
        <Profiler id="shell" onRender={commits}>
          <SinkProbe into={sink} />
        </Profiler>
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(painted()).toBe('60');
    });
    const before = commits.mock.calls.length;
    sink.current!.preview(SETTING, 10);
    clock.run();
    sink.current!.end(SETTING);
    clock.run();
    expect(commits).toHaveBeenCalledTimes(before);
  });

  it('keeps the value of a save under way when the material that the drag asked for arrives', async () => {
    const { fx, clock, live } = await mountWithSink();
    live.preview(SETTING, 30);
    clock.run();
    const gesture = live.commit(SETTING)!;
    fx.read.mockResolvedValue(snapshot(2));
    await act(async () => {
      fx.change(2);
    });
    clock.run();
    expect(painted()).toBe('30');
    fx.read.mockResolvedValue(snapshot(3, { transparency: 30 }));
    await act(async () => {
      live.release(gesture, 'saved');
    });
    expect(painted()).toBe('30');
  });

  it('is solid at 0 while the slider is held, and glass from the first step on once the system shows the desktop', async () => {
    const { fx, clock, live } = await mountWithSink();
    expect(root).toHaveAttribute('data-ov-glass');
    live.preview(SETTING, 0);
    clock.run();
    expect(root).not.toHaveAttribute('data-ov-glass');
    live.preview(SETTING, 5);
    clock.run();
    expect(root).toHaveAttribute('data-ov-glass');
    live.end(SETTING);
    fx.read.mockResolvedValue(snapshot(2, { transparency: 0 }, { glass: false }));
    await act(async () => {
      fx.change(2);
    });
    live.preview(SETTING, 40);
    clock.run();
    expect(root).not.toHaveAttribute('data-ov-glass');
    fx.read.mockResolvedValue(snapshot(3, { transparency: 0 }));
    await act(async () => {
      fx.change(3);
    });
    expect(root).toHaveAttribute('data-ov-glass');
    expect(painted()).toBe('40');
  });

  it('leaves no frame outstanding when the window goes with a preview pending', async () => {
    const { clock, live, mounted } = await mountWithSink();
    live.preview(SETTING, 30);
    expect(clock.pending()).toBe(1);
    mounted.unmount();
    expect(clock.pending()).toBe(0);
  });
});

/** The app's windows as one channel: every listener, the sender's own included, hears every message. */
function channel() {
  const listeners = new Set<(message: unknown) => void>();
  const sent: PreviewMessage[] = [];
  const previews: PreviewChannel = {
    send: (message) => {
      sent.push(message);
      for (const listener of [...listeners]) {
        listener(message);
      }
    },
    listen: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return { previews, sent };
}

describe('a preview in another window of the app', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  /** `receiver` has read its appearance and paints; `sender` never gets an answer, so it paints nothing: what the root shows is the receiver's. */
  async function twoWindows() {
    const clock = frames();
    const bus = channel();
    const receiver = client();
    receiver.read.mockResolvedValue(snapshot(1));
    render(
      <WindowAppearance source={{ ...receiver.source, previews: bus.previews }}>
        {null}
      </WindowAppearance>,
    );
    await waitFor(() => {
      expect(painted()).toBe('60');
    });
    const sender = client();
    sender.read.mockReturnValue(new Promise(() => undefined));
    const sink: { current: LivePreview | undefined } = { current: undefined };
    const mounted = render(
      <WindowAppearance source={{ ...sender.source, previews: bus.previews }}>
        <SinkProbe into={sink} />
      </WindowAppearance>,
    );
    const step = () => {
      // The sender's frame sends; the receiver's frame paints.
      clock.run();
      clock.run();
    };

    return { bus, receiver, clock, step, live: sink.current!, mounted };
  }

  it('sends the latest value once a frame and paints it once a frame there', async () => {
    const { bus, clock, live } = await twoWindows();
    for (const value of [10, 20, 30]) {
      live.preview(SETTING, value);
    }

    expect(bus.sent).toEqual([]);
    clock.run();
    expect(bus.sent).toHaveLength(1);
    expect(painted()).toBe('60');
    clock.run();
    expect(painted()).toBe('30');
  });

  it('gives the saved value back when the gesture ends there', async () => {
    const { step, live } = await twoWindows();
    live.preview(SETTING, 30);
    step();
    live.end(SETTING);
    step();
    expect(painted()).toBe('60');
  });

  it('follows the save there: held until this window has read it, dropped at once when it failed', async () => {
    const { receiver, step, live } = await twoWindows();
    live.preview(SETTING, 30);
    step();
    live.release(live.commit(SETTING)!, 'failed');
    step();
    expect(painted()).toBe('60');
    live.preview(SETTING, 30);
    step();
    const token = live.commit(SETTING)!;
    step();
    expect(painted()).toBe('30');
    receiver.read.mockResolvedValue(snapshot(2, { transparency: 31 }));
    await act(async () => {
      live.release(token, 'saved');
    });
    expect(painted()).toBe('31');
  });

  it.each(['is closed', 'reloads or closes its page'])(
    'drops the hold when the sending window %s mid-drag',
    async (how) => {
      const { step, live, mounted } = await twoWindows();
      live.preview(SETTING, 30);
      step();
      if (how === 'is closed') {
        mounted.unmount();
      } else {
        act(() => {
          window.dispatchEvent(new Event('pagehide'));
        });
      }

      step();
      expect(painted()).toBe('60');
    },
  );

  it('drops the hold of a sender that died silently when this window gets the focus', async () => {
    const { bus, clock } = await twoWindows();
    act(() => {
      bus.previews.send({
        from: 'gone',
        seq: 1,
        setting: SETTING,
        hold: { value: 30, state: 'open' },
      });
    });
    clock.run();
    expect(painted()).toBe('30');
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
    });
    clock.run();
    expect(painted()).toBe('60');
  });

  it('ignores a message that arrives after a later one of the same window, and one that is not a preview', async () => {
    const { bus, clock } = await twoWindows();
    act(() => {
      bus.previews.send({ from: 'other', seq: 2, setting: SETTING, hold: null });
      bus.previews.send({
        from: 'other',
        seq: 1,
        setting: SETTING,
        hold: { value: 30, state: 'open' },
      });
      bus.previews.send({ setting: SETTING } as unknown as PreviewMessage);
    });
    clock.run();
    expect(painted()).toBe('60');
  });
});

describe('a drag in Settings over the real reader', () => {
  afterEach(() => {
    teardown();
    vi.unstubAllGlobals();
  });

  const pointer = { button: 0, isPrimary: true, pointerId: 4 };
  const input = () => screen.getByRole<HTMLInputElement>('slider', { name: 'Transparency' });
  const move = (value: number) => fireEvent.input(input(), { target: { value: String(value) } });

  async function open() {
    const fx = client();
    fx.read.mockResolvedValue(snapshot(1));
    const clock = frames();
    const m = await mount({
      wrapper: ({ children }) => <WindowAppearance source={fx.source}>{children}</WindowAppearance>,
    });
    await waitFor(() => {
      expect(painted()).toBe('60');
    });
    /** Another window saves: both the settings host and the appearance reader hear of it. */
    const elsewhere = async (value: number) => {
      fx.read.mockResolvedValue(snapshot(2, { transparency: value }));
      act(() => {
        m.host.change(SETTING, value);
      });
      await act(async () => {
        fx.change(2);
      });
      await settle(m.clock);
    };

    return { fx, clock, m, elsewhere };
  }

  it.each(['returns to the start and releases', 'presses Escape'])(
    'shows the value saved elsewhere mid-drag when the person %s',
    async (how) => {
      const { clock, m, elsewhere } = await open();
      fireEvent.pointerDown(input(), pointer);
      move(30);
      await elsewhere(40);
      clock.run();
      expect(painted()).toBe('30');
      if (how === 'presses Escape') {
        fireEvent.keyDown(input(), { key: 'Escape' });
      } else {
        move(60);
      }

      fireEvent.pointerUp(input(), pointer);
      clock.run();
      expect(painted()).toBe('40');
      expect(input().valueAsNumber).toBe(40);
      expect(m.host.calls.commit).toEqual([]);
    },
  );

  it.each([true, false])(
    'keeps the second drag under the thumb when the first save settles (took: %s)',
    async (took) => {
      const { fx, clock, m } = await open();
      const first = Promise.withResolvers<void>();
      const answer = m.host.client.commit.bind(m.host.client);
      vi.spyOn(m.host.client, 'commit').mockImplementationOnce(async (...args) => {
        await first.promise;
        return answer(...args);
      });
      fireEvent.pointerDown(input(), pointer);
      move(30);
      fireEvent.pointerUp(input(), pointer);
      fireEvent.pointerDown(input(), pointer);
      move(45);
      clock.run();
      fx.read.mockResolvedValue(snapshot(2, { transparency: took ? 30 : 60 }));
      await act(async () => {
        if (took) {
          first.resolve();
        } else {
          first.reject(new Error('disk unavailable'));
        }
      });
      await settle(m.clock);
      clock.run();
      expect(painted()).toBe('45');
      fireEvent.keyDown(input(), { key: 'Escape' });
    },
  );

  it('gives the saved value back when the row goes mid-drag', async () => {
    const { clock, m } = await open();
    fireEvent.pointerDown(input(), pointer);
    move(30);
    clock.run();
    expect(painted()).toBe('30');
    fireEvent.click(screen.getByRole('treeitem', { name: 'General' }));
    await settle(m.clock);
    expect(screen.queryByRole('slider', { name: 'Transparency' })).not.toBeInTheDocument();
    clock.run();
    expect(painted()).toBe('60');
  });

  it('holds the released value when the session is disposed before the save answers', async () => {
    const { fx, clock, m } = await open();
    vi.spyOn(m.host.client, 'commit').mockReturnValue(new Promise(() => undefined));
    fireEvent.pointerDown(input(), pointer);
    move(30);
    fireEvent.pointerUp(input(), pointer);
    await act(async () => {
      m.session.dispose();
    });
    await settle(m.clock);
    clock.run();
    expect(painted()).toBe('30');
    fx.read.mockResolvedValue(snapshot(2, { transparency: 30 }));
    await act(async () => {
      fx.change(2);
    });
    expect(painted()).toBe('30');
  });
});
