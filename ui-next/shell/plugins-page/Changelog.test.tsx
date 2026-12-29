import { fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Changelog } from './Changelog';
import { publishedRelease } from './core/testing';

const change = (id: string, more: Record<string, unknown> = {}) => ({
  id,
  kind: 'new',
  area: 'helm',
  title: `Title ${id}`,
  text: 'Its words.',
  ...more,
});
const sent = (changes: readonly unknown[], more: Record<string, unknown> = {}) =>
  JSON.stringify({
    schema: 'omniview.release/v1',
    version: '2.0.0',
    areas: { helm: { label: 'Helm', icon: 'package' }, lists: { label: 'Lists', icon: 'nope' } },
    changes,
    ...more,
  });
/** The card that a heading stands in. */
const card = (name: RegExp) =>
  within(
    screen
      .getByRole('heading', { level: 4, name })
      .closest<HTMLElement>('[data-ov-part="section-card"]')!,
  );
const show = (release: string | undefined) =>
  render(
    <Changelog
      releases={[publishedRelease('2.0.0', { changelog: '## In Markdown', release })]}
      installed={undefined}
      onOpenLink={undefined}
    />,
  );

describe('Changelog', () => {
  it('draws a release that came as data, without what is not for this person', () => {
    show(
      sent(
        [
          change('a', {
            media: { file: 'a.webp', width: 2, height: 1, bytes: 3, sha256: 'a'.repeat(64) },
            alt: 'A picture',
          }),
          change('b', { kind: 'fixed', area: 'lists' }),
          change('c', { audience: 'plugin-author' }),
        ],
        { headline: 'Charts first' },
      ),
    );
    expect(screen.getByText('Charts first')).toBeInTheDocument();
    const changes = card(/^Changes/);
    expect(changes.getAllByRole('listitem')).toHaveLength(2);
    expect(changes.getByText('Title b')).toBeInTheDocument();
    // Nobody has a plugin's pictures yet, so none is asked for.
    expect(screen.queryByRole('img', { name: 'A picture' })).not.toBeInTheDocument();
    expect(screen.queryByText('In Markdown')).not.toBeInTheDocument();
  });

  it('groups a longer release by its areas', () => {
    show(
      sent([
        change('x', { area: 'lists' }),
        change('y', { area: undefined }),
        ...Array.from({ length: 6 }, (_, index) => change(`h${index}`)),
      ]),
    );
    expect(card(/^Helm/).getAllByRole('listitem')).toHaveLength(6);
    expect(card(/^Lists/).getAllByRole('listitem')).toHaveLength(1);
    expect(card(/^Other/).getAllByRole('listitem')).toHaveLength(1);
  });

  it('says so where nothing can be noticed, and why there is a release', () => {
    show(sent([], { why: 'It is built with a newer Go.' }));
    expect(screen.getByText('No visible changes')).toBeInTheDocument();
    expect(screen.getByText('It is built with a newer Go.')).toBeInTheDocument();
  });

  it('says no more and no less than the Markdown of the same release', () => {
    show(
      sent(
        [
          change('board', { title: 'Board' }),
          change('board-gone', { kind: 'removed', removes: 'board', instead: 'None' }),
          change('own-fault', { kind: 'fixed', since: '2.0.0' }),
          change('old-fault', { kind: 'fixed', since: '1.9.0' }),
          change('key', { keys: { mac: '⌘K', other: 'Ctrl+K' } }),
        ],
        { summary: 'Update **Omniview** first.' },
      ),
    );
    expect(screen.getByText('Omniview')).toBeInTheDocument();
    const names = screen.getAllByRole('heading', { level: 5 }).map((name) => name.textContent);
    expect(names).toEqual(['Title key', 'Title old-fault']);
    expect(card(/^Changes/).getByText(/Ctrl/)).toBeInTheDocument();
  });

  it('says that nothing is visible only where there is nothing', async () => {
    for (const release of [
      sent([change('api', { audience: 'plugin-author', breaking: true, action: 'Rebuild' })]),
      sent([change('mac', { platforms: ['macos'] })]),
    ]) {
      const { unmount } = show(release);
      expect(await screen.findByRole('heading', { name: 'In Markdown' })).toBeInTheDocument();
      unmount();
    }

    // Nothing at all, beside notes that say something.
    const { unmount } = show(sent([]));
    expect(await screen.findByRole('heading', { name: 'In Markdown' })).toBeInTheDocument();
    unmount();

    show(sent([], { summary: 'The last one for older clusters.' }));
    expect(screen.getByText('The last one for older clusters.')).toBeInTheDocument();
    expect(screen.queryByText('No visible changes')).not.toBeInTheDocument();
  });

  it('says what breaks first, where a change belongs, and what to do before the update', () => {
    const breaking = { breaking: true, action: 'Export the history.', when: 'before' };
    const { unmount } = show(sent([change('a'), change('b', { area: 'lists', ...breaking })]));
    const [first, second] = card(/^Changes/).getAllByRole('listitem');
    expect(first).toHaveTextContent(/Title b\s*Lists.*Before you update: Export the history\./);
    expect(second).toHaveTextContent(/Title a\s*Helm/);
    unmount();

    const many = Array.from({ length: 6 }, (_, index) => change(`h${index}`));
    show(sent([...many, change('b', { area: 'lists', ...breaking, instead: 'Views' })]));
    const areas = screen.getAllByRole('heading', { level: 4 }).map((name) => name.textContent);
    expect(areas[0]).toMatch(/Lists/);
    expect(screen.getByText('Alternative:')).toBeInTheDocument();
  });

  it('goes to the first of the older releases when the button that asked for them is gone', () => {
    const releases = Array.from({ length: 8 }, (_, index) =>
      publishedRelease(`1.0.${8 - index}`, { changelog: `Words ${index}` }),
    );
    render(<Changelog releases={releases} installed={undefined} onOpenLink={undefined} />);
    const button = screen.getByRole('button', { name: 'Show older releases' });
    button.focus();
    fireEvent.click(button);
    expect(screen.getAllByRole('article')).toHaveLength(8);
    expect(screen.getAllByRole('article')[6]).toHaveFocus();
  });

  it('shows the Markdown where there is no data, or none that this Omniview can read', async () => {
    for (const release of [undefined, '{', sent([change('a')], { version: '1.0.0' })]) {
      const { unmount } = show(release);
      expect(await screen.findByRole('heading', { name: 'In Markdown' })).toBeInTheDocument();
      unmount();
    }
  });
});
