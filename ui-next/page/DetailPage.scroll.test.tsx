import type {
  DetailPageDefinition,
  DetailSource,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DetailPage } from './DetailPage';

// A page is put back where it was left, also where that was at a card that is read after the page: Relationships, the last one.

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};
const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Site', cell: { kind: 'text', text: 'north' } }],
        },
      ],
    },
  },
};
const ready: DetailSource = {
  state: { kind: 'ready' },
  view,
  refreshing: false,
  refresh: async () => undefined,
};

// jsdom lays nothing out: the page's one scroller is as high as the test says, shows 400 px of it, and holds its offset within that.
let height = 0;
let offset = 0;
let grown: Array<() => void> = [];
const grow = (to: number) => {
  act(() => {
    height = to;
    for (const tell of grown) {
      tell();
    }
  });
};

beforeEach(() => {
  height = 700;
  offset = 0;
  grown = [];
  vi.stubGlobal(
    'ResizeObserver',
    class {
      private readonly tell: () => void;
      constructor(callback: () => void) {
        this.tell = callback;
      }

      observe() {
        if (!grown.includes(this.tell)) {
          grown.push(this.tell);
        }
      }

      unobserve() {
        return undefined;
      }

      disconnect() {
        grown = grown.filter((each) => each !== this.tell);
      }
    },
  );
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(() => height);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(400);
  vi.spyOn(Element.prototype, 'scrollTop', 'get').mockImplementation(() => offset);
  vi.spyOn(Element.prototype, 'scrollTop', 'set').mockImplementation((to: number) => {
    offset = Math.max(0, Math.min(to, height - 400));
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** A page that was left 900 px down, at its last card. */
function reopen() {
  const write = vi.fn<(value: unknown) => void>();
  const kept = { scroll: { top: 900, left: 0 } };
  render(
    <DetailPage
      definition={definition}
      params={{ name: 'lathe-4' }}
      source={ready}
      memory={{ read: () => kept, write }}
      relationships={<p>links</p>}
    />,
  );
  return { write, region: screen.getByRole('region', { name: 'Widget content' }) };
}

describe('a page left at its last card', () => {
  it('goes there as the card grows, and writes nothing of its own', () => {
    vi.useFakeTimers();
    const { write, region } = reopen();
    // As far as the page goes without the card.
    expect(offset).toBe(300);
    fireEvent.scroll(region);
    grow(1100);
    expect(offset).toBe(700);
    fireEvent.scroll(region);
    grow(1600);
    expect(offset).toBe(900);
    fireEvent.scroll(region);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(write).not.toHaveBeenCalled();
    grow(2000);
    expect(offset).toBe(900);
    vi.useRealTimers();
  });

  it('gets there though its content was drawn anew on the way, and writes nothing of where it passed', () => {
    vi.useFakeTimers();
    const { write, region } = reopen();
    // The content shrinks, and the browser clamps the offset and says so.
    height = 650;
    offset = 250;
    fireEvent.scroll(region);
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(write).not.toHaveBeenCalled();
    grow(1600);
    expect(offset).toBe(900);
    vi.useRealTimers();
  });

  it.each([
    [
      'has pressed',
      (region: Element) => {
        fireEvent.pointerDown(region);
      },
    ],
    [
      'has scrolled with no press or key, as a screen reader does',
      (region: Element) => {
        region.scrollTop = 100;
        fireEvent.scroll(region);
      },
    ],
    [
      'has turned the wheel',
      (region: Element) => {
        fireEvent.wheel(region);
        region.scrollTop = 100;
      },
    ],
  ])('is left alone once the person %s', (_, does) => {
    const { region } = reopen();
    does(region);
    const at = offset;
    grow(1600);
    expect(offset).toBe(at);
  });
});
