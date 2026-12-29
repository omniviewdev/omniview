import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { Markdown, useMarkdownOutline, type MarkdownOutline } from '../Markdown';
import '../Markdown/MarkdownContent';
import { outlineSource } from '../Markdown/outline';
import { Outline } from './Outline';

afterEach(cleanup);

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

it('draws nothing without a heading to go to', async () => {
  render(<Page source={'# Manual\n\nWords'} />);
  await screen.findByText('Words');
  expect(screen.queryByRole('navigation')).toBeNull();
});
