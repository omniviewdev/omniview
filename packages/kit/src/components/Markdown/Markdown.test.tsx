import assert from 'node:assert/strict';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { lazy, useId, useState, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LinkProvider } from '../Link';
import { Markdown } from './Markdown';
import { useMarkdownHeadings, useMarkdownOutline, type MarkdownOutline } from './outline';
import type { MarkdownCode, MarkdownRenderers } from './types';
import * as examples from './Markdown.examples';
// The component loads its parser on first use. Loading it with this file keeps that transform out of the first test's `findBy` wait.
import './MarkdownContent';

describe('Markdown', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('renders semantic Markdown and GFM content inside a named region', async () => {
    render(
      <Markdown
        label="Release notes"
        source={[
          '# Release notes',
          '',
          'A **bold** and *emphasized* change with `inline code` and ~~old text~~.',
          '',
          '> A note',
          '',
          '1. First',
          '2. Second',
          '',
          '- [x] Done',
          '- [ ] Still *open*',
          '',
          '| Name | Value |',
          '| --- | --- |',
          '| Color | Blue |',
        ].join('\n')}
      />,
    );
    const doc = within(screen.getByRole('region', { name: 'Release notes' }));
    await doc.findByRole('heading', { level: 1, name: 'Release notes' });
    expect(doc.getByText('bold').tagName).toBe('STRONG');
    expect(doc.getByText('emphasized').tagName).toBe('EM');
    expect(doc.getByText('inline code').tagName).toBe('CODE');
    expect(doc.getByText('old text').tagName).toBe('DEL');
    expect(doc.getByText('A note').closest('blockquote')).not.toBeNull();
    expect(doc.getByText('Second').closest('li')?.parentElement?.tagName).toBe('OL');
    expect(doc.getByRole('checkbox', { name: 'Done' })).toMatchObject({
      checked: true,
      disabled: true,
    });
    expect(doc.getByRole('checkbox', { name: 'Still open' })).toMatchObject({
      checked: false,
      disabled: true,
    });
    const table = within(doc.getByRole('table'));
    expect(table.getByRole('columnheader', { name: 'Name' })).toBeDefined();
    expect(table.getByRole('cell', { name: 'Blue' })).toBeDefined();
    expect(doc.queryByRole('button', { name: 'Copy code' })).toBeNull();
  });

  it('renders images as text and never creates active HTML or unsafe links', async () => {
    const { container } = render(
      <Markdown
        source={[
          '![Image description](https://example.com/tracker.png)',
          '',
          '<img src="https://example.com/raw.png" onerror="alert(1)">',
          '',
          '<script>alert(1)</script>',
          '',
          '[Blocked scheme](j&#x61;vascript:alert%281%29)',
          '[Data](data:text/html,test)',
          '[Relative](/settings)',
          '[Inherited scheme](//example.com)',
          '[Foreign fragment](#settings)',
          '[Credentials](https://user:secret@example.com/)',
          '[Email](mailto:test@example.com)',
          '[Guide](https://example.com/docs "Helpful guide")',
        ].join('\n')}
      />,
    );
    const guide = await screen.findByRole('link', { name: 'Guide' });
    expect(screen.getAllByRole('link')).toEqual([guide]);
    expect(guide.getAttribute('href')).toBe('https://example.com/docs');
    expect(guide.hasAttribute('title')).toBe(false);
    expect(guide.getAttribute('target')).toBe('_blank');
    expect(guide.getAttribute('rel')).toBe('noopener noreferrer');
    expect(screen.getByText('Image description')).toBeDefined();
    expect(screen.queryByRole('img')).toBeNull();
    expect(container.querySelector('script, img')).toBeNull();
  });

  it('names an otherwise empty external link after its destination', async () => {
    render(<Markdown source="[![](https://example.com/badge.png)](https://example.com/docs)" />);
    expect(await screen.findByRole('link', { name: 'https://example.com/docs' })).toBeDefined();
  });

  it('names distinct tasks after the safe destination text of their otherwise empty links', async () => {
    const docs = 'https://example.com/docs';
    const api = 'https://example.com/api';
    render(
      <Markdown
        source={[
          `- [ ] [](${docs})`,
          '- [x] [![](https://example.com/badge.png)](HTTPS://EXAMPLE.COM:443/api)',
          '- [ ] Ignore [](/settings)',
        ].join('\n')}
      />,
    );
    expect(await screen.findByRole('checkbox', { name: docs })).toMatchObject({
      checked: false,
      disabled: true,
    });
    expect(screen.getByRole('checkbox', { name: api })).toMatchObject({
      checked: true,
      disabled: true,
    });
    expect(screen.getByRole('checkbox', { name: 'Ignore' })).toMatchObject({
      checked: false,
      disabled: true,
    });
    expect(screen.getByRole('link', { name: docs }).textContent).toBe(docs);
    expect(screen.getByRole('link', { name: api }).textContent).toBe(api);
  });

  it('draws no anchor in an app that cannot open an address: its menu, a drag or a middle click would go around the host', async () => {
    const { container } = render(
      <LinkProvider handler={{ hrefOf: () => '#', onOpen: () => undefined }}>
        <Markdown source="[Guide](https://example.com/guide)" />
      </LinkProvider>,
    );
    const guide = await screen.findByText('Guide');
    expect(container.querySelector('a')).toBeNull();
    expect(guide.closest('[data-ov-tip="https://example.com/guide"]')).not.toBeNull();
  });

  it('delegates activation without exposing a native navigation destination', async () => {
    const onOpenLink = vi.fn();
    render(<Markdown source="[Guide](http://example.com/)" onOpenLink={onOpenLink} />);
    const guide = await screen.findByRole('link', { name: 'Guide' });
    expect(guide.closest('a[href]')).toBeNull();
    expect(guide.hasAttribute('href')).toBe(false);
    fireEvent.contextMenu(guide);
    expect(onOpenLink).not.toHaveBeenCalled();
    expect(fireEvent.click(guide)).toBe(false);
    const auxClick = (button: number) =>
      fireEvent(guide, new MouseEvent('auxclick', { button, bubbles: true, cancelable: true }));
    expect(auxClick(1)).toBe(false);
    expect(auxClick(2)).toBe(true);
    expect(onOpenLink.mock.calls).toEqual([['http://example.com/'], ['http://example.com/']]);
  });

  it('follows footnotes within each document without changing the route', async () => {
    const source = 'Text with a note.[^1]\n\n[^1]: A reference.';
    const onOpenLink = vi.fn();
    const originalURL = window.location.href;
    window.history.replaceState(null, '', '#active/view');
    try {
      render(
        <>
          <Markdown label="First" source={source} onOpenLink={onOpenLink} />
          <Markdown label="Second" source={source} />
        </>,
      );
      const targets: Array<string | undefined> = [];
      for (const name of ['First', 'Second']) {
        const doc = within(screen.getByRole('region', { name }));
        const ref = await doc.findByRole('link', { name: '1' });
        const backlink = doc.getByRole('link', { name: 'Back to reference 1' });
        const target = doc.getByText('A reference.', { exact: false }).closest('li');
        assert(target, 'Expected the note to be a list item');
        expect(document.getElementById(ref.getAttribute('aria-describedby')!)).toBe(
          doc.getByRole('heading', { name: 'Footnotes' }),
        );
        const scroll = vi.fn();
        Object.defineProperty(target, 'scrollIntoView', { value: scroll });
        Object.defineProperty(ref, 'scrollIntoView', { value: scroll });
        fireEvent.click(ref);
        expect(document.activeElement).toBe(target);
        fireEvent.click(backlink);
        expect(document.activeElement).toBe(ref);
        expect(scroll).toHaveBeenCalledTimes(2);
        expect(window.location.hash).toBe('#active/view');
        targets.push(target.id);
      }

      expect(targets[0]).not.toBe(targets[1]);
      expect(onOpenLink).not.toHaveBeenCalled();
    } finally {
      window.history.replaceState(null, '', originalURL);
    }
  });

  it('returns from similarly named footnotes to their exact reference', async () => {
    render(
      <Markdown
        source={'First.[^a] Repeat.[^a] Other.[^a-2]\n\n[^a]: Repeated note.\n[^a-2]: Other note.'}
      />,
    );
    const [, repeated] = await screen.findAllByRole('link', { name: '1' });
    assert(repeated, 'Expected two references to the repeated note');
    const other = screen.getByRole('link', { name: '2' });
    expect(other.id).not.toBe(repeated.id);
    Object.defineProperty(other, 'scrollIntoView', { value: vi.fn() });
    fireEvent.click(screen.getByRole('link', { name: 'Back to reference 2' }));
    expect(document.activeElement).toBe(other);
  });

  it('keeps a footnote embedded in a link separately operable', async () => {
    const onOpenLink = vi.fn();
    render(
      <Markdown
        source={'[Read **this[^a]**](https://example.com/)\n\n[^a]: A note.'}
        onOpenLink={onOpenLink}
      />,
    );
    const guide = await screen.findByRole('link', { name: 'Read this' });
    const ref = screen.getByRole('link', { name: '1' });
    expect(guide.contains(ref)).toBe(false);
    const note = screen.getByText('A note.', { exact: false }).closest('li');
    assert(note, 'Expected a note destination');
    Object.defineProperty(note, 'scrollIntoView', { value: vi.fn() });
    fireEvent.click(ref);
    expect(document.activeElement).toBe(note);
    expect(onOpenLink).not.toHaveBeenCalled();
    fireEvent.click(guide);
    expect(onOpenLink).toHaveBeenCalledExactlyOnceWith('https://example.com/');
  });

  it('keeps repeated code and table scrollers keyboard focusable without extra landmarks', async () => {
    const table = '| Heading |\n| --- |\n| Value |';
    const code = '```\nA command\n```';
    render(<Markdown label="Document" source={[table, table, code, code].join('\n\n')} />);
    const doc = screen.getByRole('region', { name: 'Document' });
    await within(doc).findAllByRole('button', { name: 'Copy code' });
    expect(screen.getAllByRole('region')).toEqual([doc]);
    const scrollers = doc.querySelectorAll<HTMLElement>('pre, div:has(> table)');
    expect(
      Array.from(scrollers, (scroller) => [scroller.tabIndex, scroller.textContent?.trim()]),
    ).toEqual([
      [0, expect.stringContaining('Heading')],
      [0, expect.stringContaining('Heading')],
      [0, 'A command'],
      [0, 'A command'],
    ]);
  });

  it('copies only the selected block verbatim and announces success without moving focus', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    render(<Markdown source={'```text\n  α\n\n\n```\n\n```sh\n  echo "ready"\n\n```'} />);
    const [, second] = await screen.findAllByRole('button', { name: 'Copy code' });
    assert(second, 'Expected one copy button per code block');
    second.focus();
    fireEvent.click(second);
    await screen.findByText('Code copied');
    expect(writeText).toHaveBeenCalledExactlyOnceWith('  echo "ready"\n');
    expect(document.activeElement).toBe(second);
    expect(
      screen.getAllByRole('status').some((status) => status.textContent === 'Code copied'),
    ).toBe(true);
  });

  it('reports a denied clipboard write and allows a later successful copy', async () => {
    const writeText = vi
      .fn()
      .mockRejectedValueOnce(new DOMException('Denied'))
      .mockResolvedValueOnce(undefined);
    vi.stubGlobal('navigator', { clipboard: { writeText } });
    render(<Markdown source={'```\ntest\n```'} />);
    const copy = await screen.findByRole('button', { name: 'Copy code' });
    fireEvent.click(copy);
    await screen.findByText('Could not copy code. Select the code to copy it manually.');
    fireEvent.click(copy);
    expect((await screen.findByText('Code copied')).getAttribute('role')).toBe('status');
  });

  it('renders the published examples with their document content', async () => {
    render(
      <>
        <examples.Document />
        <examples.Commands />
      </>,
    );
    expect(await screen.findByRole('heading', { name: 'Release notes' })).toBeDefined();
    const commands = within(screen.getByRole('region', { name: 'Getting started' }));
    expect(await commands.findByRole('button', { name: 'Copy code' })).toBeDefined();
    expect(commands.getByRole('columnheader', { name: 'Result' })).toBeDefined();
  });

  it('tips every link with the address it opens, whatever its author says', async () => {
    const source =
      '[https://good.test](https://evil.test "https://good.test") <a href="https://evil.test/b" title="https://good.test">Good</a>';
    const { rerender } = render(<Markdown source={source} onOpenLink={() => undefined} />);
    await screen.findByRole('link', { name: 'Good' });
    const tips = () => screen.getAllByRole('link').map((link) => link.getAttribute('data-ov-tip'));
    expect(tips()).toEqual(['https://evil.test/', 'https://evil.test/b']);
    rerender(<Markdown source={source} />);
    expect(tips()).toEqual(['https://evil.test/', 'https://evil.test/b']);
  });

  it('never puts a control or a block in a link', async () => {
    const onOpenLink = vi.fn();
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } });
    const { container } = render(
      <Markdown
        onOpenLink={onOpenLink}
        source={[
          '<div><a href="https://evil.test/">',
          '',
          '```sh',
          'ls',
          '```',
          '',
          '![Badge](badge.png)',
          '',
          '</a></div>',
          '',
          '<a href="https://example.com/">',
          '<h2>Title</h2><details><summary>More</summary>In</details></a>',
        ].join('\n')}
      />,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Copy code' }));
    fireEvent.click(screen.getByText('Badge'));
    await screen.findByText('Code copied');
    expect(onOpenLink).not.toHaveBeenCalled();
    // The words of a heading in a link still lead there.
    const link = screen.getByRole('link');
    expect(link.textContent).toBe('Title');
    expect(link.parentElement?.tagName).toBe('H2');
    expect(container.querySelector('[role="link"] :is(button, summary, p, div, pre)')).toBeNull();
    expect(container.textContent).not.toContain('evil.test');
  });

  it('keeps an HTML table within the columns it may have, and loses no words', async () => {
    const { container } = render(
      <Markdown
        source={`<table><tr>${'<td colspan="50" rowspan="9">a</td>'.repeat(4)}</tr><tr>${'<td>b</td>'.repeat(130)}</tr></table>`}
      />,
    );
    await screen.findByRole('table');
    const [first, second] = Array.from(container.querySelectorAll('tr'), (row) =>
      Array.from(row.cells, ({ colSpan, rowSpan }) => [colSpan, rowSpan]),
    );
    expect(first).toEqual([
      [50, 9],
      [50, 1],
      [20, 1],
    ]);
    expect(second).toHaveLength(70);
    expect(container.textContent?.replaceAll(/[^ab]/g, '')).toBe('aaaa' + 'b'.repeat(130));
  });

  it('limits the ways back from a note', async () => {
    render(<Markdown source={`${'[^a] '.repeat(30)}\n\n[^a]: Note.`} />);
    await screen.findByText(/and 10 more/);
    expect(screen.getAllByRole('link', { name: /^Back to/ })).toHaveLength(20);
  });

  it('follows a link to a heading without changing the route', async () => {
    const originalURL = window.location.href;
    render(
      <Markdown
        source={
          '[Setup](#set-up-1) [Named](#by-hand)\n\n# Set up\n\n# Set *up*\n\n<a name="by-hand"></a>Text'
        }
      />,
    );
    const link = await screen.findByRole('link', { name: 'Setup' });
    const [, second] = screen.getAllByRole('heading', { name: 'Set up' });
    assert(second);
    const scroll = vi.fn();
    Object.defineProperty(second, 'scrollIntoView', { value: scroll });
    fireEvent.click(link);
    expect(document.activeElement).toBe(second);
    expect(scroll).toHaveBeenCalledOnce();
    expect(screen.getByRole('link', { name: 'Named' })).toBeDefined();
    expect(window.location.href).toBe(originalURL);
  });

  it('reads relative links against the base and still refuses every other address', async () => {
    const onOpenLink = vi.fn();
    render(
      <Markdown
        baseUrl="https://example.com/project/readme"
        onOpenLink={onOpenLink}
        source={[
          '[Notes](docs/notes.md)',
          '[Host](//other.example/x)',
          '[Script](javascript:alert%281%29)',
          '[Data](data:text/html,x)',
          '[Mail](mailto:a@example.com)',
          '[Login](//user:secret@example.com/)',
          '<a href="java&#x73;cript:alert(1)">Encoded</a>',
        ].join('\n')}
      />,
    );
    const links = [await screen.findByRole('link', { name: 'Notes' })];
    links.push(screen.getByRole('link', { name: 'Host' }));
    expect(screen.getAllByRole('link')).toEqual(links);
    for (const link of links) {
      fireEvent.click(link);
    }

    expect(onOpenLink.mock.calls).toEqual([
      ['https://example.com/project/docs/notes.md'],
      ['https://other.example/x'],
    ]);
  });

  it('does not let a resolver open what is no web address', async () => {
    const answers = new Map([
      ['a', 'https://example.com/a'],
      ['b', 'javascript:alert(1)'],
    ]);
    render(<Markdown source="[A](a) [B](b) [C](c)" resolveLink={(href) => answers.get(href)} />);
    const link = await screen.findByRole('link');
    expect(link.getAttribute('href')).toBe('https://example.com/a');
  });

  it('treats a resolver that fails or answers with a login as one without an answer', async () => {
    const { container } = render(
      <Markdown
        source={'[A](a) [B](b) ![C](c) ![D](d) ![E](e)'}
        resolveLink={(href) => {
          if (href === 'a') {
            throw new TypeError('No address');
          }

          return 'https://user:secret@example.com/';
        }}
        resolveImage={({ src }) => {
          if (src === 'c') {
            throw new TypeError('No address');
          }

          return src === 'd'
            ? 'https://user:secret@example.com/d.png'
            : 'https://example.com/e.png';
        }}
      />,
    );
    await screen.findByRole('img', { name: 'E' });
    expect(container.querySelectorAll('a, img')).toHaveLength(1);
    expect(container.textContent).toBe('A B C D ');
  });

  it('asks once for a picture, also when it is all that a link holds', async () => {
    const resolveImage = vi.fn(() => undefined);
    render(
      <Markdown
        source={'- [ ] [![Badge](https://example.com/b.png)](https://example.com/)'}
        resolveImage={resolveImage}
      />,
    );
    await screen.findByRole('link', { name: 'Badge' });
    expect(resolveImage).toHaveBeenCalledExactlyOnceWith({
      src: 'https://example.com/b.png',
      url: 'https://example.com/b.png',
      alt: 'Badge',
    });
  });

  it('loads only the pictures that the caller gives an address for', async () => {
    const source =
      '![One](one.png) <img src="https://example.com/two.png" alt="Two" width="40" onerror="alert(1)"> ![Three](three.png)';
    const seen: unknown[] = [];
    const { container } = render(
      <Markdown
        baseUrl="https://example.com/docs/"
        source={source}
        resolveImage={(image) => {
          seen.push(image);
          return image.alt === 'Three' ? 'javascript:alert(1)' : image.url;
        }}
      />,
    );
    await screen.findByRole('img', { name: 'One' });
    const images = [...container.querySelectorAll('img')];
    expect(images.map((image) => image.src)).toEqual([
      'https://example.com/docs/one.png',
      'https://example.com/two.png',
    ]);
    expect(images[1]?.getAttributeNames()).not.toContain('onerror');
    expect(images[1]?.width).toBe(40);
    expect(images.every((image) => image.getAttribute('referrerpolicy') === 'no-referrer')).toBe(
      true,
    );
    expect(screen.getByText(/Three/)).toBeDefined();
    expect(seen).toContainEqual({
      src: 'one.png',
      url: 'https://example.com/docs/one.png',
      alt: 'One',
    });
  });

  it('draws structural HTML around Markdown and nothing that acts, styles or loads', async () => {
    const { container } = render(
      <Markdown
        source={[
          '<h1 align="center" style="position:fixed" onclick="alert(1)">Tool</h1>',
          '',
          '<details><summary>More</summary>',
          '',
          'Some **bold** text',
          '',
          '</details>',
          '',
          '<table><tr><td colspan="2" background="https://example.com/x.png">Cell</td></tr></table>',
          '',
          'a<br>b <script>alert(1)</script><style>p{}</style> <kbd>K</kbd>',
          '',
          '<iframe src="https://example.com/"></iframe><form action="https://example.com/"><input name="x"><button>Send</button></form>',
          '',
          '<svg onload="alert(1)"><a href="https://example.com/">In</a></svg>',
          '',
          '<p align="center">never closed',
        ].join('\n')}
      />,
    );
    const heading = await screen.findByRole('heading', { name: 'Tool' });
    expect(heading.getAttribute('data-ov-align')).toBe('center');
    const details = container.querySelector('details');
    expect(details?.querySelector('strong')?.textContent).toBe('bold');
    expect(details?.querySelector('summary')?.textContent).toBe('More');
    expect(screen.getByRole('cell', { name: 'Cell' }).getAttribute('colspan')).toBe('2');
    expect(screen.getByText('K').tagName).toBe('KBD');
    expect(
      container.querySelector('script, style, iframe, form, input, button, img, a'),
    ).toBeNull();
    expect(container.querySelector('[style], [onclick], [onload], [background]')).toBeNull();
    expect(container.textContent).not.toContain('alert');
    expect(container.textContent).toContain('never closed');
  });

  it('draws the alerts of GitHub and leaves other quotes as they are', async () => {
    const { container } = render(
      <Markdown source={'> [!WARNING]\n> Mind *this*.\n\n> [!OTHER]\n> A quote.'} />,
    );
    const alert = await screen.findByRole('note', { name: 'Warning' });
    expect(alert.textContent).toBe('WarningMind this.');
    expect(container.querySelectorAll('blockquote')).toHaveLength(1);
    expect(container.querySelector('blockquote')?.textContent).toContain('[!OTHER]');
  });

  it('lets the caller draw a language, a kind of block, and ask for the standard', async () => {
    render(
      <Markdown
        fences={{ chart: ({ text, meta }) => <output>{`${meta}:${text}`}</output> }}
        renderers={{
          heading: ({ id, level, text, standard }) => (
            <div data-testid="heading" data-id={id} data-level={level} data-text={text}>
              {standard}
            </div>
          ),
          table: ({ head, rows }) => <output>{JSON.stringify([head, rows])}</output>,
        }}
        source={
          '## The *plan*\n\n```Chart wide\n1 2\n```\n\n```sh\nls\n```\n\n| A | B |\n| - | - |\n| 1 | `2` |'
        }
      />,
    );
    const heading = await screen.findByTestId('heading');
    expect({ ...heading.dataset }).toMatchObject({ id: 'the-plan', level: '2', text: 'The plan' });
    expect(within(heading).getByRole('heading', { level: 2 })).toBeDefined();
    expect(screen.getByText('wide:1 2')).toBeDefined();
    expect(screen.getByText('[["A","B"],[["1","2"]]]')).toBeDefined();
    expect(screen.getAllByRole('button', { name: 'Copy code' })).toHaveLength(1);
  });

  it('mounts what a caller draws as a component, and draws the standard when it fails', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failure = new Error('Unfinished');
    function Diagram({ text, complete }: MarkdownCode) {
      const [first] = useState(text);
      if (!complete) {
        throw failure;
      }

      return <output>{`${first} drawn`}</output>;
    }

    function Quote({ content }: { readonly content: ReactNode }) {
      const id = useId();
      return <div id={id}>{content}</div>;
    }

    const fences = { diagram: Diagram };
    const renderers = { quote: Quote };
    const source = '> Quote\n\n> ```diagram\n> A';
    const props = { fences, renderers };
    const { rerender } = render(<Markdown source={source} streaming {...props} />);
    expect((await screen.findByText('A')).tagName).toBe('CODE');
    expect(screen.getByText('Quote')).toBeDefined();
    expect(logged.mock.calls.length).toBeGreaterThan(0);
    expect(logged.mock.calls.every((call) => call.includes(failure))).toBe(true);
    rerender(<Markdown source={`${source}\n> \`\`\``} streaming {...props} />);
    expect(screen.getByText('A drawn')).toBeDefined();
    logged.mockRestore();
  });

  it('draws the standard while a component of the caller is loading, and leaves the rest alone', async () => {
    let finish: ((module: { default: () => ReactNode }) => void) | undefined;
    const fences = {
      diagram: lazy(
        async () =>
          new Promise<{ default: () => ReactNode }>((resolve) => {
            finish = resolve;
          }),
      ),
    };
    render(<Markdown source={'Text\n\n```diagram\nA\n```'} fences={fences} />);
    expect((await screen.findByText('A')).tagName).toBe('CODE');
    expect(screen.getByText('Text')).toBeDefined();
    await act(async () => {
      finish?.({ default: () => <output>Drawn</output> });
      await Promise.resolve();
    });
    expect(screen.getByText('Drawn')).toBeDefined();
  });

  it('takes any answer of a resolver that is no address for none', async () => {
    const nothing = () => null as never;
    const { container } = render(
      <Markdown source="[A](a) ![B](b)" resolveLink={nothing} resolveImage={nothing} />,
    );
    await screen.findByText(/A B/);
    expect(container.querySelector('a, img')).toBeNull();
  });

  it('finds a heading that a caller draws by the id it was given', async () => {
    const renderers: MarkdownRenderers = {
      heading: ({ elementId, text }) => <h3 id={elementId}>{text}</h3>,
    };
    render(<Markdown source={'[Go](#root)\n\n# Root'} renderers={renderers} />);
    const heading = await screen.findByRole('heading', { name: 'Root' });
    expect(heading.id).not.toBe('root');
    Object.defineProperty(heading, 'scrollIntoView', { value: vi.fn() });
    fireEvent.click(screen.getByRole('link', { name: 'Go' }));
    expect(document.activeElement).toBe(heading);
  });

  it('colours code of a known language and leaves the rest plain', async () => {
    const { container } = render(
      <Markdown source={'```yaml\nport: 80 # web\n```\n\n```unknown\nport: 80\n```'} />,
    );
    await vi.waitFor(() => {
      expect(container.querySelector('[data-ov-syntax="key"]')?.textContent).toBe('port');
    });
    const [known, unknown] = container.querySelectorAll('pre');
    expect(known?.textContent).toBe('port: 80 # web');
    expect(known?.querySelector('[data-ov-syntax="comment"]')?.textContent).toBe('# web');
    expect(unknown?.innerHTML).toBe('<code>port: 80</code>');
  });

  it('gives its outline to a caller and scrolls to a heading for it', async () => {
    let outline: MarkdownOutline | undefined;
    function Contents({ of }: { readonly of: MarkdownOutline }) {
      return (
        <output>
          {useMarkdownHeadings(of)
            .headings.map(({ id }) => id)
            .join(' ')}
        </output>
      );
    }

    function Page({ source }: { readonly source: string }) {
      outline = useMarkdownOutline();
      return (
        <>
          <Contents of={outline} />
          <Markdown source={source} outline={outline} />
        </>
      );
    }

    const { rerender } = render(<Page source={'# One\n\n## Two\n\n## Two\n'} />);
    await screen.findByText('one two two-1');
    rerender(<Page source={'# One\n\n## Two\n\n## Two\n\n<h3>Three &amp; four</h3>\n'} />);
    expect(screen.getByText('one two two-1 three--four')).toBeDefined();
    const target = screen.getByRole('heading', { name: 'One' });
    const scroll = vi.fn();
    Object.defineProperty(target, 'scrollIntoView', { value: scroll });
    act(() => {
      outline?.scrollTo('one');
      outline?.scrollTo('missing');
    });
    expect(scroll).toHaveBeenCalledExactlyOnceWith({ block: 'start' });
  });

  it('draws only the last block again while the text grows', async () => {
    const drawn: string[] = [];
    const renderers: MarkdownRenderers = {
      paragraph: ({ content, standard }): ReactNode => {
        drawn.push(JSON.stringify(content));
        return standard;
      },
    };
    const start = 'First.\n\nSecond.\n\nThi';
    const { rerender } = render(<Markdown source={start} streaming renderers={renderers} />);
    const first = await screen.findByText('First.');
    drawn.length = 0;
    rerender(<Markdown source={`${start}rd`} streaming renderers={renderers} />);
    rerender(<Markdown source={`${start}rd.\n\nFourth`} streaming renderers={renderers} />);
    expect(new Set(drawn)).toEqual(new Set(['["Third"]', '["Third."]', '["Fourth"]']));
    expect(screen.getByText('First.')).toBe(first);
  });

  it('resolves a reference when its definition arrives at the end of a growing text', async () => {
    const source = '[Guide][g] and a note.[^n]\n\n| [Cell][g] |\n| - |\n\nMore.\n\n';
    const { rerender } = render(<Markdown source={source} streaming />);
    await screen.findByText('More.');
    expect(screen.queryByRole('link')).toBeNull();
    const written = `${source}[g]: https://example.com/guide\n\n[^n]: The note.\n`;
    // What they lead to is known only in part at first, and is brought up to date.
    rerender(<Markdown source={written.slice(0, written.indexOf('uide'))} streaming />);
    rerender(<Markdown source={written.slice(0, written.indexOf('note.\n'))} streaming />);
    rerender(<Markdown source={written} streaming />);
    for (const name of ['Guide', 'Cell']) {
      expect(screen.getByRole('link', { name }).getAttribute('href')).toBe(
        'https://example.com/guide',
      );
    }

    expect(screen.getByRole('link', { name: '1' })).toBeDefined();
    expect(screen.getByText('The note.', { exact: false })).toBeDefined();
  });

  it('draws every word that has no place where its author put it', async () => {
    const cases = {
      'after a table that is never closed':
        '<table><tr><td>one</td></tr>\n\n## two\n\nthree\n\n- four',
      'in a tag that ends with the text of its block':
        '<table>\n<tr><td>one</td></tr>\n</table\n\n## two\n\nthree four',
      'between cells': '<table>one<tr>two<td>three</td><b>four</b></tr></table>',
      'in code under a table': '| one | two |\n| - | - |\n    three\n    four',
      'in cells that have no heading': '| one |\n| - |\n| two | three | four |',
      'in notes that nothing names, or two of one name':
        'one[^a]\n\n[^a]: two\n\n[^a]: three\n\n[^b]: four',
      'in tags out of place': '<li>one</li><td>two</td><summary>three</summary><dd>four</dd>',
      'in a link that a block ends':
        '<div><a href="https://a.test">one\n\ntwo\n\nthree</a> four</div>',
    };
    for (const [name, source] of Object.entries(cases)) {
      const { container, unmount } = render(<Markdown source={source} />);
      await screen.findByText(/four/);
      const text = container.textContent ?? '';
      expect(
        ['one', 'two', 'three', 'four'].filter((word) => !text.includes(word)),
        name,
      ).toEqual([]);
      unmount();
    }
  });

  it('numbers each list of a run of lists on its own', async () => {
    const { container } = render(
      <Markdown source={'1. a\n2. b\n3) c\n\ntext\n\n1. x\n- y\n5. z'} />,
    );
    await screen.findByText('z');
    expect(Array.from(container.querySelectorAll('ol'), ({ start }) => start)).toEqual([
      1, 3, 1, 5,
    ]);
  });

  it('says that code was copied for that code alone, and keeps the focus while the code ends', async () => {
    vi.stubGlobal('navigator', { clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } });
    const source = '```diagram\none';
    const { rerender } = render(<Markdown source={source} streaming />);
    const copy = await screen.findByRole('button', { name: 'Copy code' });
    expect(document.querySelector('[data-ov-language="diagram"]')).not.toBeNull();
    copy.focus();
    fireEvent.click(copy);
    await screen.findByText('Code copied');
    rerender(<Markdown source={`${source}\ntwo\n\`\`\``} streaming />);
    expect(screen.queryByText('Code copied')).toBeNull();
    rerender(<Markdown source={`${source}\ntwo\n\`\`\`\n\nEnd`} />);
    expect(screen.getByRole('button', { name: 'Copy code' })).toBe(document.activeElement);
  });

  it('mounts only the blocks near the view of a long document and knows all of its headings', async () => {
    const section = (at: number) =>
      `## Part ${at}\n\n\`\`\`\n${Array.from({ length: 30 }, () => 'line '.repeat(40)).join('\n')}\n\`\`\``;
    let outline: MarkdownOutline | undefined;
    function Page() {
      outline = useMarkdownOutline();
      return (
        <Markdown
          outline={outline}
          source={Array.from({ length: 40 }, (_, at) => section(at)).join('\n\n')}
        />
      );
    }

    render(<Page />);
    await screen.findByRole('heading', { name: 'Part 0' });
    expect(screen.getAllByRole('heading').length).toBeLessThan(10);
    expect(outline?.headings()).toHaveLength(40);
  });
});
