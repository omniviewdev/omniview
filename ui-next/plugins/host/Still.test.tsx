import { SecretInput, SensitiveValue } from '@omniviewdev/kit';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import { Still } from './Still';

afterEach(cleanup);

/** What `Still` asks of the authority, and the one thing the window tells it: that a plugin's build goes. */
function window() {
  let leaving: ((plugin: string) => void) | undefined;
  const authority = {
    subscribeLeaving: (listener: (plugin: string) => void) => {
      leaving = listener;
      return () => undefined;
    },
    subscribeCatalogue: () => () => undefined,
    standing: () => 'starting',
    restarting: () => false,
  } as unknown as ExtensionAuthority;
  return { authority, goes: (plugin: string) => {
    act(() => {
      leaving!(plugin);
    });
  } };
}

it('covers a secret that was revealed in the picture it keeps of a view', async () => {
  const { authority, goes } = window();
  render(<Still authority={authority} plugin="peer">
    <SensitiveValue label="Token" reveal={async () => 'tok-9f2c'} />
    <SecretInput label="Key" configured={false} value="typed-secret" onValueChange={() => undefined} />
  </Still>);
  await userEvent.click(screen.getByRole('button', { name: 'Reveal Token' }));
  expect(await screen.findByText('tok-9f2c')).toBeVisible();
  goes('peer');
  const picture = document.querySelector('[data-still]')!;
  expect(picture.textContent).not.toContain('tok-9f2c');
  expect([...picture.querySelectorAll('input, textarea')].map(field => (field as HTMLInputElement).value)).toEqual(['']);
});

it('keeps no picture of one thing for the next that passes through its place', () => {
  const { authority, goes } = window();
  const place = (shows: string) => <Still authority={authority} plugin="peer" shows={shows}><p>{shows}</p></Still>;
  const { rerender } = render(place('first'));
  goes('peer');
  expect(document.querySelector('[data-still]')?.textContent).toBe('first');
  rerender(place('second'));
  expect(document.querySelector('[data-still]')).toBeNull();
});
