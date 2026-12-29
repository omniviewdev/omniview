import { act, cleanup, render } from '@testing-library/react';
import { fromMarkdown } from 'mdast-util-from-markdown';
import type * as Parser from 'mdast-util-from-markdown';
import { afterEach, expect, it, vi } from 'vitest';
import type * as Limits from './engine/limits';
import { MOST_TIMES, SPARE } from './engine/limits';
import { page } from './engine/page';
import { DocumentParser, type Parsed } from './engine/parser';
import { Markdown } from './Markdown';
import './MarkdownContent';

vi.mock('mdast-util-from-markdown', async (load) => {
  const parser = await load<typeof Parser>();
  return { ...parser, fromMarkdown: vi.fn(parser.fromMarkdown) };
});
// The guess says that nothing is drawn, and little is allowed.
vi.mock('./engine/elements', () => ({ elementsOf: () => 0 }));
vi.mock('./engine/limits', async (load) => ({
  ...(await load<typeof Limits>()),
  MOST_ELEMENTS: 1000,
  FEWEST_WINDOWED: 100,
  MOST_IN_SLICE: 200,
  MOST_DRAWN_AT_ONCE: 20_000,
}));

afterEach(cleanup);

const TIME = async (ms: number) =>
  new Promise((resolve) => {
    setTimeout(resolve, ms);
  });

/** Until nothing changes any more. */
async function quiet(container: HTMLElement) {
  let last = '';
  for (let still = 0; still < 4;) {
    await act(async () => TIME(5));
    still = container.innerHTML === last ? still + 1 : 0;
    last = container.innerHTML;
  }
}

const isWindowed = (part: Element | null | undefined) =>
  part?.querySelector('[data-ov-windowed]') !== null;
const parsedSince = () =>
  vi.mocked(fromMarkdown).mock.calls.reduce((sum, [text]) => sum + String(text).length, 0);
const words = `${'*a* '.repeat(20)}\n\n`;

it('counts what is really drawn, and stops to mount a document that has more of it than was guessed', async () => {
  const { container, rerender } = render(<Markdown source={words.repeat(400)} />);
  await quiet(container);
  expect(isWindowed(container)).toBe(true);
  expect(container.querySelectorAll('em').length).toBeLessThan(1500);
  // Another text is counted anew, and is mounted whole in a few steps.
  const short = words.repeat(40);
  rerender(<Markdown source={short} />);
  await quiet(container);
  expect(isWindowed(container)).toBe(false);
  expect(container.querySelectorAll('em')).toHaveLength(800);
  rerender(<Markdown streaming source={short + words.repeat(20)} />);
  await quiet(container);
  expect(isWindowed(container)).toBe(true);
});

it('counts what all parts of a page draw, and takes back what one leaves', async () => {
  const part = (key: string) => <Markdown key={key} label={key} source={words.repeat(30)} />;
  const small = <Markdown key="small" source="*a*" />;
  const { container, rerender } = render([part('a'), part('b'), small]);
  await quiet(container);
  const parts = [...container.querySelectorAll('section')];
  expect(parts.map(isWindowed)).toEqual([false, true, false]);
  rerender([part('b')]);
  rerender([part('c')]);
  await quiet(container);
  expect(isWindowed(container)).toBe(false);
  expect(container.querySelectorAll('em')).toHaveLength(600);
});

it('parses in later steps what does not fit in one, for every part of the page', async () => {
  const source = '*a* [b][c]\n\n'.repeat(30) + '[c]: //d.e';
  const { container } = render([1, 2, 3, 4].map((key) => <Markdown key={key} source={source} />));
  await quiet(container);
  expect(container.querySelectorAll('em')).toHaveLength(120);
  expect(container.querySelector('pre')).toBeNull();
  expect(container.textContent).not.toContain('[');
});

it('waits for its turn as often as the page is busy', async () => {
  const { container, rerender } = render(<Markdown source="a" />);
  await quiet(container);
  let busy = 0;
  const room = vi.spyOn(page, 'hasRoomToRead').mockImplementation(() => (busy += 1) > 5);
  rerender(<Markdown source="b" />);
  expect(container.textContent).toBe('a');
  await quiet(container);
  await act(async () => TIME(50));
  expect(container.textContent).toBe('b');
  room.mockRestore();
});

it('parses no more than some times the length of a text, whatever is repeated with its parts', () => {
  const head = `|${'a'.repeat(4000)}|\n|-|\n`;
  const units = Array.from({ length: 800 }, () => ({
    kind: 'table' as const,
    text: `${head}b\n`,
    names: [],
    own: 2,
  }));
  const parser = new DocumentParser();
  const parsedOf = () => {
    vi.mocked(fromMarkdown).mockClear();
    let nodes: readonly Parsed[] = [];
    parser.whileReading(() => {
      nodes = parser.parse(units);
    });
    expect(nodes).toHaveLength(units.length);
    expect(nodes.at(-1)).toEqual([{ type: 'written', value: `${head}b\n` }]);
    return parsedSince();
  };

  const first = parsedOf();
  expect(first).toBeGreaterThan(SPARE / 2);
  expect(first).toBeLessThan(SPARE + units.length * 2 * MOST_TIMES);
  expect(parsedOf()).toBeLessThan(5000);
  parser.renew(100);
  expect(parsedOf()).toBeLessThan(5000 + 100 * MOST_TIMES);
  parser.renew();
  expect(parsedOf()).toBe(first);
});

it('parses a text again for names that are defined one by one only when it stands still', async () => {
  const names = Array.from({ length: 60 }, (_, at) => `n${at}`);
  const paragraph = `${names.map((name) => `[${name}]`).join(' ')} ${'word '.repeat(2500)}\n\n`;
  let source = paragraph.repeat(6);
  const { container, rerender } = render(<Markdown streaming source={source} />);
  await quiet(container);
  vi.mocked(fromMarkdown).mockClear();
  for (const name of names) {
    source += `[${name}]: https://a.b/${name}\n\n`;
    rerender(<Markdown streaming source={source} />);
    await act(async () => TIME(1));
  }

  expect(parsedSince()).toBeLessThan(SPARE + 60 * 40 * MOST_TIMES);
  await act(async () => TIME(600));
  await quiet(container);
  expect(container.querySelectorAll('a')).toHaveLength(container.querySelectorAll('p').length * 60);
});

it('draws the blocks of a region apart when the tags around them make too much of it', async () => {
  const some = `${'<p>c'.repeat(2000)}\n\n`;
  const { container } = render(
    <Markdown source={`<div>\n\n<a href="//b.c">x\n\n${some.repeat(5)}</div>\n\nend`} />,
  );
  await quiet(container);
  expect(container.querySelectorAll('p a').length).toBeLessThan(8000);
  expect(container.textContent).toContain('c');
});
