import { LinkProvider, type LinkHandler } from '@omniviewdev/kit';
import type { GraphHistoryNeighbourhood } from '@omniviewdev/runtime/models';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { createRefreshes } from './refreshes';
import { RelationshipsSection, type PageOf } from './RelationshipsSection';
import { createPortDouble, incarnate, link, REQUEST, type PortDouble } from './testing';

// The Relationships section as a person meets it, over invented resources: what it draws for an answer, by marks and rows, and what it reads and when. Every read waits for the test to answer it.

const alpha = node('widgets', 'alpha', 0);

afterEach(() => {
  cleanup();
});

function open(double: PortDouble = createPortDouble()) {
  const refreshes = createRefreshes();
  const view = render(<RelationshipsSection port={double.port} request={REQUEST} refreshes={refreshes} />);
  return { ...double, refreshes, view, user: userEvent.setup() };
}

/** Answers the read the test names, and lets what follows it be drawn. */
async function answer(double: PortDouble, index: number, value: GraphHistoryNeighbourhood): Promise<void> {
  await act(async () => {
    double.asked[index]?.answer(value);
    await Promise.resolve();
  });
}

const section = (): HTMLElement | null => document.querySelector<HTMLElement>('[data-detail-section="host/relationships"]');

/** How many steps in a part of a row stands: the wrappers of the indent it is inside of. */
const stepsOf = (part: HTMLElement): number => {
  let steps = 0;
  let step = part.closest('[data-indent]');
  while (step !== null) {
    steps += 1;
    step = step.parentElement?.closest('[data-indent]') ?? null;
  }

  return steps;
};

const gadgets = (count: number) => Array.from({ length: count }, (_, index) => node('gadgets', `g${String(index).padStart(2, '0')}`, 1));
const uses = (count: number) => Array.from({ length: count }, (_, index) => link(0, index + 1, 'uses'));

describe('what is drawn', () => {
  it('is nothing while the first read is on its way, and nothing when the object is related to nothing', async () => {
    const double = open();
    expect(section()).toBeNull();

    await answer(double, 0, neighbourhood([alpha]));
    expect(section()).toBeNull();
  });

  it('is a group for each relationship the way it reads, with its count and the first five rows, and the button that shows the rest', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(7), node('widgets', 'owner', -1)], [...uses(7), link(8, 0, 'owns', { sense: 'inverse' })]));

    expect(screen.getByRole('heading', { level: 2, name: 'Relationships' })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="count-box"]')).toHaveTextContent('8');
    const heads = screen.getAllByRole('heading', { level: 3 }).map((head) => head.textContent);
    expect(heads).toEqual(['Owned by', 'Uses']);
    const used = screen.getByRole('list', { name: 'Uses' });
    expect(within(used).getAllByRole('listitem')).toHaveLength(5);
    expect(within(screen.getByRole('list', { name: 'Owned by' })).getAllByRole('listitem')).toHaveLength(1);

    await double.user.click(screen.getByRole('button', { name: 'Show all 7' }));
    expect(within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem')).toHaveLength(7);
    await double.user.click(screen.getByRole('button', { name: 'Show fewer' }));
    expect(within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem')).toHaveLength(5);
    expect(screen.getByRole('button', { name: 'Show all 7' })).toHaveAttribute('aria-expanded', 'false');
    // A group of five or fewer has nothing to show.
    expect(within(screen.getByRole('region', { name: 'Owned by' })).queryByRole('button')).toBeNull();
  });

  it('says the name of each resource, with its kind and how it is related, and is plain text where the window opens nothing', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'g', 1, 'live', [['bay', 'east']])], [link(0, 1, 'uses', { label: 'mounts' })]));

    const [row] = within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem');
    expect(row).toHaveTextContent('g');
    expect(row).toHaveTextContent('Gadget · east · mounts');
    expect(row?.querySelector('[data-ov-action]')).toBeNull();
  });

  it('says it was read live once, in the heading, for an answer that is live throughout, and shows no age for it', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(2)], [link(0, 1, 'uses', { origin: 'live', from: '' }), link(0, 2, 'uses', { origin: 'live', from: '' })]));

    expect(within(section()!).getAllByRole('img', { name: 'Live' })).toHaveLength(1);
  });

  it('says a recorded answer by the age of its relationships and no live mark', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(1)], [link(0, 1, 'uses')]));

    expect(screen.queryByRole('img', { name: 'Live' })).toBeNull();
    expect(within(screen.getByRole('list', { name: 'Uses' })).getByRole('listitem').querySelector('[data-ov-part="meta"]')).not.toBeNull();
  });

  it('says what it could not read and why, the kinds that were refused and the ones not read yet, and draws them even when nothing is related', async () => {
    const double = open();
    await answer(
      double,
      0,
      neighbourhood([alpha], [], {
        partial: true,
        unread: [
          { connection: 'north', type: 'gadgets', reason: 'refused' },
          { connection: 'north', type: 'sprockets', reason: 'pending' },
        ],
      }),
    );

    const block = screen.getByRole('list', { name: 'Not read' });
    const [refused, pending] = within(block).getAllByRole('listitem');
    expect(refused).toHaveTextContent('Gadget');
    expect(within(refused).getByRole('img', { name: 'Refused' })).toBeInTheDocument();
    expect(pending).toHaveTextContent('Sprocket');
    expect(within(pending).getByRole('img', { name: 'Not read yet' })).toBeInTheDocument();
    expect(screen.queryAllByRole('heading', { level: 3 }).map((head) => head.textContent)).toEqual(['Not read']);
  });

  it('says the bound that cut the read and gives every count as at least what it says, and none for the section', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(2)], uses(2), {}, ['nodes']));

    expect(within(section()!).getByRole('img', { name: 'Node limit: 2 or more' })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]')).toBeNull();
    expect(within(screen.getByRole('region', { name: 'Uses' })).getByText('2+')).toBeInTheDocument();
  });

  it('does not say it was cut for the depth it was asked for', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(1)], uses(1), {}, ['depth']));

    expect(screen.queryByRole('img', { name: /limit/i })).toBeNull();
    expect(section()?.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]')).toHaveTextContent('1');
  });

  it('says a resource that only a relationship names, and one of that name that does not exist', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'known', 1, 'live', [], true), node('gadgets', 'missing', 1, 'removed', [], true)], uses(2)));

    const [known, missing] = within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem');
    expect(within(known).getByRole('img', { name: 'Only referenced' })).toBeInTheDocument();
    expect(within(missing).getByRole('img', { name: 'Not found' })).toBeInTheDocument();
  });

  it('draws a resource under the resource that owns it, a step in for each level, each level inside the one above it', async () => {
    const double = open();
    await answer(
      double,
      0,
      neighbourhood(
        [alpha, node('sprockets', 'owner', -1), node('gadgets', 'child', -1), node('widgets', 'leaf', -1)],
        [link(1, 0, 'uses'), link(2, 0, 'uses'), link(3, 0, 'uses'), link(1, 2, 'owns', { sense: 'inverse' }), link(2, 3, 'owns', { sense: 'inverse' })],
      ),
    );

    const [owner, child, leaf] = within(screen.getByRole('list', { name: 'Used by' })).getAllByRole('listitem');
    expect([stepsOf(within(owner).getByText('owner')), stepsOf(within(child).getByText('child')), stepsOf(within(leaf).getByText('leaf'))]).toEqual([0, 1, 2]);
    // The detail of a row stands in as its name does.
    expect(stepsOf(within(leaf).getByText('Widget'))).toBe(2);
  });
});

describe('what a row opens', () => {
  /** The page of a gadget, as a plugin's own mapping of an address to its page gives it; nothing shows any other kind. */
  const pageOf: PageOf = ({ address }) => (address.type === 'gadgets' ? { page: 'gadget', params: { name: address.id, connection: 'north' } } : undefined);

  function openWith(page: PageOf | undefined = pageOf) {
    const double = createPortDouble();
    const links: LinkHandler = { hrefOf: (target) => `#/acme/${target.page}/${target.params?.name ?? ''}`, onOpen: vi.fn<LinkHandler['onOpen']>() };
    const view = render(
      <LinkProvider handler={links}>
        <RelationshipsSection port={double.port} request={REQUEST} refreshes={createRefreshes()} pageOf={page} />
      </LinkProvider>,
    );
    return { ...double, links, view, user: userEvent.setup() };
  }

  const rowsOf = (list: string): HTMLElement[] => within(screen.getByRole('list', { name: list })).getAllByRole('listitem');

  it('is the page that shows the resource: a click on the row opens it as a link of the page does, and the row shows its address', async () => {
    const double = openWith();
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'g', 1)], uses(1)));

    const link = within(screen.getByRole('list', { name: 'Uses' })).getByRole('link');
    expect(link).toHaveAttribute('href', '#/acme/gadget/g');
    await double.user.click(link);
    expect(double.links.onOpen).toHaveBeenCalledTimes(1);
    expect(double.links.onOpen).toHaveBeenCalledWith({ page: 'gadget', params: { name: 'g', connection: 'north' } }, expect.objectContaining({ button: 0 }));
  });

  it('is the same from the keyboard: the row is one Tab stop and Enter on it opens the page, and the marks of a row that opens are not Tab stops of their own', async () => {
    const double = openWith();
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'g', 1, 'live', [], true)], uses(1)));

    const [row] = rowsOf('Uses');
    const link = within(row).getByRole('link');
    // The row says its mark by its name, and the mark is not a stop of its own.
    expect(link).toHaveAccessibleName(expect.stringContaining('Only referenced'));
    expect(within(link).getByRole('img', { name: 'Only referenced' })).not.toHaveAttribute('tabindex');
    await double.user.tab();
    expect(link).toHaveFocus();
    await double.user.keyboard('{Enter}');
    expect(double.links.onOpen).toHaveBeenCalledTimes(1);
    expect(double.links.onOpen).toHaveBeenCalledWith({ page: 'gadget', params: { name: 'g', connection: 'north' } }, expect.anything());
    // The next Tab leaves the section: the row held the one stop.
    await double.user.tab();
    expect(link).not.toHaveFocus();
  });

  it('is nothing for a resource that no page shows, one that was removed and one whose name holds another object: each row is plain text, with no control and nothing said of it but what it is', async () => {
    const double = openWith();
    await answer(
      double,
      0,
      neighbourhood(
        [alpha, node('gadgets', 'g', 1), node('sprockets', 's', 1), node('gadgets', 'gone', 1, 'removed'), node('gadgets', 'other', 1, 'historical')],
        uses(4),
      ),
    );

    // Gadgets by name (g, gone, other), then the sprocket; only g has a page that shows it.
    const [shown, gone, replaced, unpaged] = rowsOf('Uses');
    expect(within(shown).getByRole('link')).toBeInTheDocument();
    for (const row of [gone, replaced, unpaged]) {
      expect(row.querySelector('a, button, [data-ov-action], [aria-disabled]')).toBeNull();
      expect(row).not.toHaveTextContent(/open|unavailable/i);
    }

    expect(gone).toHaveTextContent('goneGadget');
    expect(within(gone).getByRole('img', { name: 'Removed' })).toBeInTheDocument();
    expect(replaced).toHaveTextContent('otherGadget');
    expect(within(replaced).getByRole('img', { name: 'Replaced' })).toBeInTheDocument();
    expect(unpaged).toHaveTextContent('sSprocket');
    expect(within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('link')).toHaveLength(1);
  });

  it('keeps the marks of a row that opens nothing a Tab stop each, so that what they say can be reached', async () => {
    const double = openWith();
    await answer(double, 0, neighbourhood([alpha, node('sprockets', 's', 1, 'live', [], true)], uses(1)));

    await double.user.tab();
    expect(within(screen.getByRole('list', { name: 'Uses' })).getByRole('img', { name: 'Only referenced' })).toHaveFocus();
  });

  it('is asked of the window with the resource of the row, for each row drawn', async () => {
    const asked = vi.fn<PageOf>(() => undefined);
    const double = openWith(asked);
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'g', 1, 'live', [['bay', 'east']])], uses(1)));

    expect(asked).toHaveBeenCalledWith({ plugin: 'acme', connection: 'north', address: expect.objectContaining({ type: 'gadgets', id: 'g', scope: [{ dimension: 'bay', value: 'east' }] }) });
  });
});

describe('what a row says of how it is related', () => {
  it('reads as one sentence with the name of its group, from either end: "Owns" over a resource that is owned, "Owned by" over the one that owns', async () => {
    const double = open();
    await answer(
      double,
      0,
      neighbourhood(
        [alpha, node('widgets', 'owner', -1), node('gadgets', 'child', 1)],
        // The owned resource holds `owns`, so each edge comes with its words: "owned by", from the resource that is owned to its owner.
        [link(1, 0, 'owns', { sense: 'inverse', label: 'owned by' }), link(0, 2, 'owns', { sense: 'inverse', label: 'owned by' })],
      ),
    );

    expect(screen.getAllByRole('heading', { level: 3 }).map((head) => head.textContent)).toEqual(['Owned by', 'Owns']);
    // The owner is "Owned by" over it, and says "owned by" as the group does: alpha is the one that holds the relationship.
    expect(within(screen.getByRole('list', { name: 'Owned by' })).getByRole('listitem')).toHaveTextContent('Widget · owned by');
    // The child holds it, and its "owned by" is the other way round from "Owns": the row says what it is, and the group says how it is owned.
    const [child] = within(screen.getByRole('list', { name: 'Owns' })).getAllByRole('listitem');
    expect(child).toHaveTextContent('child');
    expect(child).toHaveTextContent('Gadget');
    expect(child).not.toHaveTextContent('owned by');
  });
});

describe('what it says of the resource and of how far to trust what it lists', () => {
  it('says no total for an empty answer that could be only partly observed, and is drawn by its mark and not as 0', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha], [], { partial: true }));

    expect(within(section()!).getByRole('img', { name: 'Partly observed' })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="count-box"]')).toBeNull();
  });

  it('gives the counts of the groups as at least what they say, and none for the section, when a connection was not read', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(2)], uses(2), { skipped: [{ plugin: 'acme', connection: 'south', reason: 'notObserved' }] }));

    expect(within(section()!).getByRole('img', { name: /Not read just now/ })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]')).toBeNull();
    expect(within(screen.getByRole('region', { name: 'Uses' })).getByText('2+')).toBeInTheDocument();
  });

  it('says a resource that no longer exists is removed, and draws the section for it though nothing is related', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([node('widgets', 'alpha', 0, 'removed')]));

    expect(within(section()!).getByRole('img', { name: 'Removed' })).toBeInTheDocument();
  });

  it('draws nothing of an answer about another incarnation of the resource, and draws what the right one says', async () => {
    const double = createPortDouble();
    const refreshes = createRefreshes();
    render(<RelationshipsSection port={double.port} request={{ ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'one' } }} refreshes={refreshes} />);

    await answer(double, 0, neighbourhood([incarnate(alpha, 'two'), ...gadgets(1)], uses(1)));
    expect(section()).toBeNull();
    act(() => {
      refreshes.ask();
    });
    await answer(double, 1, neighbourhood([incarnate(alpha, 'one'), ...gadgets(1)], uses(1)));
    expect(within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem')).toHaveLength(1);
  });

  it('says a resource that only a live read cited is only referenced, and not that it does not exist: the walk did not check', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'g', 1, 'removed', [], true)], [link(0, 1, 'uses', { origin: 'live', from: '' })]));

    const row = within(screen.getByRole('list', { name: 'Uses' })).getByRole('listitem');
    expect(within(row).getByRole('img', { name: 'Only referenced' })).toBeInTheDocument();
    expect(within(row).queryByRole('img', { name: 'Not found' })).toBeNull();
  });

  it('says of a row that was read live only what is true of the row, and nothing of the connection', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(2)], [link(0, 1, 'uses'), link(0, 2, 'uses', { origin: 'live', from: '' })]));

    const mark = within(section()!).getByRole('img', { name: 'Live' });
    expect(mark).toHaveAccessibleDescription(/as it is now/);
    expect(mark).not.toHaveAccessibleDescription(/recorded/);
  });

  it('lets the marks of a row take focus from the keyboard, so that what they say can be reached', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, node('gadgets', 'g', 1, 'live', [], true)], uses(1)));

    await double.user.tab();
    expect(within(screen.getByRole('list', { name: 'Uses' })).getByRole('img', { name: 'Only referenced' })).toHaveFocus();
  });
});

describe('a read that failed', () => {
  it('says the host\'s sentence with a Retry, which reads again', async () => {
    const double = open();
    await act(async () => {
      double.asked[0]?.fail({ code: 'UNAVAILABLE', title: 'Unavailable', message: 'The connection is not connected.' });
      await Promise.resolve();
    });

    expect(screen.getByRole('alert')).toHaveTextContent('Couldn’t read relationships');
    expect(screen.getByRole('alert')).toHaveTextContent('The connection is not connected.');
    await double.user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(double.asked).toHaveLength(2);
    await answer(double, 1, neighbourhood([alpha, ...gadgets(1)], uses(1)));
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('list', { name: 'Uses' })).toBeInTheDocument();
  });

  it('offers no Retry for a refusal that asking again cannot help', async () => {
    const double = open();
    await act(async () => {
      double.asked[0]?.fail({ code: 'INVALID_REQUEST', title: 'Invalid request', message: 'Name a plugin and a connection together, or neither.' });
      await Promise.resolve();
    });

    expect(screen.getByRole('alert')).toHaveTextContent('Name a plugin and a connection together, or neither.');
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  });
});

describe('when it reads', () => {
  it('is once when it is drawn, and not again for a render', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(1)], uses(1)));
    double.view.rerender(<RelationshipsSection port={double.port} request={{ ...REQUEST }} refreshes={double.refreshes} />);
    double.view.rerender(<RelationshipsSection port={double.port} request={REQUEST} refreshes={double.refreshes} />);

    expect(double.asked).toHaveLength(1);
  });

  it('is again when the host says the history changed, and when the page\'s Refresh is asked', async () => {
    const double = open();
    await answer(double, 0, neighbourhood([alpha, ...gadgets(1)], uses(1)));

    act(() => {
      double.follower.signal({ data: true });
    });
    expect(double.asked).toHaveLength(2);
    await answer(double, 1, neighbourhood([alpha, ...gadgets(2)], uses(2)));
    expect(within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem')).toHaveLength(2);

    act(() => {
      double.refreshes.ask();
    });
    expect(double.asked).toHaveLength(3);
  });

  it('follows the connection while it is drawn and no longer when it is not, and an unmounted section holds no read', async () => {
    const double = open();
    expect(double.follower.followed()).toEqual([{ target: { pluginID: 'acme', connectionID: 'north' }, data: true }]);

    double.view.unmount();
    expect(double.follower.listening().changes).toBe(0);
    expect(double.asked[0]?.cancelled).toBe(true);
  });
});
