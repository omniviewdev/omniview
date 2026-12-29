import { act, cleanup, render } from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useViewTitle } from '../../viewTitleHook';
import { ViewTitles, type ViewTitleHandle } from './ViewTitles';

afterEach(cleanup);

const later = async () => act(async () => new Promise((resolve) => setTimeout(resolve, 10)));

function Part({ words }: { readonly words: string }) {
  useViewTitle({ words });
  return null;
}

function View({ own, part }: { readonly own: string; readonly part: string | undefined }) {
  useViewTitle({ words: own });
  return part === undefined ? null : <Part words={part} />;
}

describe('who in a view names its tab', () => {
  it('keeps the newest words over a rest, whichever caller comes back last', async () => {
    const say = vi.fn();
    const draw = (mode: 'visible' | 'hidden', part: string) => (
      <ViewTitles say={say}>
        {() => (
          <Activity mode={mode}>
            <View own="Parent" part={part} />
          </Activity>
        )}
      </ViewTitles>
    );
    const page = render(draw('visible', 'Child'));
    await later();
    page.rerender(draw('visible', 'Child two'));
    await later();
    page.rerender(draw('hidden', 'Child two'));
    await later();
    page.rerender(draw('visible', 'Child two'));
    await later();
    expect(say.mock.lastCall).toEqual([{ words: 'Child two' }]);
  });

  it('says nothing between the end of what drew the view and the next one drawn, and says of its own that none will be', async () => {
    const say = vi.fn();
    let view!: ViewTitleHandle;
    const draw = (part: boolean) => (
      <ViewTitles say={say}>
        {(handle) => {
          view = handle;
          return part ? <Part words="Spot" /> : null;
        }}
      </ViewTitles>
    );
    const page = render(draw(true));
    await later();
    act(() => {
      view.ended();
    });
    page.rerender(draw(false));
    await later();
    expect(say.mock.calls).toEqual([[{ words: 'Spot' }]]);
    act(() => {
      view.failed();
    });
    await later();
    expect(say.mock.lastCall).toEqual([null]);
  });
});
