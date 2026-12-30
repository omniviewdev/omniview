import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { useLayoutEffect } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import {
  Markdown,
  useMarkdownOutline,
  type MarkdownHeading,
  type MarkdownOutline,
} from '../Markdown';
import '../Markdown/MarkdownContent';
import { outlineSource } from '../Markdown/outline';
import { Outline } from './Outline';
import { BesideTheText } from './Outline.examples';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

let outline!: MarkdownOutline;
function Page({ source }: { readonly source: string }) {
  outline = useMarkdownOutline();
  return (
    <>
      <Markdown source={source} outline={outline} />
      <Outline outline={outline} />
    </>
  );
}

const rows = async () =>
  within(await screen.findByRole('navigation', { name: 'Outline' })).getAllByRole('link');

it('lists the headings without the name of the document, and marks the one in view', async () => {
  render(<Page source={'# Manual\n\n## Setup\n\n#### From a file\n\n## Usage'} />);
  const drawn = await rows();
  expect(drawn.map(({ textContent }) => textContent)).toEqual(['Setup', 'From a file', 'Usage']);
  expect(drawn.map(({ style }) => style.getPropertyValue('--_depth'))).toEqual(['0', '2', '0']);
  act(() => {
    outlineSource(outline)!.follow('usage');
  });
  expect(
    document.querySelector('[aria-current="location"]')?.textContent,
    'the heading in view',
  ).toBe('Usage');
});

it('keeps each heading of the first level where there are several', async () => {
  render(<Page source={'# One\n\n# Two'} />);
  expect(await rows()).toHaveLength(2);
});

it('scrolls the document to the heading that is pressed, and is one Tab stop', async () => {
  render(<Page source={'## Setup\n\n## Usage'} />);
  const drawn = await rows();
  expect(drawn.filter(({ tabIndex }) => tabIndex === 0)).toHaveLength(1);
  const scrollIntoView = vi.fn();
  document.querySelector<HTMLElement>('[id$="h-usage"]')!.scrollIntoView = scrollIntoView;
  fireEvent.click(drawn[1]!);
  expect(scrollIntoView).toHaveBeenCalled();
});

// The text is the caller's to scroll, and nothing in it takes the focus.
it('is shown beside a text that the keyboard can reach and scroll', async () => {
  render(<BesideTheText />);
  expect(screen.getByRole('region', { name: 'Manual' }).tabIndex).toBe(0);
  await screen.findByRole('navigation', { name: 'Outline' });
});

it('draws nothing without a heading to go to', async () => {
  render(<Page source={'# Manual\n\nWords'} />);
  await screen.findByText('Words');
  expect(screen.queryByRole('navigation')).toBeNull();
});

/** An outline of so many headings, without the document. */
function Long({ headings }: { readonly headings: readonly MarkdownHeading[] }) {
  outline = useMarkdownOutline();
  useLayoutEffect(() => {
    outlineSource(outline)!.publish(headings);
  }, [headings]);
  return <Outline outline={outline} />;
}

const many = (count: number, levelAt: (at: number) => MarkdownHeading['level']) =>
  Array.from({ length: count }, (_, at) => ({ id: `h${at}`, level: levelAt(at), text: `T${at}` }));

it('lists 1,000 of a text that is nothing but headings, and says how many there are', async () => {
  render(<Long headings={many(98_000, () => 1)} />);
  expect(await rows()).toHaveLength(1000);
  expect(screen.getByText('97,000 more')).toBeDefined();
  act(() => {
    outlineSource(outline)!.follow('h97999');
  });
  expect(document.querySelector('[aria-current]')?.textContent).toBe('T999');
});

it('leaves out the deepest of too many, and marks the chapter that the heading in view is in', async () => {
  render(<Long headings={many(4000, (at) => (at % 10 === 0 ? 2 : 3))} />);
  expect(await rows()).toHaveLength(400);
  act(() => {
    outlineSource(outline)!.follow('h3999');
  });
  expect(document.querySelector('[aria-current]')?.textContent).toBe('T3990');
});

it('lists the first of too many where hardly any would be left', async () => {
  render(<Long headings={many(1003, (at) => (at % 600 === 0 ? 1 : 2))} />);
  expect(await rows()).toHaveLength(1000);
});

it('lists no heading without words', async () => {
  render(<Page source={'#\n\n## Setup\n\n## Usage'} />);
  expect(await rows()).toHaveLength(2);
});

/** The list as a box of 100 px in which the row of the current heading stands at 500. */
function placed() {
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    return this.hasAttribute('aria-current')
      ? new DOMRect(0, 500, 100, 20)
      : new DOMRect(0, 0, 100, 100);
  });
  return screen.getByRole('navigation').lastElementChild!;
}

it('goes on following the text while the focus of a key is in the list', async () => {
  render(<Long headings={many(50, () => 2)} />);
  const [first] = await rows();
  const list = placed();
  fireEvent.keyDown(first!, { key: 'Tab' });
  act(() => {
    first!.focus();
  });
  act(() => {
    outlineSource(outline)!.follow('h40');
  });
  expect(list.scrollTop).toBeGreaterThan(0);
});

it('brings the mark back into sight when the pointer leaves the list', async () => {
  render(<Long headings={many(50, () => 2)} />);
  await rows();
  const list = placed();
  const matches = vi.spyOn(list, 'matches').mockReturnValue(true);
  act(() => {
    outlineSource(outline)!.follow('h40');
  });
  expect(list.scrollTop).toBe(0);
  matches.mockReturnValue(false);
  fireEvent.pointerLeave(list);
  expect(list.scrollTop).toBeGreaterThan(0);
});
