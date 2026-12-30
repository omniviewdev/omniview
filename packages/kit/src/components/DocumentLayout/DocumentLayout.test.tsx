import { act, cleanup, render, screen } from '@testing-library/react';
import { useEffect, useState, type ReactElement } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { useMarkdownOutline } from '../Markdown';
import { TabPanel } from '../Tabs';
import { DocumentLayout } from './DocumentLayout';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const facts = vi.fn((isRoomy: boolean) => <p>{isRoomy ? 'Roomy' : 'Tight'}</p>);
function Page() {
  return (
    <DocumentLayout label="Manual" outline={useMarkdownOutline()} facts={facts}>
      Words
    </DocumentLayout>
  );
}

function sized(width: number, height: number, top: number) {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(width);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(height);
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(top);
  render(<Page />);
  return screen.getByRole('region', { name: 'Manual' });
}

it('stands the facts beside the text, and says whether the outline keeps its rows', () => {
  expect(sized(1000, 800, 300).textContent).toBe('Words');
  expect(screen.getByText('Roomy')).toBeDefined();
});

it('says that there is no room where the facts would take that of the outline', () => {
  sized(1000, 500, 300);
  expect(screen.getByText('Tight')).toBeDefined();
});

it('makes the facts beside the text no Tab stop where they do not scroll', () => {
  sized(1000, 800, 300);
  expect(screen.queryByRole('region', { name: 'Facts, Manual' })).toBeNull();
});

/** A layout in which everything scrolls, with this fact beside the text; what it answers with is the stop of the facts. */
function scrolling(fact: ReactElement) {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1000);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(100);
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(300);
  function Manual() {
    return (
      <DocumentLayout label="Manual" outline={useMarkdownOutline()} facts={() => fact}>
        Words
      </DocumentLayout>
    );
  }

  render(<Manual />);
  return () => screen.queryByRole('region', { name: 'Facts, Manual' });
}

it.each([
  [
    'a button that is disabled',
    <button type="button" tabIndex={0} disabled key="">
      Copy
    </button>,
  ],
  ['a box of a task list', <input type="checkbox" disabled key="" />],
  ['a checkbox that says nothing of its place', <input type="checkbox" key="" />],
  ['a radio that says nothing of its place', <input type="radio" key="" />],
  ['a hidden input', <input type="hidden" key="" />],
  ['an input that is out of the order of Tab', <input type="file" tabIndex={-1} key="" />],
  [
    'a box that scrolls by itself',
    <div tabIndex={0} data-ov-scroll-region="" key="">
      Rows
    </div>,
  ],
])('keeps the facts a Tab stop beside %s', (_, fact) => {
  expect(scrolling(fact)()?.tabIndex).toBe(0);
});

it.each([
  ['a text field', <input key="" />],
  ['a checkbox that says its place', <input type="checkbox" tabIndex={0} key="" />],
])('makes the facts no Tab stop beside %s', (_, fact) => {
  expect(scrolling(fact)()).toBeNull();
});

it('makes the facts that scroll a Tab stop while nothing in them takes the focus, and lets the focus stay', async () => {
  const control = { show: vi.fn<(state: 'none' | 'ready' | 'disabled') => void>() };
  function Fact() {
    const [state, setState] = useState<'none' | 'ready' | 'disabled'>('none');
    useEffect(() => {
      control.show.mockImplementation(setState);
    }, []);
    return state === 'none' ? (
      'Version 2.4'
    ) : (
      <button type="button" tabIndex={0} disabled={state === 'disabled'}>
        Copy
      </button>
    );
  }

  const stop = scrolling(<Fact />);
  const show = async (state: 'none' | 'ready' | 'disabled') => {
    await act(async () => {
      control.show(state);
      await Promise.resolve();
    });
  };
  const facts = stop()!;
  expect(facts.tabIndex).toBe(0);
  facts.focus();
  await show('ready');
  expect(stop()).toBeNull();
  // Out of the order of Tab and still able to hold the focus: WebKit drops it from a box that no longer is.
  expect(facts.getAttribute('tabindex')).toBe('-1');
  expect(document.activeElement).toBe(facts);
  await show('disabled');
  expect(stop()?.tabIndex).toBe(0);
  await show('ready');
  expect(stop()).toBeNull();
  await show('none');
  expect(stop()?.tabIndex).toBe(0);
});

it('stands the facts above the text of a narrow pane, inside of what scrolls', () => {
  expect(sized(700, 800, 300).textContent).toBe('TightWords');
});

it('asks for the room of the outline when a pane that was hidden is shown', () => {
  let shown: () => void = vi.fn();
  vi.stubGlobal(
    'ResizeObserver',
    class {
      readonly observe = vi.fn();
      readonly disconnect = vi.fn();
      constructor(measure: () => void) {
        shown = measure;
      }
    },
  );
  sized(0, 0, 0);
  expect(screen.getByText('Roomy')).toBeDefined();
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(1000);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(500);
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(300);
  act(() => {
    shown();
  });
  expect(screen.getByText('Tight')).toBeDefined();
});

it('is the one stop of a tab panel that it fills, and gives the stop back when it goes', () => {
  const page = (isShown: boolean) => (
    <TabPanel id="page" selected="readme">
      {isShown ? <Page /> : 'Reading'}
    </TabPanel>
  );
  const { rerender } = render(page(false));
  const panel = screen.getByRole('tabpanel');
  expect(panel.tabIndex).toBe(0);
  panel.focus();
  rerender(page(true));
  expect(panel.tabIndex).toBe(-1);
  expect(document.activeElement).toBe(panel);
  expect(screen.getByRole('region', { name: 'Manual' }).tabIndex).toBe(0);
  rerender(page(false));
  expect(panel.tabIndex).toBe(0);
});

it.each([
  ['an element', <p key="notice">Notice</p>],
  ['bare text', 'Notice'],
])(
  'gives the stop back while %s stands beside it, also when it is not drawn anew',
  async (_, notice) => {
    const drawn = vi.fn(() => 'Words');
    function Words() {
      return drawn();
    }
    function Manual() {
      return (
        <DocumentLayout label="Manual" outline={useMarkdownOutline()}>
          <Words />
        </DocumentLayout>
      );
    }
    const shown = { set: vi.fn<(isShown: boolean) => void>() };
    function Notice() {
      const [isShown, setShown] = useState(true);
      useEffect(() => {
        shown.set.mockImplementation(setShown);
      }, []);
      return isShown ? notice : null;
    }
    const { unmount } = render(
      <TabPanel id="page" selected="readme">
        <Manual />
        <Notice />
      </TabPanel>,
    );
    const panel = screen.getByRole('tabpanel');
    const show = async (isShown: boolean) => {
      await act(async () => {
        shown.set(isShown);
        await Promise.resolve();
      });
    };
    expect(panel.tabIndex).toBe(0);
    drawn.mockClear();
    await show(false);
    expect(panel.tabIndex).toBe(-1);
    await show(true);
    expect(panel.tabIndex).toBe(0);
    // Beside other things the panel is not what scrolls the text, which keeps a stop of its own.
    expect(screen.getByRole('region', { name: 'Manual' }).tabIndex).toBe(0);
    expect(drawn).not.toHaveBeenCalled();
    const disconnect = vi.spyOn(MutationObserver.prototype, 'disconnect');
    unmount();
    expect(disconnect).toHaveBeenCalled();
  },
);
