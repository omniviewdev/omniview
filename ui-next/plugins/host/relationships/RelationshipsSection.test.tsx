import { LinkProvider, type LinkHandler, type ResourceLinkHandler } from '@omniviewdev/kit';
import * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import type { DataState, GraphShowResultV1, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen, within, type RenderResult } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  ColumnLayoutsContext,
  createColumnLayouts,
  type ColumnLayouts,
} from '../../../page/columnLayout';
import { createHostDocument } from '../../../shell/settings/hostDocument';
import { LAYOUT_DOCUMENT } from '../../../shell/settings/layoutReset';
import { memoryLayoutHost } from '../layout/testing';
import { incarnate, info, neighbourhood, node, recording } from '../../../graph/testing';
import { activity } from '../../../shell/activity';
import { NOT_LIVE } from '../../../shell/core/history/NotLive';
import type { KindNames } from './model';
import type { RelationshipsRequest } from './read';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import { createBindingDouble, createPortDouble, link, REQUEST, stateOf } from './testing';

// The Relationships section as a person meets it, over invented resources: what it draws of the answer and the state of its binding, and what it asks again and when. `useGraphBinding` is a double that says what each test says: what the host does for a binding
// (the watch, the nudges, the reads, the far connections) is the host's, and is tested there.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

const alpha = node('widgets', 'alpha', 0);

/** How long the kit waits before it draws the mark of a page that is not live. */
const GRACE_MS = 12_000;

afterEach(() => {
  cleanup();
});

/** The window's side of a link to a resource: a gadget has a page, and no other kind has. It keeps what it was asked for and what was opened. */
function hostOf() {
  const onOpen = vi.fn<ResourceLinkHandler['onOpen']>();
  const hrefs = vi.fn<ResourceLinkHandler['hrefOf']>(
    ({ plugin, connection, reference: { address } }) =>
      address.type === 'gadgets'
        ? `#/${plugin}/gadget?connection=${connection}&name=${address.id}`
        : undefined,
  );
  const links: LinkHandler = {
    hrefOf: () => '#',
    onOpen: () => undefined,
    resources: { hrefOf: hrefs, onOpen },
  };
  return { links, onOpen, hrefs };
}

type Options = {
  readonly state?: DataState;
  readonly catalog?: 'answers' | 'fails';
  readonly kinds?: Readonly<Record<string, KindNames>>;
  readonly request?: RelationshipsRequest;
  readonly openInGraph?: () => GraphShowResultV1;
  readonly layouts?: ColumnLayouts;
};

/** Draws the section over a binding that says `answer` in `state`, once what it asks at once has answered. */
async function open(
  answer: GraphNeighbourhood | undefined,
  { state, catalog, kinds, request = REQUEST, openInGraph, layouts }: Options = {},
) {
  const binding = createBindingDouble(answer, state);
  hub.use = binding.use as (binding: unknown) => unknown;
  const double = createPortDouble({ catalog, kinds });
  const host = hostOf();
  const refreshes = createRefreshes();
  const element = (given: RelationshipsRequest) => (
    <ColumnLayoutsContext.Provider value={layouts}>
      <LinkProvider handler={host.links}>
        <RelationshipsSection
          port={double.port}
          request={given}
          refreshes={refreshes}
          openInGraph={openInGraph}
        />
      </LinkProvider>
    </ColumnLayoutsContext.Provider>
  );
  let view!: RenderResult;
  await act(async () => {
    view = render(element(request));
  });

  return { ...double, ...host, binding, refreshes, view, element, user: userEvent.setup() };
}

const section = (): HTMLElement | null =>
  document.querySelector<HTMLElement>('[data-detail-section="host/relationships"]');
const mark = (): HTMLElement | null => screen.queryByRole('img', { name: NOT_LIVE });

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

const gadgets = (count: number) =>
  Array.from({ length: count }, (_, index) =>
    node('gadgets', `g${String(index).padStart(2, '0')}`, 1),
  );
const uses = (count: number) =>
  Array.from({ length: count }, (_, index) => link(0, index + 1, 'uses'));
const rowsOf = (list: string): HTMLElement[] =>
  within(screen.getByRole('list', { name: list })).getAllByRole('listitem');

describe('what is drawn', () => {
  it('is nothing while the first answer is on its way, and nothing when the object is related to nothing', async () => {
    const double = await open(undefined, {
      state: stateOf({ phase: 'loading', freshness: 'stale', coverage: 'unknown' }),
    });
    expect(section()).toBeNull();

    await act(async () => {
      double.binding.say(neighbourhood([alpha]), stateOf());
    });
    expect(section()).toBeNull();
  });

  it('is a group for each relationship the way it reads, with its count and the first five rows, and the button that shows the rest', async () => {
    const double = await open(
      neighbourhood(
        [alpha, ...gadgets(7), node('widgets', 'owner', -1)],
        [...uses(7), link(8, 0, 'owns', { sense: 'inverse' })],
      ),
    );

    expect(screen.getByRole('heading', { level: 2, name: 'Relationships' })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="count-box"]')).toHaveTextContent('8');
    const heads = screen.getAllByRole('heading', { level: 3 }).map((head) => head.textContent);
    expect(heads).toEqual(['Owned by', 'Uses']);
    expect(rowsOf('Uses')).toHaveLength(5);
    expect(rowsOf('Owned by')).toHaveLength(1);

    await double.user.click(screen.getByRole('button', { name: 'Show all 7' }));
    expect(rowsOf('Uses')).toHaveLength(7);
    await double.user.click(screen.getByRole('button', { name: 'Show fewer' }));
    expect(rowsOf('Uses')).toHaveLength(5);
    expect(screen.getByRole('button', { name: 'Show all 7' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    // A group of five or fewer has nothing to show.
    expect(
      within(screen.getByRole('region', { name: 'Owned by' })).queryByRole('button'),
    ).toBeNull();
  });

  it('says each resource by its kind and its name, then where it is and how it is related', async () => {
    await open(
      neighbourhood(
        [alpha, node('gadgets', 'g', 1, 'live', [['bay', 'east']])],
        [link(0, 1, 'uses', { label: 'mounts' })],
      ),
    );

    const [row] = rowsOf('Uses');
    expect(row?.querySelector('[data-ov-part="resource-ref"]')).toHaveTextContent('Gadgetg');
    expect(row?.querySelector('[data-relationship-detail]')).toHaveTextContent('east · mounts');
  });

  it("draws the rows of the binding's answer with the names the plugin gives its kinds, and binds the object once", async () => {
    const { binding, bound, named } = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));

    expect(rowsOf('Uses')[0]).toHaveTextContent('Gadget');
    expect(bound).toHaveLength(1);
    expect(binding.asked).toHaveLength(1);
    expect(named()).toBe(1);
  });

  it('says it was read live once, in the heading, for an answer that is live throughout, and shows no age for it', async () => {
    await open(
      neighbourhood(
        [alpha, ...gadgets(2)],
        [
          link(0, 1, 'uses', { origin: 'live', from: '' }),
          link(0, 2, 'uses', { origin: 'live', from: '' }),
        ],
      ),
    );

    expect(within(section()!).getAllByRole('img', { name: 'Live' })).toHaveLength(1);
  });

  it('says a recorded answer by the age of its relationships and no live mark', async () => {
    await open(neighbourhood([alpha, ...gadgets(1)], [link(0, 1, 'uses')]));

    expect(screen.queryByRole('img', { name: 'Live' })).toBeNull();
    expect(
      within(screen.getByRole('list', { name: 'Uses' }))
        .getByRole('listitem')
        .querySelector('[data-ov-part="meta"]'),
    ).not.toBeNull();
  });

  it('says what it could not read and why, the kinds that were refused and the ones not read yet, and draws them even when nothing is related', async () => {
    await open(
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
    expect(screen.queryAllByRole('heading', { level: 3 }).map((head) => head.textContent)).toEqual([
      'Not read',
    ]);
  });

  it('says the bound that cut the read and gives every count as at least what it says, and none for the section', async () => {
    await open(neighbourhood([alpha, ...gadgets(2)], uses(2), {}, ['nodes']));

    expect(
      within(section()!).getByRole('img', { name: 'Node limit: 2 or more' }),
    ).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]')).toBeNull();
    expect(
      within(screen.getByRole('region', { name: 'Uses' })).getByText('2+'),
    ).toBeInTheDocument();
  });

  it('says how many there are of each kind that a bound cut, a kind with none listed too, and asks for the count of a cut answer alone', async () => {
    const count = (type: string, n: number, relationship = 'uses', atLeast = false) =>
      ({ relationship, sense: 'forward', direction: 'down', type, count: { n, atLeast } }) as const;
    const whole = await open(neighbourhood([alpha, ...gadgets(2)], uses(2)));
    expect(whole.binding.asked.filter(({ counts }) => counts)).toEqual([]);
    expect(screen.queryByRole('region', { name: 'Not all shown' })).toBeNull();
    whole.view.unmount();

    // Two relationships hold the gadgets, and each gadget is counted under one of them. The section lists the only widget.
    const nodes = [alpha, ...gadgets(2), node('widgets', 'beta', 1)];
    const edges = [...uses(3), link(0, 1, 'owns')];
    const byRelationship = [
      count('gadgets', 500),
      count('gadgets', 12, 'owns'),
      count('sprockets', 40, 'uses', true),
      count('widgets', 1),
    ];
    const { binding } = await open({
      ...neighbourhood(nodes, edges, {}, ['nodes']),
      counts: { total: { n: 553, atLeast: true }, byRelationship },
    });

    const rows = within(screen.getByRole('region', { name: 'Not all shown' })).getAllByRole(
      'listitem',
    );
    expect(rows.map((row) => row.textContent)).toEqual([
      'Gadget512 in all, 2 shown',
      'Sprocket40+ in all, none shown',
    ]);
    expect(binding.asked.filter(({ counts }) => counts)).toEqual([
      expect.objectContaining({ counts: true, maxNodes: 1, links: 'off', up: 1, down: 1 }),
    ]);
    expect(screen.getByRole('region', { name: 'Not all shown' })).toHaveTextContent(
      'The count is not complete, so there can be more.',
    );

    // The view is read again, as it is when the window comes back: what was counted stands.
    act(() => {
      binding.sayState(stateOf({ phase: 'loading', freshness: 'stale' }));
    });
    expect(screen.getByRole('region', { name: 'Not all shown' })).toHaveTextContent(
      '512 in all, 2 shown',
    );
  });

  it('says that it is not known how many there are when the host counts nothing, and when the count does not explain the cut', async () => {
    const cut = neighbourhood([alpha, ...gadgets(2)], uses(2), {}, ['nodes']);
    const { binding } = await open(cut);
    const block = () => screen.getByRole('region', { name: 'Not all shown' });
    expect(block()).toHaveTextContent('How many there are is not known.');

    // A link that a key makes is in no count: the count of what is declared is whole.
    act(() => {
      binding.say({
        ...cut,
        counts: {
          total: { n: 2, atLeast: false },
          byRelationship: [
            {
              relationship: 'uses',
              sense: 'forward',
              direction: 'down',
              type: 'gadgets',
              count: { n: 2, atLeast: false },
            },
          ],
        },
      });
    });
    expect(block()).toHaveTextContent('How many there are is not known.');
  });

  it('does not say it was cut for the depth it was asked for', async () => {
    await open(neighbourhood([alpha, ...gadgets(1)], uses(1), {}, ['depth']));

    expect(screen.queryByRole('img', { name: /limit/i })).toBeNull();
    expect(
      section()?.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]'),
    ).toHaveTextContent('1');
  });

  it('says a resource that only a relationship names, and one of that name that does not exist', async () => {
    await open(
      neighbourhood(
        [
          alpha,
          node('gadgets', 'known', 1, 'live', [], true),
          node('gadgets', 'missing', 1, 'removed', [], true),
        ],
        uses(2),
      ),
    );

    const [known, missing] = rowsOf('Uses');
    expect(within(known).getByRole('img', { name: 'Only referenced' })).toBeInTheDocument();
    expect(within(missing).getByRole('img', { name: 'Not found' })).toBeInTheDocument();
  });

  it('draws a resource under the resource that owns it, a step in for each level, each level inside the one above it', async () => {
    await open(
      neighbourhood(
        [
          alpha,
          node('sprockets', 'owner', -1),
          node('gadgets', 'child', -1),
          node('widgets', 'leaf', -1),
        ],
        [
          link(1, 0, 'uses'),
          link(2, 0, 'uses'),
          link(3, 0, 'uses'),
          link(1, 2, 'owns', { sense: 'inverse' }),
          link(2, 3, 'owns', { sense: 'inverse' }),
        ],
      ),
    );

    const [owner, child, leaf] = rowsOf('Used by');
    expect([
      stepsOf(within(owner).getByText('owner')),
      stepsOf(within(child).getByText('child')),
      stepsOf(within(leaf).getByText('leaf')),
    ]).toEqual([0, 1, 2]);
    // The kind of a row stands in as its name does.
    expect(stepsOf(within(leaf).getByText('Widget'))).toBe(2);
  });

  it('draws what the binding says next, and nothing again for an answer it said before', async () => {
    const double = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));
    expect(rowsOf('Uses')).toHaveLength(1);

    await act(async () => {
      double.binding.say(neighbourhood([alpha, ...gadgets(2)], uses(2)));
    });
    expect(rowsOf('Uses')).toHaveLength(2);
  });
});

describe('the one-step relationship graph', () => {
  const graph = () => screen.getByRole('group', { name: /^Relationship graph/ });
  const showGraph = () => screen.getByRole('radio', { name: 'Graph' });
  const showList = () => screen.getByRole('radio', { name: 'List' });

  it('keeps Graph for the next section that is drawn', async () => {
    const layouts = createColumnLayouts({
      backend: createHostDocument(memoryLayoutHost().client(), LAYOUT_DOCUMENT),
      lifecycle: { onHide: () => () => undefined },
    });
    layouts.activate();
    const answer = neighbourhood([alpha, ...gadgets(2)], uses(2));
    const first = await open(answer, { layouts });
    await first.user.click(showGraph());
    first.view.unmount();
    await open(answer, { layouts });
    expect(showGraph()).toBeChecked();
    expect(graph()).toBeInTheDocument();
    layouts.dispose();
  });

  it('keeps no seat for a graph once nothing is related, also where something is still not read', async () => {
    const { user, binding } = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));
    await user.click(showGraph());
    expect(graph()).toBeInTheDocument();
    act(() => {
      binding.say(
        neighbourhood([alpha], [], {
          unread: [{ connection: 'north', type: 'sprockets', reason: 'refused' }],
        }),
      );
    });
    expect(screen.queryByRole('group', { name: /^Relationship graph/ })).toBeNull();
    expect(screen.getByRole('list', { name: 'Not read' })).toBeInTheDocument();
    // An empty box as high as the graph would stand over it.
    expect(document.querySelector('[data-graph-seat]')).toBeNull();
  });

  it('keeps its switch over the list while the answer is paused or read again, and stands the list on its own there', async () => {
    const answer = neighbourhood([alpha, ...gadgets(1)], uses(1));
    const { binding } = await open(answer);
    for (const withheld of [
      stateOf({ freshness: 'paused' }),
      stateOf({ phase: 'loading', freshness: 'stale', coverage: 'unknown' }),
    ]) {
      act(() => {
        binding.say(answer, withheld);
      });
      expect(showList()).toBeChecked();
      expect(screen.getByRole('list', { name: 'Uses' }).closest('[data-graph-seat]')).toBeNull();
    }
  });

  it('keeps the grouped list first, draws both directions of just its rows and returns to all rows from the keyboard', async () => {
    const owner = node('widgets', 'owner', -1);
    const privateNode = {
      ...node('gadgets', 'withheld', 1),
      stub: { plugin: 'other', type: 'gadgets' },
    };
    const answer = neighbourhood(
      [alpha, owner, ...gadgets(6), privateNode, node('widgets', 'second step', 2)],
      [
        link(1, 0, 'owns', { sense: 'inverse' }),
        ...Array.from({ length: 6 }, (_, index) => link(0, index + 2, 'owns')),
        link(0, 2, 'uses'),
        link(0, 8, 'owns'),
        link(2, 9, 'owns'),
      ],
      {
        skipped: [{ plugin: 'other', connection: 'south', reason: 'notPermitted' }],
        unread: [{ connection: 'north', type: 'sprockets', reason: 'refused' }],
      },
    );
    const { user, binding, bound, named } = await open(answer);
    expect(showList()).toBeChecked();
    expect(screen.queryByRole('group', { name: /^Relationship graph/ })).toBeNull();
    expect(rowsOf('Owns')).toHaveLength(5);
    showList().focus();
    await user.keyboard('{ArrowLeft}');
    expect(showGraph()).toBeChecked();
    expect(graph()).toHaveAccessibleName(/centred on alpha.*8 resources.*8 relationships/);
    expect(screen.queryByRole('list', { name: 'Owns' })).toBeNull();
    expect(section()).not.toHaveTextContent(/withheld|second step/);
    expect(screen.getByRole('img', { name: /Not permitted/ })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Refused' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Open in Graph' })).toBeNull();

    await user.click(screen.getByRole('radio', { name: 'Down' }));
    expect(screen.getByRole('radio', { name: 'Down' })).toBeChecked();
    act(() => {
      graph().focus();
    });
    await user.keyboard('l');
    expect(showList()).toHaveFocus();
    expect(rowsOf('Owned by')[0]).toHaveTextContent('owner');
    expect(rowsOf('Owns')).toHaveLength(6);
    expect(screen.queryByRole('group', { name: /^Relationship graph/ })).toBeNull();
    await user.click(showGraph());
    expect(screen.getByRole('radio', { name: 'Down' })).toBeChecked();
    await user.click(showList());
    expect(binding.asked).toMatchObject([{ up: 1, down: 1 }]);
    expect(binding.infos).toHaveLength(1);
    expect(binding.refreshed()).toBe(0);
    expect(bound).toHaveLength(1);
    expect(named()).toBe(1);
  });

  it('draws what is related by no ownership in a column before the object, with lines of right angles between the two', async () => {
    const { user } = await open(
      neighbourhood(
        [alpha, ...gadgets(3)],
        [link(1, 0, 'uses'), link(2, 0, 'uses'), link(3, 0, 'uses')],
      ),
    );
    await user.click(showGraph());
    const lines = [...graph().querySelectorAll('[data-ov-part="line"]')].map((line) =>
      line.getAttribute('d')!,
    );
    expect(lines).toHaveLength(3);
    for (const line of lines) {
      // Without the relationships in the ranks the four cards share a column, and each line is a curve out of it and back.
      expect(line).not.toContain('C');
      const xs = [...line.matchAll(/[MLQ ](-?[\d.]+),/g)].map(([, x]) => Number(x));
      expect(xs).toEqual(xs.toSorted((a, b) => a - b));
    }
  });

  it('draws the relationships of the object, and none between two of its neighbours, so that no line goes round the outside', async () => {
    // Three of each of two kinds use the object, and each of the one kind uses one of the other: too few of a kind to stack.
    const pairs = [0, 1, 2];
    const answer = neighbourhood(
      [alpha, ...gadgets(3), ...pairs.map((index) => node('widgets', `w${String(index)}`, 1))],
      [
        ...pairs.flatMap((index) => [link(index + 1, 0, 'uses'), link(index + 4, 0, 'uses')]),
        ...pairs.map((index) => link(index + 4, index + 1, 'uses')),
      ],
    );
    const { user } = await open(answer);
    await user.click(showGraph());
    expect(graph()).toHaveAccessibleName(/7 resources and 6 relationships/);
    const lines = [...graph().querySelectorAll('[data-ov-part="line"]')].map((line) =>
      line.getAttribute('d')!,
    );
    expect(lines).toHaveLength(6);
    const ys = lines.flatMap((line) =>
      [...line.matchAll(/,(-?[\d.]+)/g)].map(([, y]) => Number(y)),
    );
    // The first card begins at 0, and a line keeps 8 from a card.
    expect(Math.min(...ys)).toBeGreaterThanOrEqual(-8);
  });

  it.each([
    ['is there too', true],
    ['is not in the answer', false],
  ])(
    'stacks four or more of one kind by the object where their owner %s, and draws no line of the owner to them',
    async (_, isOwned) => {
      const answer = (count: number) =>
        neighbourhood(
          [alpha, node('widgets', 'owner', 1), ...gadgets(count)],
          [
            link(1, 0, 'uses'),
            ...Array.from({ length: count }, (_none, index) => link(index + 2, 0, 'uses')),
            ...(isOwned
              ? Array.from({ length: count }, (_none, index) => link(1, index + 2, 'owns'))
              : []),
          ],
        );
      const { user, binding } = await open(answer(20));
      await user.click(showGraph());
      const drawn = () => ({
        cards: graph().querySelectorAll('[data-ov-form][data-ov-id]').length,
        lines: graph().querySelectorAll('[data-ov-part="line"]').length,
      });
      expect(drawn()).toEqual({ cards: 3, lines: 2 });

      act(() => {
        binding.say(answer(3));
      });
      expect(drawn()).toEqual({ cards: 5, lines: 4 });
    },
  );

  it('gives what the object refers to a card with its whole name, after the object, and docks nothing on it', async () => {
    const { user } = await open(
      neighbourhood(
        [
          alpha,
          node('gadgets', 'orders-config', 1),
          node('gadgets', 'orders-secret', 1),
          node('widgets', 'orders', 1),
        ],
        [link(0, 1, 'uses'), link(0, 2, 'uses'), link(0, 3, 'uses')],
      ),
    );
    await user.click(showGraph());
    expect(graph().querySelectorAll('[data-ov-docked]')).toHaveLength(0);
    expect(graph().querySelectorAll('[data-ov-part="line"]')).toHaveLength(3);
    for (const name of ['orders-config', 'orders-secret', 'orders']) {
      expect(within(graph()).getByText(name, { exact: true })).toBeInTheDocument();
    }
  });

  describe('the state of the resources', () => {
    const stated = (id: string, statusRole?: string) => ({
      ...node('gadgets', id, 1),
      ...(statusRole === undefined ? {} : { attributes: { status: 'an older word', statusRole } }),
    });
    const around = (
      held: ReadonlyArray<ReturnType<typeof stated>>,
      edge: Parameters<typeof link>[3] = {},
    ) =>
      neighbourhood(
        [alpha, ...held],
        held.map((_, index) => link(index + 1, 0, 'uses', edge)),
      );
    const named = (name: RegExp) => within(graph()).getByRole('img', { name });
    const askedStates = ({ binding }: Awaited<ReturnType<typeof open>>) =>
      binding.asked.filter(({ attributes }) => attributes?.includes('statusRole'));
    /** The graph of a connection that the host records. */
    const recorded = async (answer: ReturnType<typeof around>) => {
      const double = await open(answer);
      act(() => {
        double.binding.sayInfo(info({ recording: recording() }));
      });
      await double.user.click(showGraph());
      return double;
    };

    it('is said in the words of its meaning by a card that the read has it of, and by no other', async () => {
      await recorded(
        around([stated('bad', 'error'), stated('odd', 'no such role'), stated('mute')]),
      );
      expect(named(/^bad\b/)).toHaveAccessibleName(/, Error/);
      expect(named(/^odd\b/)).toHaveAccessibleName('odd, Gadget, Exists');
      expect(named(/^mute\b/)).toHaveAccessibleName('mute, Gadget, Exists');
      expect(graph()).not.toHaveTextContent('an older word');
    });

    it('is read apart from the relationships, for the graph alone and where the host records the kind alone', async () => {
      const list = await open(around([stated('bad', 'error')]));
      act(() => {
        list.binding.sayInfo(info({ recording: recording() }));
      });
      expect(askedStates(list)).toEqual([]);
      await list.user.click(showGraph());
      expect(askedStates(list)).toMatchObject([{ attributes: ['statusRole'] }]);
      // The names are read for the rows too, where the host records the kind.
      expect(list.binding.asked.map(({ attributes }) => attributes)).toEqual([
        undefined,
        ['displayName'],
        ['statusRole'],
      ]);
      list.view.unmount();

      // Not recorded, and recorded but answered by a walk of the connection: naming a fact would make the host list whole kinds.
      for (const [recordingNow, edge] of [
        [undefined, {}],
        [recording({ connected: false }), {}],
        [recording(), { origin: 'live' as const }],
      ] as const) {
        const double = await open(around([stated('bad', 'error')], edge));
        act(() => {
          double.binding.sayInfo(info({ recording: recordingNow }));
        });
        await double.user.click(showGraph());
        expect(named(/^bad\b/)).toHaveAccessibleName('bad, Gadget, Exists');
        expect(double.binding.asked).toHaveLength(1);
        double.view.unmount();
      }
    });

    it('is the worst of its members on a stack, with how many, and changes without moving a card or opening the stack', async () => {
      const five = (role: string) =>
        around([...['a', 'b', 'c', 'd'].map((id) => stated(id, 'healthy')), stated('e', role)]);
      const { binding } = await recorded(five('healthy'));
      const places = () =>
        [...graph().querySelectorAll<HTMLElement>('[data-ov-form][data-ov-id]')].map(
          ({ dataset, style }) => [dataset.ovId, style.cssText],
        );
      const before = places();
      expect(before).toHaveLength(2);
      expect(graph()).not.toHaveTextContent(/1 of 5/);

      act(() => {
        binding.say(five('error'));
      });
      expect(graph()).toHaveTextContent(/1 of 5/);
      expect(places()).toEqual(before);
    });

    it("stays while an answer that lost to a newer one is read again, and is asked for again with the page's Refresh", async () => {
      const { binding, refreshes } = await recorded(around([stated('bad', 'error')]));
      act(() => {
        binding.sayState(
          stateOf({
            phase: 'unavailable',
            freshness: 'stale',
            error: {
              code: 'UNAVAILABLE',
              class: 'offline',
              reason: 'population_changed',
              message: 'Resources changed while the graph was being read.',
            },
          }),
        );
      });
      expect(named(/^bad\b/)).toHaveAccessibleName(/, Error/);
      const before = binding.refreshed();
      act(() => {
        refreshes.ask();
      });
      expect(binding.refreshed() - before).toBe(3);
    });

    it('is not said of a resource that is gone, nor of any once nothing keeps the answer current', async () => {
      const { binding } = await recorded(
        around([
          stated('bad', 'error'),
          { ...stated('gone', 'healthy'), state: 'removed' as const },
        ]),
      );
      expect(named(/^bad\b/)).toHaveAccessibleName(/, Error/);
      expect(named(/^gone\b/)).not.toHaveAccessibleName(/Healthy/);
      act(() => {
        binding.sayState(stateOf({ freshness: 'stale' }));
      });
      expect(named(/^bad\b/)).toHaveAccessibleName('bad, Gadget, Exists');
    });
  });

  it('selects and opens only the exact live row, retaining its actions and marks across observations', async () => {
    const child = incarnate(node('gadgets', 'g', 1, 'live', [['bay', 'east']]), 'child');
    const linked = {
      ...child,
      resource: { ...child.resource, pluginID: 'other', route: { connection: 'south' } },
    };
    const edges = [link(0, 1, 'owns')];
    const { user, binding } = await open(neighbourhood([alpha, linked], edges));
    const navigate = vi.fn<Parameters<typeof RuntimeApi.provideResourceOpener>[0]>(() => 'opened');
    const withdraw = RuntimeApi.provideResourceOpener(navigate);
    try {
      await user.click(showGraph());
      const canvas = graph();
      act(() => {
        canvas.focus();
      });
      await user.keyboard('n{Enter}');
      expect(screen.getByRole('link', { name: 'Gadget g' })).toHaveAttribute(
        'href',
        '#/other/gadget?connection=south&name=g',
      );
      await user.keyboard('{Enter}');
      expect(navigate).toHaveBeenCalledExactlyOnceWith(
        {
          plugin: 'other',
          connection: 'south',
          reference: {
            address: {
              provider: 'acme',
              type: 'gadgets',
              scope: [{ dimension: 'bay', value: 'east' }],
              id: 'g',
            },
            incarnation: 'child',
          },
        },
        undefined,
      );

      for (const [state, unresolved, mark] of [
        ['removed', false, 'Removed'],
        ['historical', false, 'Replaced'],
        ['removed', true, 'Not found'],
      ] as const) {
        act(() => {
          binding.say(neighbourhood([alpha, { ...linked, state, unresolved }], edges));
        });
        expect(canvas).toHaveFocus();
        expect(screen.getByRole('img', { name: mark })).toBeInTheDocument();
        expect(screen.queryByRole('link')).toBeNull();
        await user.keyboard('{Enter}');
        expect(navigate).toHaveBeenCalledTimes(1);
      }

      act(() => {
        binding.say(neighbourhood([alpha, { ...linked, unresolved: true }], edges));
      });
      expect(screen.getByRole('img', { name: 'Only referenced' })).toBeInTheDocument();
      expect(screen.getByRole('link', { name: 'Gadget g' })).toBeInTheDocument();
      act(() => {
        binding.say(neighbourhood([alpha, incarnate(linked, 'replacement')], edges));
      });
      expect(screen.queryByRole('link')).toBeNull();
      expect(navigate).toHaveBeenCalledTimes(1);
    } finally {
      withdraw();
    }
  });

  it("names the card of a resource of another plugin from that plugin's catalog, as its row is named", async () => {
    const far = {
      ...node('gadgets', 'g', 1),
      resource: {
        ...node('gadgets', 'g', 1).resource,
        pluginID: 'other',
        route: { connection: 'south' },
      },
    };
    const { user } = await open(neighbourhood([alpha, far], [link(0, 1, 'owns')]), {
      kinds: { other: new Map([['gadgets', 'Far gadget']]) },
    });

    expect(rowsOf('Owns')[0]).toHaveTextContent('Far gadget');
    await user.click(showGraph());
    act(() => {
      graph().focus();
    });
    await user.keyboard('n{Enter}');
    expect(screen.getByRole('link', { name: 'Far gadget g' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Gadget g' })).toBeNull();
  });

  it('can continue only from the original live centre, reports a refused tab and stops drawing while paused or denied', async () => {
    const openInGraph = vi.fn<() => GraphShowResultV1>(() => ({
      ok: false,
      reason: 'No more tabs.',
    }));
    const centre = incarnate(alpha, 'original');
    const request = { ...REQUEST, reference: { ...REQUEST.reference, incarnation: 'original' } };
    const answer = (root = centre) =>
      neighbourhood([root, node('sprockets', 'part', 1)], [link(0, 1, 'owns')]);
    const { user, binding } = await open(answer(), { request, openInGraph });
    await user.click(showGraph());
    act(() => {
      graph().focus();
    });
    await user.keyboard('n{Enter}');
    expect(screen.getByRole('img', { name: 'No page' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Open in Graph' }));
    expect(openInGraph).toHaveBeenCalledExactlyOnceWith();
    expect(screen.getByRole('alert')).toHaveTextContent('No more tabs.');

    for (const root of [
      { ...centre, state: 'removed' as const },
      { ...centre, unresolved: true },
      incarnate(alpha, 'replacement'),
    ]) {
      act(() => {
        binding.say(answer(root));
      });
      expect(screen.queryByRole('button', { name: 'Open in Graph' })).toBeNull();
      expect(screen.queryByRole('alert')).toBeNull();
    }

    // The graph is withheld, never the relationships: while the answer is paused or being read again the list stands in, and the switch stays, still on the choice the person made.
    for (const withheld of [
      stateOf({ freshness: 'paused' }),
      stateOf({ phase: 'loading', freshness: 'stale', coverage: 'unknown' }),
    ]) {
      act(() => {
        binding.say(answer(), withheld);
      });
      expect(screen.queryByRole('group', { name: /^Relationship graph/ })).toBeNull();
      expect(rowsOf('Owns')).toHaveLength(1);
      expect(showGraph()).toBeChecked();
      // It takes the graph's own seat, which has one size: the card neither shrinks nor grows while the graph is away.
      expect(
        screen.getByRole('list', { name: 'Owns' }).closest('[data-graph-seat]'),
      ).not.toBeNull();
      act(() => {
        binding.say(answer());
      });
      expect(graph().closest('[data-graph-seat]')).not.toBeNull();
      expect(screen.queryByRole('list', { name: 'Owns' })).toBeNull();
    }

    // A read that lost to a newer version withholds nothing.
    act(() => {
      binding.sayState(
        stateOf({
          phase: 'unavailable',
          freshness: 'stale',
          error: {
            code: 'UNAVAILABLE',
            class: 'offline',
            reason: 'population_changed',
            message: 'Resources changed while the graph was being read.',
          },
        }),
      );
    });
    expect(graph()).toBeInTheDocument();
    act(() => {
      binding.say(
        answer(),
        stateOf({
          phase: 'denied',
          error: { code: 'FORBIDDEN', class: 'denied', message: 'Access refused.' },
        }),
      );
    });
    expect(screen.queryByRole('group', { name: /^Relationship graph/ })).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('Access refused.');
  });
});

describe('what a row opens', () => {
  const GADGET = {
    plugin: 'acme',
    connection: 'north',
    reference: { address: { provider: 'acme', type: 'gadgets', scope: [], id: 'g' } },
  };

  it('is the page that shows the resource: a click on its name opens the resource as a link does, and the link shows the address of its page', async () => {
    const double = await open(neighbourhood([alpha, node('gadgets', 'g', 1)], uses(1)));

    const link = within(screen.getByRole('list', { name: 'Uses' })).getByRole('link', {
      name: 'Gadget g',
    });
    expect(link).toHaveAttribute('href', '#/acme/gadget?connection=north&name=g');
    await double.user.click(link);
    expect(double.onOpen).toHaveBeenCalledTimes(1);
    expect(double.onOpen).toHaveBeenCalledWith(
      expect.objectContaining(GADGET),
      expect.objectContaining({ button: 0 }),
    );
  });

  it("is a page of another plugin too, when the resource is another plugin's: the row names the plugin that serves it, and the window finds its page", async () => {
    const abroad = node('gadgets', 'z', 1);
    const double = await open(
      neighbourhood(
        [alpha, { ...abroad, resource: { ...abroad.resource, pluginID: 'other' } }],
        uses(1),
      ),
    );

    const link = within(screen.getByRole('list', { name: 'Uses' })).getByRole('link');
    expect(link).toHaveAttribute('href', '#/other/gadget?connection=north&name=z');
    await double.user.click(link);
    expect(double.onOpen).toHaveBeenCalledWith(
      expect.objectContaining({ plugin: 'other', connection: 'north' }),
      expect.anything(),
    );
  });

  it('opens in another tab with a modified click, as a link does: the window is told what the person did', async () => {
    const double = await open(neighbourhood([alpha, node('gadgets', 'g', 1)], uses(1)));

    await double.user.keyboard('{Meta>}');
    await double.user.click(within(screen.getByRole('list', { name: 'Uses' })).getByRole('link'));
    await double.user.keyboard('{/Meta}');
    expect(double.onOpen).toHaveBeenCalledWith(
      expect.anything(),
      expect.objectContaining({ metaKey: true }),
    );
  });

  it('is the same from the keyboard: the name is one Tab stop and Enter on it opens the resource, and the marks of the row are Tab stops of their own after it', async () => {
    const double = await open(
      neighbourhood([alpha, node('gadgets', 'g', 1, 'live', [], true)], uses(1)),
    );

    const [row] = rowsOf('Uses');
    const link = within(row).getByRole('link');
    await double.user.tab();
    expect(screen.getByRole('radio', { name: 'List' })).toHaveFocus();
    await double.user.tab();
    expect(link).toHaveFocus();
    await double.user.keyboard('{Enter}');
    expect(double.onOpen).toHaveBeenCalledTimes(1);
    await double.user.tab();
    expect(within(row).getByRole('img', { name: 'Only referenced' })).toHaveFocus();
  });

  it('is nothing for one that was removed and one whose name holds another object: each is plain text with no control, which a person does not mistake for one that opens', async () => {
    const double = await open(
      neighbourhood(
        [alpha, node('gadgets', 'gone', 1, 'removed'), node('gadgets', 'other', 1, 'historical')],
        uses(2),
      ),
    );

    const [gone, replaced] = rowsOf('Uses');
    for (const row of [gone, replaced]) {
      expect(row.querySelector('a, button, [aria-disabled]')).toBeNull();
      expect(row.querySelector('[data-ov-part="resource-ref"]')).not.toHaveAttribute(
        'data-ov-state',
      );
    }

    expect(gone).toHaveTextContent('Gadgetgone');
    expect(within(gone).getByRole('img', { name: 'Removed' })).toBeInTheDocument();
    expect(replaced).toHaveTextContent('Gadgetother');
    expect(within(replaced).getByRole('img', { name: 'Replaced' })).toBeInTheDocument();
    // The window was not asked where a resource that is gone opens: it names none.
    expect(double.hrefs).not.toHaveBeenCalled();
  });

  it('opens nothing for a resource that no page of the window shows, and says so by a mark: the name stays, it is no link, and a click does nothing', async () => {
    const double = await open(neighbourhood([alpha, node('sprockets', 's', 1)], uses(1)));

    const [row] = rowsOf('Uses');
    expect(row).toHaveTextContent('Sprockets');
    expect(row.querySelector('a')).toBeNull();
    expect(row.querySelector('[data-ov-part="resource-ref"]')).toHaveAttribute(
      'data-ov-state',
      'unavailable',
    );
    expect(within(row).getByRole('img', { name: 'No page' })).toBeInTheDocument();
    await double.user.click(within(row).getByText('s'));
    expect(double.onOpen).not.toHaveBeenCalled();
  });

  it('is asked of the window with the resource of the row, by what tells it apart and with no authority, for each row drawn', async () => {
    const double = await open(
      neighbourhood([alpha, node('gadgets', 'g', 1, 'live', [['bay', 'east']])], uses(1)),
    );

    expect(double.hrefs).toHaveBeenCalledWith({
      plugin: 'acme',
      connection: 'north',
      reference: {
        address: {
          provider: 'acme',
          type: 'gadgets',
          scope: [{ dimension: 'bay', value: 'east' }],
          id: 'g',
        },
      },
    });
  });
});

describe('what a row says of how it is related', () => {
  it('reads as one sentence with the name of its group, from either end: "Owns" over a resource that is owned, "Owned by" over the one that owns', async () => {
    await open(
      neighbourhood(
        [alpha, node('widgets', 'owner', -1), node('gadgets', 'child', 1)],
        // The owned resource holds `owns`, so each edge comes with its words: "owned by", from the resource that is owned to its owner.
        [
          link(1, 0, 'owns', { sense: 'inverse', label: 'owned by' }),
          link(0, 2, 'owns', { sense: 'inverse', label: 'owned by' }),
        ],
      ),
    );

    expect(screen.getAllByRole('heading', { level: 3 }).map((head) => head.textContent)).toEqual([
      'Owned by',
      'Owns',
    ]);
    // The owner is "Owned by" over it, and says "owned by" as the group does: alpha is the one that holds the relationship.
    const [owner] = rowsOf('Owned by');
    expect(owner?.querySelector('[data-ov-part="resource-ref"]')).toHaveTextContent('Widgetowner');
    expect(owner?.querySelector('[data-relationship-detail]')).toHaveTextContent('owned by');
    // The child holds it, and its "owned by" is the other way round from "Owns": the row says what it is, and the group says how it is owned.
    const [child] = rowsOf('Owns');
    expect(child).toHaveTextContent('child');
    expect(child).toHaveTextContent('Gadget');
    expect(child).not.toHaveTextContent('owned by');
  });
});

describe('what it says of the resource and of how far to trust what it lists', () => {
  it('says no total for an empty answer that could be only partly observed, and is drawn by its mark and not as 0', async () => {
    await open(neighbourhood([alpha], [], { partial: true }));

    expect(within(section()!).getByRole('img', { name: 'Partly observed' })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="count-box"]')).toBeNull();
  });

  it('gives the counts of the groups as at least what they say, and none for the section, when a connection was not read', async () => {
    await open(
      neighbourhood([alpha, ...gadgets(2)], uses(2), {
        skipped: [{ plugin: 'acme', connection: 'south', reason: 'notObserved' }],
      }),
    );

    expect(within(section()!).getByRole('img', { name: /Not read just now/ })).toBeInTheDocument();
    expect(section()?.querySelector('[data-ov-part="lane"] [data-ov-part="count-box"]')).toBeNull();
    expect(
      within(screen.getByRole('region', { name: 'Uses' })).getByText('2+'),
    ).toBeInTheDocument();
  });

  it('says a resource that no longer exists is removed, and draws the section for it though nothing is related', async () => {
    await open(neighbourhood([node('widgets', 'alpha', 0, 'removed')]));

    expect(within(section()!).getByRole('img', { name: 'Removed' })).toBeInTheDocument();
  });

  it('says a resource that only a live read cited is only referenced, and not that it does not exist: the walk did not check', async () => {
    await open(
      neighbourhood(
        [alpha, node('gadgets', 'g', 1, 'removed', [], true)],
        [link(0, 1, 'uses', { origin: 'live', from: '' })],
      ),
    );

    const row = within(screen.getByRole('list', { name: 'Uses' })).getByRole('listitem');
    expect(within(row).getByRole('img', { name: 'Only referenced' })).toBeInTheDocument();
    expect(within(row).queryByRole('img', { name: 'Not found' })).toBeNull();
  });

  it('says of a row that was read live only what is true of the row, and nothing of the connection', async () => {
    await open(
      neighbourhood(
        [alpha, ...gadgets(2)],
        [link(0, 1, 'uses'), link(0, 2, 'uses', { origin: 'live', from: '' })],
      ),
    );

    const live = within(section()!).getByRole('img', { name: 'Live' });
    expect(live).toHaveAccessibleDescription(/as it is now/);
    expect(live).not.toHaveAccessibleDescription(/recorded/);
  });

  it('lets the marks of a row take focus from the keyboard, so that what they say can be reached', async () => {
    const double = await open(
      neighbourhood([alpha, node('sprockets', 's', 1, 'live', [], true)], uses(1)),
    );

    await double.user.tab();
    expect(screen.getByRole('radio', { name: 'List' })).toHaveFocus();
    await double.user.tab();
    expect(
      within(screen.getByRole('list', { name: 'Uses' })).getByRole('img', {
        name: 'Only referenced',
      }),
    ).toHaveFocus();
  });

  it('is not marked while the host keeps the answer current', async () => {
    await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));

    expect(mark()).toBeNull();
  });

  it("draws the mark of a page that is not live once the kit's grace has passed, when the host does not keep the answer current", async () => {
    vi.useFakeTimers();
    try {
      await open(neighbourhood([alpha, ...gadgets(1)], uses(1)), {
        state: stateOf({ freshness: 'stale' }),
      });
      expect(screen.getByRole('list', { name: 'Uses' })).toBeInTheDocument();
      expect(
        mark(),
        'a page that has not been told for a moment is on its way to being told',
      ).toBeNull();

      act(() => {
        vi.advanceTimersByTime(GRACE_MS);
      });
      expect(mark()).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('says a read that is paused for a window that is hidden by the same mark: the host keeps nothing current for it', async () => {
    vi.useFakeTimers();
    try {
      await open(neighbourhood([alpha, ...gadgets(1)], uses(1)), {
        state: stateOf({ freshness: 'paused' }),
      });
      act(() => {
        vi.advanceTimersByTime(GRACE_MS);
      });
      expect(mark()).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('a read that failed', () => {
  const mapped = (
    error: { readonly code: string; readonly message: string },
    over: Partial<DataState> = {},
  ) =>
    stateOf({
      phase: 'failed',
      freshness: 'stale',
      coverage: 'unknown',
      error: { class: 'offline', ...error },
      ...over,
    });
  const named: ResourceReference = { ...REQUEST.reference, incarnation: 'old' };

  it.each([
    ['TIMEOUT', 'timed out'],
    ['CONNECTION_NOT_STARTED', 'Start the connection'],
    ['UNAVAILABLE', 'Check the connection'],
  ])('explains %s without claiming the graph is indexing', async (code, hint) => {
    await open(undefined, {
      state: mapped(
        { code, message: 'This data cannot be reached right now.' },
        { phase: 'unavailable' },
      ),
    });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(code);
    expect(alert).toHaveTextContent(hint);
    expect(alert).not.toHaveTextContent(/indexing/i);
  });

  it('keeps the answer it has where a read lost to a newer version of what it read, and says no failure of it', async () => {
    const double = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));
    const shown = section()?.textContent;

    await act(async () => {
      double.binding.sayState(
        mapped(
          { code: 'UNAVAILABLE', message: 'Resources changed while the graph was being read.' },
          {
            phase: 'unavailable',
            error: {
              code: 'UNAVAILABLE',
              class: 'offline',
              reason: 'population_changed',
              message: 'Resources changed while the graph was being read.',
            },
          },
        ),
      );
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(section()?.textContent).toBe(shown);
  });

  // The host says so while it has not listed a kind yet, and tells the window when it has: nothing failed.
  const notObserved = stateOf({
    phase: 'unavailable',
    freshness: 'stale',
    coverage: 'unknown',
    error: {
      code: 'UNAVAILABLE',
      class: 'offline',
      reason: 'not_observed',
      message: 'The graph has no current listing for this resource type.',
    },
  });
  const failedReads = () =>
    activity.getSnapshot().recent.filter((work) => work.outcome === 'failed').length;

  it('says nothing of a kind that is not read yet, and draws the answer the host gives by itself when it is', async () => {
    const before = failedReads();
    const double = await open(undefined, { state: notObserved });

    expect(section()).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(activity.getSnapshot().running).toEqual([]);
    expect(failedReads()).toBe(before);

    await act(async () => {
      double.binding.say(neighbourhood([alpha, ...gadgets(1)], uses(1)), stateOf());
    });
    expect(section()).not.toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(double.binding.refreshed()).toBe(0);
  });

  // The host may have refused or let go of its watch of the read: then nothing tells the window, and only its own ask takes one again.
  it('asks again every half minute while it waits, and no more once it has an answer', async () => {
    vi.useFakeTimers();
    try {
      const double = await open(undefined, { state: notObserved });
      const after = async (ms: number) =>
        act(async () => {
          await vi.advanceTimersByTimeAsync(ms);
        });

      await after(29_999);
      expect(double.binding.refreshed()).toBe(0);
      await after(1);
      expect(double.binding.refreshed()).toBe(1);
      await after(30_000);
      expect(double.binding.refreshed()).toBe(2);

      await act(async () => {
        double.binding.say(neighbourhood([alpha, ...gadgets(1)], uses(1)), stateOf());
      });
      await after(120_000);
      expect(double.binding.refreshed()).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps the answer it has while the kind is not read for a moment', async () => {
    const double = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));
    const shown = section()?.textContent;

    await act(async () => {
      double.binding.sayState(notObserved);
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(section()?.textContent).toBe(shown);
  });

  it('says the failure of a kind that the host has stopped reading', async () => {
    const double = await open(undefined, { state: notObserved });

    await act(async () => {
      double.binding.sayInfo(
        info({
          recording: recording({ types: [{ type: 'widgets', state: 'stopped', partial: false }] }),
        }),
      );
    });
    expect(screen.getByRole('alert')).toHaveTextContent('not_observed');
  });

  it('shows the host diagnosis and searchable reason instead of generic connection advice', async () => {
    await open(undefined, {
      state: stateOf({
        phase: 'unavailable',
        error: {
          code: 'TIMEOUT',
          class: 'offline',
          reason: 'declarations',
          message: 'Reading relationship declarations timed out.',
        },
      }),
    });
    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(
      'Reading relationship declarations timed out. · TIMEOUT · declarations',
    );
    expect(alert).not.toHaveTextContent('Retry after connection startup');
  });

  it('draws no section for a kind that is outside the graph, and reports no failure', async () => {
    await open(undefined, {
      state: stateOf({
        phase: 'unavailable',
        error: {
          code: 'UNSUPPORTED',
          class: 'invalid',
          reason: 'outside_graph',
          message: 'This data could not be read.',
        },
      }),
    });

    expect(screen.queryByRole('heading', { name: 'Relationships' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  });

  it("hides the object's section when the reference names an incarnation that is gone, until the page changes identity, and asks the host for nothing again", async () => {
    const double = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)), {
      request: { ...REQUEST, reference: named },
    });
    expect(section()).not.toBeNull();

    await act(async () => {
      double.binding.say(
        undefined,
        stateOf({ phase: 'not-found', freshness: 'stale', coverage: 'unknown' }),
      );
    });
    expect(section()).toBeNull();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(double.binding.refreshed()).toBe(0);
    expect(double.bound).toHaveLength(1);
  });

  it('still offers Retry when a read of an object by address alone is not found, and Retry asks the host and the plugin again', async () => {
    const double = await open(undefined, {
      state: stateOf({ phase: 'not-found', freshness: 'stale', coverage: 'unknown' }),
    });

    expect(screen.getByRole('alert')).toHaveTextContent('Couldn’t read relationships');
    await double.user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(double.binding.refreshed()).toBe(1);
    expect(double.bound).toHaveLength(2);
    expect(double.named()).toBe(2);
  });

  it("says the host's sentence with a Retry, which reads again, and draws the answer the host says next", async () => {
    const double = await open(undefined, {
      state: mapped(
        { code: 'UNAVAILABLE', message: 'The connection is not connected.' },
        { phase: 'unavailable' },
      ),
    });

    expect(screen.getByRole('alert')).toHaveTextContent('Couldn’t read relationships');
    expect(screen.getByRole('alert')).toHaveTextContent('The connection is not connected.');
    await double.user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(double.binding.refreshed()).toBe(1);
    expect(double.bound).toHaveLength(2);
    expect(double.named()).toBe(2);

    await act(async () => {
      double.binding.say(neighbourhood([alpha, ...gadgets(1)], uses(1)), stateOf());
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('list', { name: 'Uses' })).toBeInTheDocument();
  });

  it.each([
    ['INVALID_REQUEST', 'failed', 'Name a plugin and a connection together, or neither.'],
    ['UNSUPPORTED', 'failed', 'The connection does not support this read.'],
    ['FORBIDDEN', 'denied', 'Access to this data was refused.'],
    ['UNAUTHORIZED', 'denied', 'The window is not signed in.'],
  ] as const)(
    'offers no Retry for a %s, which asking again cannot change',
    async (code, phase, message) => {
      await open(undefined, { state: mapped({ code, message }, { phase }) });

      expect(screen.getByRole('alert')).toHaveTextContent(message);
      expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    },
  );

  it.each(['UNAVAILABLE', 'RESET_REQUIRED', 'RESOURCE_LIMIT', 'INTERNAL'] as const)(
    'offers a Retry for a %s, which asking again can change',
    async (code) => {
      await open(undefined, { state: mapped({ code, message: 'It failed.' }) });

      expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    },
  );

  it('draws what a binding that is no longer allowed to read says, and no rows of what it held before', async () => {
    const double = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));
    expect(rowsOf('Uses')).toHaveLength(1);

    await act(async () => {
      double.binding.say(
        undefined,
        mapped(
          { code: 'FORBIDDEN', message: 'Access to this data was refused.' },
          { phase: 'denied' },
        ),
      );
    });
    expect(screen.queryByRole('list', { name: 'Uses' })).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('Access to this data was refused.');
  });
});

describe('when it asks', () => {
  it('binds the object once when it is drawn, and not again for a render with the same object', async () => {
    const double = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));

    await act(async () => {
      double.view.rerender(double.element({ ...REQUEST }));
    });
    await act(async () => {
      double.view.rerender(double.element(REQUEST));
    });
    expect(double.bound).toHaveLength(1);
    expect(double.binding.asked).toHaveLength(1);
    expect(double.binding.infos).toEqual([{ pluginID: 'acme', route: { connection: 'north' } }]);
    expect(double.named()).toBe(1);
  });

  it("asks the host to read again, and the plugin for its names again, when the page's Refresh is asked", async () => {
    const { binding, refreshes, named } = await open(
      neighbourhood([alpha, ...gadgets(1)], uses(1)),
    );

    await act(async () => {
      refreshes.ask();
    });
    expect(binding.refreshed()).toBe(1);
    expect(named()).toBe(2);
  });

  it('asks the plugin for its names again when what the host records of the connection changes, and not for the first thing it says of it nor for what is not about the kinds', async () => {
    const { binding, named } = await open(neighbourhood([alpha, ...gadgets(1)], uses(1)));
    expect(named()).toBe(1);

    const recorded = recording();
    await act(async () => {
      binding.sayInfo(info({ recording: recorded }));
    });
    expect(named(), 'the first answer says what is recorded now').toBe(1);

    await act(async () => {
      binding.sayInfo(info({ recording: recording(), historyStart: '2000000' }));
    });
    expect(named(), 'the same kinds are recorded: nothing about them changed').toBe(1);

    await act(async () => {
      binding.sayInfo(info({ recording: recording({ connected: false }) }));
    });
    expect(named()).toBe(2);
    expect(binding.refreshed(), 'the names are asked again, and the answer is not read again').toBe(
      0,
    );
  });

  it('draws the answer with the types as their own names when the catalog cannot be read, and asks the catalog again for the next Refresh', async () => {
    const { binding, refreshes, named } = await open(
      neighbourhood([alpha, node('gadgets', 'g', 1)], uses(1)),
      { catalog: 'fails' },
    );

    expect(rowsOf('Uses')[0]).toHaveTextContent('gadgets');
    await act(async () => {
      refreshes.ask();
    });
    expect(binding.refreshed()).toBe(1);
    expect(named()).toBe(2);
  });
});
