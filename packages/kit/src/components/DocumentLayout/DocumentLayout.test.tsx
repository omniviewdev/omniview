import { act, cleanup, render, screen } from '@testing-library/react';
import { useEffect, useState } from 'react';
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
