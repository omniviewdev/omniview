import assert from 'node:assert/strict';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Markdown } from './Markdown';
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
});
