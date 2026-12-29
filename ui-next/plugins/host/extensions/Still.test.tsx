import { SecretInput, SensitiveValue } from '@omniviewdev/kit';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useEffect, useLayoutEffect, useState } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import { Still } from './Still';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** What `Still` asks of the authority, and the one thing the window tells it: that a plugin's build goes. */
function window() {
  const leaving = new Set<(plugin: string) => void>();
  const listeners = new Set<() => void>();
  let restarting = false;
  const authority = {
    subscribeLeaving: (listener: (plugin: string) => void) => {
      leaving.add(listener);
      return () => {
        leaving.delete(listener);
      };
    },
    subscribeCatalogue: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    standing: () => 'starting',
    restarting: () => restarting,
  } as unknown as ExtensionAuthority;
  const said = (crashed: boolean) => {
    restarting = crashed;
    for (const listener of listeners) {
      listener();
    }
  };

  const take = (plugin: string) => {
    for (const listener of leaving) {
      listener(plugin);
    }
  };

  return {
    authority,
    goes: (plugin: string) => {
      act(() => {
        take(plugin);
      });
    },
    crashes: (plugin: string) => {
      // The window hears that the build went and that the host starts it again before anything is drawn.
      act(() => {
        take(plugin);
        said(true);
      });
    },
    runs: () => {
      act(() => {
        said(false);
      });
    },
  };
}

it('covers a secret that was revealed in the picture it keeps of a view', async () => {
  const { authority, goes } = window();
  render(
    <Still authority={authority} plugin="peer">
      <SensitiveValue label="Token" resetKey="token" reveal={async () => 'tok-9f2c'} />
      <SecretInput label="Key" presence="unset" changed={false} onValueChange={() => undefined} />
    </Still>,
  );
  await userEvent.click(screen.getByRole('button', { name: 'Reveal Token' }));
  expect(await screen.findByText('tok-9f2c')).toBeVisible();
  await userEvent.type(screen.getByLabelText('Key'), 'typed-secret');
  goes('peer');
  const picture = document.querySelector('[data-still]')!;
  expect(picture.textContent).not.toContain('tok-9f2c');
  expect(
    [...picture.querySelectorAll('input, textarea')].map(
      (field) => (field as HTMLInputElement).value,
    ),
  ).toEqual(['']);
});

it('brings what comes in within the picture to its end, and leaves what has no end', () => {
  const finish = vi.fn();
  const animations = [1200, Infinity].map((endTime) => ({
    effect: { getComputedTiming: () => ({ endTime }) },
    finish: finish.bind(undefined, endTime),
  }));
  vi.spyOn(Element.prototype, 'getAnimations').mockReturnValue(
    animations as unknown as Animation[],
  );
  const { authority, goes } = window();
  render(
    <Still authority={authority} plugin="peer">
      <p>Usage</p>
    </Still>,
  );
  goes('peer');
  expect(finish.mock.calls).toEqual([[1200]]);
});

it('keeps no picture of one thing for the next that passes through its place', () => {
  const { authority, goes } = window();
  const place = (shows: string) => (
    <Still authority={authority} plugin="peer" shows={shows}>
      <p>{shows}</p>
    </Still>
  );
  const { rerender } = render(place('first'));
  goes('peer');
  expect(document.querySelector('[data-still]')?.textContent).toBe('first');
  rerender(place('second'));
  expect(document.querySelector('[data-still]')).toBeNull();
});

// A view that goes moves the focus as soon as it has gone, which the browser answers by cutting the scroll of a page that is shorter just then.
it('has the picture in the page before the view under it is heard of as gone', () => {
  const { authority, goes } = window();
  const seen: Array<string | null | undefined> = [];
  function View() {
    const [gone, setGone] = useState(false);
    useEffect(
      () =>
        authority.subscribeLeaving(() => {
          setGone(true);
        }),
      [],
    );
    useLayoutEffect(() => {
      if (gone) {
        seen.push(document.querySelector('[data-still]')?.textContent);
      }
    }, [gone]);
    return gone ? null : <p>a tall view</p>;
  }

  render(
    <Still authority={authority} plugin="peer">
      <View />
    </Still>,
  );
  goes('peer');
  expect(seen).toEqual(['a tall view']);
});

it('takes a picture at an update that follows a crash', () => {
  const { authority, goes, crashes, runs } = window();
  render(
    <Still authority={authority} plugin="peer">
      <p>view</p>
    </Still>,
  );
  crashes('peer');
  expect(document.querySelector('[data-still]')).toBeNull();
  runs();
  goes('peer');
  expect(document.querySelector('[data-still]')?.textContent).toBe('view');
});

it('leaves what is around the place scrolled where it was, where that is cut before the picture stands', () => {
  const { authority, goes } = window();
  render(
    <div data-testid="around">
      <Still authority={authority} plugin="peer">
        <p>Rows</p>
      </Still>
    </div>,
  );
  const around = screen.getByTestId('around');
  // jsdom lays nothing out: the offset is a plain value.
  Object.defineProperty(around, 'scrollTop', { configurable: true, writable: true, value: 222 });
  // As a measure of the window does between the build that goes and its picture, while the page is short.
  authority.subscribeLeaving(() => {
    around.scrollTop = 0;
  });
  goes('peer');
  expect(document.querySelector('[data-still]')).not.toBeNull();
  expect(around.scrollTop).toBe(222);
});
