import { cleanup, render } from '@testing-library/react';
import { Activity, StrictMode } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { usePageLife, type PageLife } from './pageLife';

afterEach(cleanup);

it('ends when the page is gone, and not while its tab is hidden', () => {
  const lives: PageLife[] = [];
  function Page() {
    lives.push(usePageLife());
    return null;
  }

  const draw = (mode: 'visible' | 'hidden') => (
    <StrictMode>
      <Activity mode={mode}>
        <Page />
      </Activity>
    </StrictMode>
  );
  const view = render(draw('visible'));
  const drop = vi.fn();
  const back = vi.fn();
  lives.at(-1)?.onGone(drop);
  lives.at(-1)?.onGone(back)();
  view.rerender(draw('hidden'));
  view.rerender(draw('visible'));
  expect(drop).not.toHaveBeenCalled();
  view.unmount();
  expect([drop.mock.calls.length, back.mock.calls.length]).toEqual([1, 0]);
  lives.at(-1)?.onGone(back);
  expect(back).toHaveBeenCalledOnce();
});
