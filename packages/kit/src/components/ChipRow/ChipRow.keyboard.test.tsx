import { act, cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { HoverCardHost } from '../HoverCard';
import { LinkProvider, type LinkHandler } from '../Link';
import { ResourceChip } from '../ResourceChip';
import { ChipRow, type ChipRowItem } from './ChipRow';

// The `+N` chip from the keyboard. jsdom has neither layout nor the Popover API, nor a reliable :focus-visible: the tests give the host what a browser would, as the hover card's own tests do, and the row the widths that
// put two of the three links behind the chip.
const realMatches = Element.prototype.matches;

beforeEach(() => {
  vi.useFakeTimers();
  HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
    // What :popover-open does to the engine's own rules: a closed popover is display none, and nothing in it can take the focus.
    this.style.display = 'block';
  };

  HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
    this.style.display = '';
  };

  Object.defineProperty(Element.prototype, 'matches', {
    configurable: true,
    writable: true,
    value: function matches(this: Element, selector: string) {
      if (selector === ':focus-visible') {
        return this === document.activeElement;
      }

      return selector === ':hover' ? false : realMatches.call(this, selector);
    },
  });
  Object.defineProperty(document.documentElement, 'clientWidth', {
    configurable: true,
    value: 1440,
  });
  Object.defineProperty(document.documentElement, 'clientHeight', {
    configurable: true,
    value: 900,
  });
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(200);
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(90);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  Element.prototype.matches = realMatches;
  Reflect.deleteProperty(HTMLElement.prototype, 'showPopover');
  Reflect.deleteProperty(HTMLElement.prototype, 'hidePopover');
  Reflect.deleteProperty(document.documentElement, 'clientWidth');
  Reflect.deleteProperty(document.documentElement, 'clientHeight');
});

const docs: readonly ChipRowItem[] = ['alpha', 'beta', 'gamma'].map((name) => ({
  key: name,
  label: name,
  node: (
    <ResourceChip kind="Document" to={{ page: 'documents', params: { name } }}>
      {name}
    </ResourceChip>
  ),
}));

function mount() {
  const handler: LinkHandler = {
    hrefOf: (target) => `#/${target.page}/${target.params?.name ?? ''}`,
    onOpen: vi.fn(),
  };
  // As a window is: the one hover card host is above the page's link provider, so the card is drawn outside it, and the row hands the handler on.
  return render(
    <HoverCardHost>
      <LinkProvider handler={handler}>
        <ChipRow items={docs} />
      </LinkProvider>
    </HoverCardHost>,
  );
}

const more = () => screen.getByRole('button', { name: '2 more: beta, gamma' });
const dialog = (): HTMLElement => {
  const element = document.querySelector<HTMLElement>('[role="dialog"]');
  if (element === null) {
    throw new Error('no hover card host is mounted');
  }

  return element;
};

const press = (key: string) => {
  const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true });
  act(() => {
    (document.activeElement ?? document.body).dispatchEvent(event);
  });
  return event;
};

describe('the +N chip', () => {
  it('is entered with the Down arrow, which takes the focus to the first link in the card, and Escape gives the focus back', () => {
    mount();
    act(() => {
      more().focus();
    });
    expect(press('ArrowDown').defaultPrevented).toBe(true);
    const links = within(dialog()).getAllByRole('link');
    expect(links.map((link) => link.textContent)).toEqual(['Document beta', 'Document gamma']);
    expect(document.activeElement).toBe(links[0]);
    press('Tab');
    expect(document.activeElement).toBe(links[1]);
    press('Escape');
    expect(document.activeElement).toBe(more());
  });

  it.each(['Enter', ' '])('is entered with the key %j too, as it is a button', (key) => {
    mount();
    act(() => {
      more().focus();
    });
    expect(press(key).defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(within(dialog()).getAllByRole('link')[0]);
  });

  it('says how to reach the links when keyboard focus opens the card', () => {
    mount();
    act(() => {
      more().focus();
    });
    act(() => {
      vi.advanceTimersByTime(500);
    });
    expect(document.querySelector('[aria-live="polite"]')?.textContent).toBe(
      'Press Down Arrow to reach its links.',
    );
  });
});
