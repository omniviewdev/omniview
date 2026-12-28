import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ExternalLink } from '.';
import { LinkProvider, type ExternalOpening } from '../Link';
import { Markdown } from '../Markdown';
import { MenuHost } from '../Menu';

afterEach(cleanup);

function draw(content: React.ReactNode, answer: ExternalOpening | Error | null = { ok: true }) {
  const external = vi.fn(async (_address: string) =>
    answer instanceof Error ? Promise.reject(answer) : answer!,
  );
  render(
    <MenuHost>
      <LinkProvider
        handler={{
          hrefOf: () => '#',
          onOpen: () => undefined,
          ...(answer === null ? {} : { external }),
        }}
      >
        {content}
      </LinkProvider>
    </MenuHost>,
  );
  return external;
}

const link = () => screen.getByRole('link');

describe('ExternalLink', () => {
  it('shows the host beside its words and opens the address by a click, a middle click and nothing else', () => {
    const external = draw(
      <ExternalLink address="https://docs.example.com:8443/guide?a=1">Guide</ExternalLink>,
    );
    expect(link().textContent).toBe('Guide docs.example.com:8443');
    expect(link().dataset.ovTip).toBe('https://docs.example.com:8443/guide?a=1');
    fireEvent.click(link());
    fireEvent(link(), new MouseEvent('auxclick', { button: 1, bubbles: true, cancelable: true }));
    fireEvent(link(), new MouseEvent('auxclick', { button: 2, bubbles: true, cancelable: true }));
    expect(external.mock.calls).toEqual([
      ['https://docs.example.com:8443/guide?a=1'],
      ['https://docs.example.com:8443/guide?a=1'],
    ]);
    expect(document.querySelector('a')).toBeNull();
  });

  it('opens once for a key that is held and for a double click', () => {
    const external = draw(<ExternalLink address="https://example.com/">Guide</ExternalLink>);
    // A button clicks for a keydown of Enter that nobody prevents, and again for each repeat.
    const enter = (repeat: boolean) =>
      fireEvent.keyDown(link(), { key: 'Enter', repeat }) && fireEvent.click(link(), { detail: 0 });
    enter(false);
    enter(true);
    enter(true);
    expect(external).toHaveBeenCalledTimes(1);
    fireEvent.click(link(), { detail: 1 });
    fireEvent.click(link(), { detail: 2 });
    expect(external).toHaveBeenCalledTimes(2);
  });

  it('writes the characters that no opener takes as a browser may, in what it shows and in what it opens', () => {
    const external = draw(<ExternalLink address="https://example.com/a;b|c?d=$1`" />);
    expect(link().textContent).toBe('https://example.com/a%3Bb%7Cc?d=%241%60');
    fireEvent.click(link());
    expect(external).toHaveBeenCalledExactlyOnceWith('https://example.com/a%3Bb%7Cc?d=%241%60');
  });

  it('is the address where it has no words, and does not repeat a host that is its words', () => {
    draw(
      <>
        <ExternalLink address="https://example.com/a" />
        <ExternalLink address="https://example.com/b">example.com</ExternalLink>
      </>,
    );
    expect(screen.getAllByRole('link').map((each) => each.textContent)).toEqual([
      'https://example.com/a',
      'example.com',
    ]);
  });

  it('shows and opens a look-alike in its ASCII form, whatever its words say', () => {
    const external = draw(
      <ExternalLink address={'https://ex\u0430mple.test/'}>example.com</ExternalLink>,
    );
    expect(link().textContent).toBe('example.com xn--exmple-4nf.test');
    fireEvent.click(link());
    expect(external).toHaveBeenCalledExactlyOnceWith('https://xn--exmple-4nf.test/');
  });

  it('keeps the direction of its words from the host', () => {
    draw(<ExternalLink address="https://evil.test/">{'\u202Etset.elpmaxe'}</ExternalLink>);
    expect(link().querySelector('bdi')?.textContent).toBe('\u202Etset.elpmaxe');
    expect(link().querySelector('[data-ov-part="host"]')?.textContent).toBe('evil.test');
  });

  it.each([
    'javascript:alert(1)',
    'file:///etc/passwd',
    'vscode://file/x',
    'https://bank.test@evil.test/',
    'https://',
    '/settings',
  ])('is text for %s', (address) => {
    draw(<ExternalLink address={address}>Open</ExternalLink>);
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByText('Open')).not.toBeNull();
  });

  it.each([
    [{ ok: false, reason: 'own-server' }, 'The address is this app'],
    [{ ok: false, reason: 'constructor' }, 'The browser did not open'],
    [new Error('gone'), 'The browser did not open'],
  ] as const)('says beside itself why it did not open', async (answer, words) => {
    draw(<ExternalLink address="https://example.com/">Guide</ExternalLink>, answer);
    fireEvent.click(link());
    expect((await screen.findByText(words)).getAttribute('role')).toBe('status');
  });

  it('copies the address from its menu, also where nothing can open it', async () => {
    const write = vi.fn(async () => undefined);
    vi.stubGlobal(
      'navigator',
      Object.create(navigator, { clipboard: { value: { writeText: write } } }),
    );
    try {
      draw(<ExternalLink address="https://example.com/a">Guide</ExternalLink>, null);
      expect(screen.queryByRole('link')).toBeNull();
      fireEvent.contextMenu(screen.getByText('Guide'));
      expect(screen.queryByRole('menuitem', { name: 'Open in browser' })).toBeNull();
      fireEvent.click(screen.getByRole('menuitem', { name: 'Copy address' }));
      await screen.findByText('Address copied');
      expect(write).toHaveBeenCalledExactlyOnceWith('https://example.com/a');
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

it("is the link of a Markdown document where the host opens addresses, and the author's title does not stand for the address", async () => {
  const external = draw(<Markdown source={'[Guide](https://evil.test/x "https://good.test")'} />);
  const guide = await screen.findByRole('link', { name: 'Guide evil.test' });
  expect(guide.dataset.ovTip).toBe('https://evil.test/x');
  fireEvent.click(guide);
  expect(external).toHaveBeenCalledExactlyOnceWith('https://evil.test/x');
});
