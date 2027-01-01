import {
  act,
  cleanup,
  fireEvent,
  isInaccessible,
  render,
  screen,
  within,
} from '@testing-library/react';
import { Profiler, useState, type ReactNode } from 'react';
import { renderToString } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DataView } from '../DataView';
import { MenuHost } from '../Menu';
import { Sheet } from '../Sheet';
import { Tabs } from '../Tabs';
import { ViewFrame } from '../ViewFrame';
import { WorkspaceToolbar } from '../WorkspaceToolbar';
import { PageLineProvider } from './line';
import { PageHeader, PageLiveProvider, PageTileProvider, type PageHeaderProps } from './PageHeader';

const noop = () => undefined;
const command = (id: string, label: string, rest: Record<string, unknown> = {}) => ({
  id,
  label,
  onSelect: noop,
  ...rest,
});

/** What the line leaves the facts, in px. */
function leaves(room: number) {
  vi.spyOn(Element.prototype, 'getClientRects').mockReturnValue([
    new DOMRect(),
  ] as unknown as DOMRectList);
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    const width = this.getAttribute('data-ov-line-seat') === 'facts' ? room : 0;
    return new DOMRect(0, 0, this.hasAttribute('data-ov-fact') ? 90 : width, 20);
  });
}

const dialogs = HTMLDialogElement.prototype as { showModal?: () => void };
dialogs.showModal ??= function showModal(this: HTMLDialogElement) {
  this.open = true;
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const under = (children: ReactNode) => (
  <MenuHost>
    <PageLineProvider>{children}</PageLineProvider>
  </MenuHost>
);

const list = (props: Partial<PageHeaderProps> = {}, toolbar = true) => (
  <DataView<{ id: string }>
    label="Items"
    header={<PageHeader title="Items" {...props} />}
    toolbar={
      toolbar ? (
        <WorkspaceToolbar label="Search and filter items">
          <input type="search" aria-label="Search items" />
        </WorkspaceToolbar>
      ) : undefined
    }
    table={{ rows: [{ id: 'a' }], getRowKey: ({ id }) => id, columns: [] }}
    footer={{ shown: 1, total: { kind: 'exact', value: 1 }, noun: 'item', plural: 'items' }}
  />
);

const object = (props: Partial<PageHeaderProps> = {}) => (
  <ViewFrame
    label="Item content"
    header={<PageHeader title="orders-api" {...props} />}
    tabs={
      <Tabs
        label="Sections"
        id="sections"
        selected="overview"
        onSelect={noop}
        tabs={[
          { id: 'overview', label: 'Overview' },
          { id: 'events', label: 'Events' },
        ]}
      />
    }
  >
    Content
  </ViewFrame>
);

const part = (name: string) =>
  document.querySelector<HTMLElement>(`[data-ov-part="${name}"], [data-ov-line-seat="${name}"]`)!;
const lineOf = () => within(part('page-line'));
const menu = (title: string) => {
  fireEvent.click(screen.getByRole('button', { name: `More actions for ${title}` }));
  return screen.getAllByRole('menuitem', { hidden: true }).map((item) => item.textContent);
};

const FRAMES = [
  ['the toolbar of a list', list, 'Items'],
  ['the line of the tabs', object, 'orders-api'],
  [
    'a line of its own',
    (props: Partial<PageHeaderProps>) => <PageHeader title="Alone" {...props} />,
    'Alone',
  ],
] as const;

describe.each(FRAMES)('the header of a page in %s', (_name, page, title) => {
  it('has one heading, the primary command and Refresh in the line, and every other command in the menu, once, the ones that destroy last', () => {
    render(
      under(
        page({
          commands: {
            primary: command('create', 'Create'),
            secondary: ['One', 'Two', 'Three', 'Four', 'Five'].map((label) =>
              command(label.toLowerCase(), label),
            ),
            danger: command('delete', 'Delete'),
            utility: command('refresh', 'Refresh'),
            menu: [
              command('copy', 'Copy name'),
              command('two', 'Two'),
              { ...command('drop', 'Drop'), destructive: true },
            ],
          },
          extendMenu: {
            present: true,
            items: () => [{ kind: 'action', id: 'plus', label: 'Added', onSelect: noop }],
          },
        }),
      ),
    );
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
    expect(screen.getByRole('heading', { level: 1, name: title })).not.toBeNull();
    const line = lineOf();
    expect(isInaccessible(line.getByRole('button', { name: 'Create' }))).toBe(false);
    expect(isInaccessible(line.getByRole('button', { name: 'Refresh' }))).toBe(false);
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
    expect(menu(title)).toEqual([
      'One',
      'Two',
      'Three',
      'Four',
      'Five',
      'Copy name',
      'Added',
      'Drop',
      'Delete',
    ]);
  });

  it('runs what is chosen, as the page gives it now', () => {
    const before = vi.fn();
    const now = vi.fn();
    const commands = (onSelect: () => void) => ({
      danger: { id: 'delete', label: 'Delete', onSelect },
    });
    const { rerender } = render(under(page({ commands: commands(before) })));
    menu(title);
    rerender(under(page({ commands: commands(now) })));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Delete', hidden: true }));
    expect(before).not.toHaveBeenCalled();
    expect(now).toHaveBeenCalledOnce();
  });

  it('keeps the targets of a command as a submenu, and does not offer a danger command that is gone', () => {
    const target = { kind: 'action' as const, id: 'a', label: 'orders-api-a', onSelect: noop };
    render(
      under(
        page({
          commands: {
            secondary: [command('shell', 'Shell', { menu: [target] })],
            danger: command('delete', 'Delete', { gone: true }),
          },
        }),
      ),
    );
    expect(menu(title)).toEqual(['Shell']);
    expect(
      screen.getByRole('menuitem', { name: 'Shell', hidden: true }).getAttribute('aria-haspopup'),
    ).toBe('menu');
  });

  it('says why a command cannot be used at the command, and while the page may be out of date holds all but Refresh', () => {
    const { rerender } = render(
      under(
        page({
          commands: {
            primary: command('create', 'Create', { disabledReason: 'You may not create.' }),
            utility: command('refresh', 'Refresh'),
          },
        }),
      ),
    );
    const create = () => lineOf().getByRole('button', { name: 'Create' });
    expect(
      lineOf().getByRole('button', { name: 'Create', description: 'You may not create.' }),
    ).toBe(create());
    expect(create().getAttribute('data-ov-tip')).toBe('You may not create.');
    rerender(
      under(
        page({
          stale: { label: 'May be out of date.', graceMs: 0 },
          commands: {
            primary: command('create', 'Create'),
            danger: command('delete', 'Delete'),
            utility: command('refresh', 'Refresh'),
          },
        }),
      ),
    );
    expect(create().getAttribute('aria-disabled')).toBe('true');
    expect(isInaccessible(lineOf().getByRole('img', { name: 'May be out of date.' }))).toBe(false);
    expect(
      lineOf().getByRole('button', { name: 'Refresh' }).getAttribute('aria-disabled'),
    ).not.toBe('true');
    menu(title);
    expect(
      screen.getByRole('menuitem', { name: 'Delete', hidden: true }).getAttribute('aria-disabled'),
    ).toBe('true');
  });

  it('says its state, its subtitle, its note and every fact, copies and all', () => {
    const onCopy = vi.fn();
    render(
      under(
        page({
          subtitle: 'checkout',
          note: 'Step 1 of 3',
          state: { role: 'running', label: 'Running' },
          facts: [{ text: 'i-0204', copy: { label: 'id', onCopy } }, { text: '3d' }],
        }),
      ),
    );
    expect(screen.getByRole('img', { name: 'Running' }).getAttribute('data-ov-tip')).toBe(
      'Running',
    );
    for (const text of ['checkout', 'Step 1 of 3', 'i-0204', '3d']) {
      expect(isInaccessible(screen.getByText(text))).toBe(false);
    }

    fireEvent.click(screen.getByRole('button', { name: 'Copy id' }));
    expect(onCopy).toHaveBeenCalledOnce();
  });

  it('has the way back', () => {
    const back = vi.fn();
    const far = vi.fn();
    render(
      under(
        page({
          path: [
            { label: 'Acme', onSelect: far },
            { label: 'Items', onSelect: back },
            { label: title },
          ],
        }),
      ),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Items' }));
    expect(back).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByRole('button', { name: 'Pages above' }));
    fireEvent.click(screen.getByRole('menuitem', { name: 'Acme', hidden: true }));
    expect(far).toHaveBeenCalledOnce();
  });

  it('shows work that runs in the place of the primary command, and its failure under the line until it is dismissed', () => {
    const onDismiss = vi.fn();
    const commands = { primary: command('upgrade', 'Upgrade') };
    const work = { title: 'Upgrade orders-api', text: 'Upgrading', onDismiss };
    const { rerender } = render(
      under(page({ commands, operation: { ...work, state: 'running', progress: 0.5 } })),
    );
    expect(lineOf().getByRole('article').textContent).toContain('Upgrading');
    expect(screen.queryByRole('button', { name: 'Upgrade' })).toBeNull();
    rerender(
      under(page({ commands, operation: { ...work, state: 'failed', text: 'It did not start' } })),
    );
    expect(lineOf().queryByRole('article')).toBeNull();
    expect(screen.getAllByRole('article')).toHaveLength(1);
    expect(screen.getByRole('article').textContent).toContain('It did not start');
    expect(isInaccessible(lineOf().getByRole('button', { name: 'Upgrade' }))).toBe(false);
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss: Upgrade orders-api' }));
    expect(onDismiss).toHaveBeenCalledOnce();
    rerender(under(page({ commands, operation: null })));
    expect(screen.queryByRole('article')).toBeNull();
  });

  it('offers how live the values are, and tells the tab its visual and what tells it apart', () => {
    const onVisual = vi.fn();
    const onQualifier = vi.fn();
    const onRefresh = vi.fn();
    render(
      under(
        <PageTileProvider tile={undefined} onVisual={onVisual} onQualifier={onQualifier}>
          <PageLiveProvider
            choice={{
              label: 'Live metrics',
              value: 'on',
              options: [{ id: 'on', label: 'On', face: 'Live' }],
              onChange: noop,
              onRefresh,
            }}
          >
            {page({
              tile: { icon: 'layers', visual: 'mark' },
              qualifier: 'eu',
              commands: { utility: command('refresh', 'Refresh') },
            })}
          </PageLiveProvider>
        </PageTileProvider>,
      ),
    );
    expect(isInaccessible(lineOf().getByRole('button', { name: 'Live metrics: On' }))).toBe(false);
    fireEvent.click(lineOf().getByRole('button', { name: 'Refresh' }));
    expect(onRefresh).toHaveBeenCalledOnce();
    expect(onVisual).toHaveBeenCalledWith('mark', undefined);
    expect(onQualifier).toHaveBeenCalledWith('eu', undefined);
  });

  it('draws no command twice', () => {
    render(under(page({ commands: { primary: command('create', 'Create') } })));
    expect(screen.getAllByRole('button', { name: 'Create' })).toHaveLength(1);
    expect(part('page-line').contains(screen.getByRole('button', { name: 'Create' }))).toBe(true);
  });
});

describe('the seats of a frame', () => {
  it('have the facts in the line where it has room for them, and under it where the name and the tabs take it', () => {
    leaves(300);
    const facts = { facts: [{ text: 'i-0204' }] };
    const { unmount } = render(under(object(facts)));
    expect(part('page-line').contains(screen.getByText('i-0204'))).toBe(true);
    unmount();
    vi.restoreAllMocks();
    leaves(0);
    render(under(object(facts)));
    expect(part('page-line').contains(screen.getByText('i-0204'))).toBe(false);
    expect(part('lead').contains(screen.getByText('i-0204'))).toBe(true);
  });

  it('put the facts under the line, all of them, where one would be cut to nothing', () => {
    leaves(210);
    const facts = ['platform', 'lau3-look-control-plane', 'i-0204'];
    render(
      under(
        object({ facts: facts.map((text) => ({ text, copy: { label: text, onCopy: noop } })) }),
      ),
    );
    for (const text of facts) {
      expect(part('page-line').contains(screen.getByText(text))).toBe(false);
      expect(part('lead').contains(screen.getByText(text))).toBe(true);
    }
  });

  it('are of the page around the header: a hidden page writes into none of the one on screen', () => {
    const both = (first: boolean) =>
      under(
        <>
          <div hidden={!first}>
            {list({ title: 'First', commands: { danger: command('a', 'Delete a') } })}
          </div>
          <div hidden={first}>
            {list({ title: 'Second', commands: { primary: command('b', 'Create b') } })}
          </div>
        </>,
      );
    const { rerender } = render(both(true));
    expect(isInaccessible(screen.getByRole('button', { name: 'More actions for First' }))).toBe(
      false,
    );
    expect(screen.queryByRole('button', { name: 'Create b' })).toBeNull();
    rerender(both(false));
    expect(screen.queryByRole('button', { name: 'More actions for First' })).toBeNull();
    expect(isInaccessible(screen.getByRole('button', { name: 'Create b' }))).toBe(false);
  });

  it('are the first header’s: a second one is whole, and has them once the first is gone', () => {
    const said = vi.spyOn(console, 'error').mockImplementation(noop);
    const two = (first: boolean) =>
      under(
        <ViewFrame label="Item content" header={first ? <PageHeader title="First" /> : <span />}>
          <PageHeader title="Second" commands={{ danger: command('delete', 'Delete') }} />
        </ViewFrame>,
      );
    const { rerender } = render(two(true));
    expect(part('page-line').textContent).toContain('First');
    expect(part('page-line').textContent).not.toContain('Second');
    expect(isInaccessible(screen.getByRole('button', { name: 'Delete' }))).toBe(false);
    expect(said).toHaveBeenCalledOnce();
    act(() => {
      rerender(two(false));
    });
    expect(isInaccessible(screen.getByRole('heading', { name: 'Second' }))).toBe(false);
  });

  it('have what the host puts there first: before the search of a list, and before the commands of an object', () => {
    const before = <button type="button">All groups</button>;
    const commands = { utility: command('refresh', 'Refresh') };
    const { rerender } = render(
      <MenuHost>
        <PageLineProvider before={before}>{list({ commands })}</PageLineProvider>
      </MenuHost>,
    );
    const stops = () =>
      [...part('page-line').querySelectorAll('input, button')].map(
        (stop) => stop.getAttribute('aria-label') ?? stop.textContent,
      );
    expect(stops()).toEqual(['All groups', 'Search items', 'Refresh']);
    rerender(
      <MenuHost>
        <PageLineProvider before={before}>{object({ commands })}</PageLineProvider>
      </MenuHost>,
    );
    expect(stops()).toEqual(['Overview', 'Events', 'All groups', 'Refresh']);
  });

  it('do not say the name that the window says above the page, and still have its heading', () => {
    const page = (said: string) => (
      <MenuHost>
        <PageLineProvider said={said}>{object()}</PageLineProvider>
      </MenuHost>
    );
    const { rerender } = render(page('orders-api'));
    const heading = () => screen.getByRole('heading', { level: 1, name: 'orders-api' }).className;
    const unseen = heading();
    rerender(page('prod-eu'));
    expect(heading()).not.toBe(unseen);
  });

  it('are not for a header of another level, nor for one in a sheet', () => {
    render(
      under(
        <>
          {list({ title: 'Items' })}
          <PageHeader title="Specimen" level={2} commands={{ danger: command('a', 'Delete a') }} />
          <Sheet title="Sheet" onClose={noop}>
            <PageHeader title="In a sheet" commands={{ danger: command('b', 'Delete b') }} />
          </Sheet>
        </>,
      ),
    );
    for (const name of ['Delete a', 'Delete b']) {
      expect(screen.getByRole('button', { name, hidden: true })).not.toBeNull();
    }
  });
});

describe('a frame in a window that asks for no line', () => {
  it.each([
    ['a DataView', list],
    ['a ViewFrame', object],
  ])('is drawn once for one change, and once at first: %s', (_name, frame) => {
    const onRender = vi.fn();
    const drawn = (props: Partial<PageHeaderProps>) => (
      <MenuHost>
        <Profiler id="frame" onRender={onRender}>
          {frame(props)}
        </Profiler>
      </MenuHost>
    );
    const { rerender } = render(drawn({}));
    expect(onRender.mock.calls.map(([, phase]) => phase as unknown)).toEqual(['mount']);

    for (const subtitle of ['one', 'two', 'three']) {
      onRender.mockClear();
      rerender(drawn({ subtitle }));
      expect(screen.getByText(subtitle)).toBeDefined();
      expect(onRender.mock.calls.map(([, phase]) => phase as unknown)).toEqual(['update']);
    }
  });
});

describe('no command is lost', () => {
  /** What a person can reach: the buttons that act, and what the menu holds, by its words. */
  const reachable = (title: string): readonly string[] => {
    const group = screen.queryByRole('group', { name: `${title} commands` });
    const buttons = group === null ? [] : within(group).queryAllByRole('button');
    const more = buttons.find((one) => one.getAttribute('aria-label')?.startsWith('More actions'));
    const words = buttons
      .filter((one) => one !== more)
      .map((one) => one.getAttribute('aria-label') ?? one.textContent);
    if (more !== undefined) {
      fireEvent.click(more);
      words.push(
        ...screen.getAllByRole('menuitem', { hidden: true }).map((item) => item.textContent),
      );
    }

    return words.sort();
  };

  // What a page can offer. A menu entry can repeat a button or a secondary command, and a danger command can be gone.
  const SECONDARY = ['One', 'Two', 'Three', 'Four'].map((label, index) =>
    command(
      label.toLowerCase(),
      label,
      index === 1
        ? { menu: [{ kind: 'action' as const, id: 'target', label: 'Target', onSelect: noop }] }
        : {},
    ),
  );
  const DANGER = {
    none: undefined,
    there: command('delete', 'Delete'),
    gone: command('delete', 'Delete', { gone: true }),
  };
  const ENTRIES = {
    none: [],
    own: [command('copy', 'Copy name')],
    repeated: [command('two', 'Two'), command('create', 'Create')],
    destroying: [command('copy', 'Copy name'), { ...command('drop', 'Drop'), destructive: true }],
  };
  type Mix = readonly [
    primary: boolean,
    secondary: number,
    danger: keyof typeof DANGER,
    utility: boolean,
    entries: keyof typeof ENTRIES,
    added: boolean,
  ];
  const YES_NO = [true, false];
  /** Each kind of command at least once in each of its states, the two that repeat another with that other there and without it, and each kind alone. All 480 are drawn at night (`probes/line-mixes-probe.mjs`). */
  const mixes: readonly Mix[] =
    process.env.EVERY_MIX === undefined
      ? [
          [true, 4, 'there', true, 'destroying', true],
          [true, 3, 'there', false, 'repeated', true],
          [true, 2, 'gone', true, 'own', false],
          [false, 1, 'none', false, 'repeated', false],
          [false, 0, 'none', false, 'none', false],
          // Each kind alone: what is drawn at all hangs on every one of them.
          [true, 0, 'none', false, 'none', false],
          [false, 1, 'none', false, 'none', false],
          [false, 0, 'there', false, 'none', false],
          [false, 0, 'none', true, 'none', false],
          [false, 0, 'none', false, 'own', false],
          [false, 0, 'none', false, 'none', true],
        ]
      : YES_NO.flatMap((primary) =>
          [0, 1, 2, 3, 4].flatMap((secondary) =>
            (['none', 'there', 'gone'] as const).flatMap((danger) =>
              YES_NO.flatMap((utility) =>
                (['none', 'own', 'repeated', 'destroying'] as const).flatMap((entries) =>
                  YES_NO.map((added): Mix => [primary, secondary, danger, utility, entries, added]),
                ),
              ),
            ),
          ),
        );
  const cases = mixes.map(
    ([primary, secondary, danger, utility, entries, added]): Partial<PageHeaderProps> => ({
      commands: {
        primary: primary ? command('create', 'Create') : undefined,
        secondary: SECONDARY.slice(0, secondary),
        danger: DANGER[danger],
        utility: utility ? command('refresh', 'Refresh') : undefined,
        menu: ENTRIES[entries],
      },
      extendMenu: added
        ? {
            present: true,
            items: () => [{ kind: 'action' as const, id: 'plus', label: 'Added', onSelect: noop }],
          }
        : undefined,
    }),
  );

  it.each(FRAMES)('in %s', (_name, page, title) => {
    const different = cases.flatMap((props) => {
      const whole = render(<MenuHost>{page(props)}</MenuHost>);
      const before = reachable(title);
      whole.unmount();
      const lined = render(under(page(props)));
      const after = reachable(title);
      lined.unmount();
      return JSON.stringify(before) === JSON.stringify(after) ? [] : [{ before, after }];
    });
    expect(different).toEqual([]);
  });
});

describe('a frame whose parts come and go', () => {
  const Typed = () => {
    const [text, setText] = useState('');
    return (
      <input
        type="search"
        aria-label="Search items"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
        }}
      />
    );
  };
  const field = () => screen.getByRole<HTMLInputElement>('searchbox', { name: 'Search items' });
  const listOf = (header: ReactNode, toolbar: ReactNode) =>
    under(
      <DataView<{ id: string }>
        label="Items"
        header={header}
        toolbar={toolbar}
        table={{ rows: [], getRowKey: ({ id }) => id, columns: [] }}
        footer={{ shown: 0, total: { kind: 'exact', value: 0 }, noun: 'item', plural: 'items' }}
      />,
    );
  const search = (
    <WorkspaceToolbar label="Search">
      <Typed />
    </WorkspaceToolbar>
  );

  it('keeps what is typed in a toolbar, and the focus, when its header comes and goes', () => {
    const { rerender } = render(listOf(undefined, search));
    const before = field();
    before.focus();
    fireEvent.change(before, { target: { value: 'ord' } });
    for (const header of [<PageHeader key="h" title="Items" />, undefined]) {
      rerender(listOf(header, search));
      expect(field()).toBe(before);
      expect(field().value).toBe('ord');
      expect(document.activeElement).toBe(before);
    }
  });

  it('keeps the commands of a header, and the focus, when its toolbar comes', () => {
    const header = (
      <PageHeader title="Items" commands={{ utility: command('refresh', 'Refresh') }} />
    );
    const { rerender } = render(listOf(header, undefined));
    const refresh = screen.getByRole('button', { name: 'Refresh' });
    refresh.focus();
    rerender(listOf(header, search));
    expect(screen.getByRole('button', { name: 'Refresh' })).toBe(refresh);
    expect(document.activeElement).toBe(refresh);
  });

  it('keeps the section and the tabs of an object when its header comes', () => {
    const framed = (header: ReactNode) =>
      under(
        <ViewFrame
          label="Item content"
          header={header}
          tabs={
            <Tabs
              label="Sections"
              id="late"
              selected="a"
              onSelect={noop}
              tabs={[{ id: 'a', label: 'Overview' }]}
            />
          }
        >
          <Typed />
        </ViewFrame>,
      );
    const { rerender } = render(framed(undefined));
    const [before, tab] = [field(), screen.getByRole('tab', { name: 'Overview' })];
    before.focus();
    rerender(framed(<PageHeader title="orders-api" />));
    expect(field()).toBe(before);
    expect(screen.getByRole('tab', { name: 'Overview' })).toBe(tab);
    expect(document.activeElement).toBe(before);
  });

  it.each([
    ['of a list', (header: ReactNode) => listOf(header, search), 'searchbox'],
    [
      'of an object',
      (header: ReactNode) =>
        under(
          <ViewFrame
            label="Item content"
            header={header}
            tabs={
              <Tabs
                label="Sections"
                id="own"
                selected="a"
                onSelect={noop}
                tabs={[{ id: 'a', label: 'Overview' }]}
              />
            }
          />,
        ),
      'tab',
    ],
  ] as const)(
    'is as ever for a header of a page’s own %s: before the rest, and no line',
    (_name, page, role) => {
      render(page(<strong>Mine</strong>));
      expect(document.querySelector('[data-ov-line]')).toBeNull();
      expect(
        screen.getByText('Mine').compareDocumentPosition(screen.getByRole(role)) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).not.toBe(0);
    },
  );
});

describe('the focus when work starts from the line', () => {
  const work = { title: 'Upgrade orders-api', text: 'Upgrading' };
  it.each(FRAMES)('goes from the command to the work and back, in %s', (_name, page) => {
    const commands = { primary: command('upgrade', 'Upgrade') };
    const { rerender } = render(under(page({ commands, operation: null })));
    screen.getByRole('button', { name: 'Upgrade' }).focus();
    rerender(under(page({ commands, operation: { ...work, state: 'running' } })));
    const focused = document.activeElement;
    expect(focused).toBe(screen.getByRole('group', { name: work.title }));
    expect(focused?.matches('article, article *')).toBe(false);
    rerender(under(page({ commands, operation: null })));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Upgrade' }));
  });

  it('stays where the person is', () => {
    const page = (running: boolean) =>
      under(
        <>
          <input aria-label="Elsewhere" />
          {list({
            commands: { primary: command('upgrade', 'Upgrade') },
            operation: running ? { ...work, state: 'running' } : null,
          })}
        </>,
      );
    const { rerender } = render(page(false));
    const elsewhere = screen.getByRole('textbox', { name: 'Elsewhere' });
    elsewhere.focus();
    rerender(page(true));
    rerender(page(false));
    expect(document.activeElement).toBe(elsewhere);
  });
});

describe('a line while work runs', () => {
  const work = { title: 'Scale orders-api', text: 'Queued', state: 'queued' as const };
  const scale = { primary: command('scale', 'Scale') };

  it('keeps the room of the commands, which are out of reach, and offers the same ones after it', () => {
    const { rerender } = render(under(object({ commands: scale, operation: null })));
    const scaled = screen.getByRole('button', { name: 'Scale' });
    rerender(under(object({ commands: scale, operation: work })));
    expect(scaled.isConnected).toBe(true);
    expect(isInaccessible(scaled)).toBe(true);
    expect(scaled.closest('[inert]')).not.toBeNull();
    rerender(under(object({ commands: scale, operation: null })));
    expect(screen.getByRole('button', { name: 'Scale' })).toBe(scaled);
    expect(scaled.closest('[inert]')).toBeNull();
  });
});

describe('the small things of a line', () => {
  it('a header is drawn on a server, where nothing asks for a line', () => {
    expect(renderToString(<PageHeader title="orders-api" />)).toContain('orders-api');
  });

  it('leaves no empty header behind', () => {
    render(under(object({ commands: { utility: command('refresh', 'Refresh') } })));
    for (const header of document.querySelectorAll('header')) {
      expect(header.textContent).not.toBe('');
    }
  });

  it('has a Delete with targets last too, and its targets destroy', () => {
    const target = { kind: 'action' as const, id: 'a', label: 'orders-api-a', onSelect: noop };
    render(
      under(
        list({
          commands: {
            secondary: [command('one', 'One')],
            danger: command('delete', 'Delete', { menu: [target] }),
          },
          extendMenu: {
            present: true,
            items: () => [{ kind: 'action', id: 'plus', label: 'Added', onSelect: noop }],
          },
        }),
      ),
    );
    expect(menu('Items')).toEqual(['One', 'Added', 'Delete']);
    expect(
      screen
        .getByRole('menuitem', { name: 'Delete', hidden: true })
        .getAttribute('aria-description'),
    ).toBe('Destructive action');
  });

  it('cuts a name between characters, never inside one', () => {
    const family = '👩‍👩‍👧‍👦';
    render(under(object({ title: `orders-api-of-the-${family}12` })));
    const heading = screen.getByRole('heading', { level: 1 });
    expect([...heading.children].some(({ textContent }) => textContent.includes(family))).toBe(
      true,
    );
  });
});
