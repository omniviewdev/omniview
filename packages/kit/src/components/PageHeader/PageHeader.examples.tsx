import {
  Button,
  DataView,
  LinkProvider,
  PageHeader,
  PageLineProvider,
  SearchField,
  Stack,
  TabPanel,
  Tabs,
  ViewFrame,
  WorkspaceToolbar,
  type MenuItem,
  type PageHeaderCommands,
  type PageOperation,
} from '@omniviewdev/kit';
import { useEffect, useRef, useState } from 'react';
import styles from './PageHeader.examples.module.css';

const noop = () => undefined;

// The commands of a detail page, in the one order the design allows (design 12 PH2): the primary, at most two secondaries, the danger command, the
// Refresh utility, and the overflow menu last. Nothing here is wired to anything: a consumer's callbacks do the work.
const detailCommands: PageHeaderCommands = {
  primary: { id: 'scale', label: 'Scale', icon: 'layers', onSelect: noop },
  secondary: [
    { id: 'edit', label: 'Edit', onSelect: noop },
    { id: 'restart', label: 'Restart', onSelect: noop },
  ],
  danger: { id: 'delete', label: 'Delete', onSelect: noop },
  utility: { id: 'refresh', label: 'Refresh orders-api', onSelect: noop },
  menu: [
    { id: 'labels', label: 'Edit labels', onSelect: noop },
    { id: 'copy', label: 'Copy name', onSelect: noop },
    { id: 'remove', label: 'Remove from list\u2026', destructive: true, onSelect: noop },
  ],
};

const path = [
  { label: 'Acme', onSelect: noop },
  { label: 'Items', onSelect: noop },
  { label: 'orders-api' },
] as const;

const facts = [
  { text: 'i-02048ad7d2f67a78c', mono: true, copy: { label: 'id', onCopy: noop } },
  { text: 'Deployment' },
  { text: 'checkout' },
  { text: '3d' },
] as const;

/** A list's header: the title and the Refresh utility. No tile, no state, no breadcrumb, so no identity line and no band under the title. */
export const List = () => (
  <PageHeader
    title="Items"
    commands={{ utility: { id: 'refresh', label: 'Refresh items', onSelect: noop } }}
  />
);

/** A list that can create: the primary at the start of the lane, the utility, and the overflow menu last. Three controls stay on the title row. */
export const ListWithCreate = () => (
  <PageHeader
    title="Items"
    commands={{
      primary: { id: 'create', label: 'Create item', onSelect: noop },
      utility: { id: 'refresh', label: 'Refresh items', onSelect: noop },
      menu: [{ id: 'selector', label: 'Label selector\u2026', onSelect: noop }],
    }}
  />
);

/** A resource page: breadcrumb, the tile of its kind beside the title and the identity line, the one h1, the state first and then four facts, and the whole lane. The header is 80 px. */
export const Detail = () => (
  <PageHeader
    path={path}
    tile={{ icon: 'layers', tone: 'blue' }}
    title="orders-api"
    state={{ role: 'running', label: 'Running' }}
    facts={facts}
    commands={detailCommands}
  />
);

/** A name and facts longer than their room: the title ends in an ellipsis, the facts keep their size and only the last gives way, and the Copy button stays whole. The identity line is still one line. */
export const DetailLong = () => (
  <PageHeader
    path={path}
    tile={{ icon: 'layers', tone: 'blue' }}
    title="orders-api-with-a-name-that-is-much-longer-than-the-room-its-commands-leave-it"
    state={{ role: 'attention', label: 'Degraded' }}
    facts={[
      {
        text: 'i-02048ad7d2f67a78c-and-a-long-identifier',
        mono: true,
        copy: { label: 'id', onCopy: noop },
      },
      { text: 'A deployment with a descriptive kind' },
      { text: 'a-group-with-a-long-name-too' },
      { text: 'created three days ago in the eu region' },
    ]}
    commands={detailCommands}
  />
);

/** A command that cannot be used keeps its button, and the first reason is written in the identity line, where it is read (design 14 P2). */
export const DisabledReason = () => (
  <PageHeader
    path={path}
    tile={{ icon: 'layers', tone: 'blue' }}
    title="orders-api"
    state={{ role: 'running', label: 'Running' }}
    facts={facts}
    commands={{
      ...detailCommands,
      primary: {
        id: 'scale',
        label: 'Scale',
        icon: 'layers',
        onSelect: noop,
        disabledReason: 'Another change is running',
      },
    }}
  />
);

/** Overflow entries as a menu draws them: a 16 px glyph, a separator that sets a group apart, an entry disabled with its reason (the tip, still focusable), and the destructive entry last. */
export const OverflowEntries = () => (
  <PageHeader
    title="Items"
    commands={{
      utility: { id: 'refresh', label: 'Refresh items', onSelect: noop },
      menu: [
        { id: 'add-group', label: 'Create group\u2026', icon: 'plus', onSelect: noop },
        { id: 'copy', label: 'Copy list link', icon: 'copy', onSelect: noop },
        {
          id: 'order',
          label: 'Change group order\u2026',
          icon: 'layers',
          separatorBefore: true,
          disabled: 'Create a group to change the order.',
          onSelect: noop,
        },
        { id: 'open', label: 'Open in a window', icon: 'external-link', onSelect: noop },
        {
          id: 'clear',
          label: 'Clear list\u2026',
          icon: 'trash',
          destructive: true,
          onSelect: noop,
        },
      ],
    }}
  />
);

/** A caller that adds to the overflow menu: its items come after every item of the header's own, behind one separator, and `present` makes a header with no item of its own (this one) draw the trigger for them alone. */
export const OverflowExtended = () => (
  <PageHeader
    title="Connection"
    extendMenu={{
      present: true,
      items: () => [
        {
          kind: 'action',
          id: 'check',
          label: 'Check health',
          metadata: 'Exporter',
          onSelect: noop,
        },
      ],
    }}
  />
);

// The targets of a command that acts on one of several, as the kit Menu's items (invented): in groups under a label, each with its glyph and its state as text, and the one that cannot be used with the reason that is its tip.
const targets: readonly MenuItem[] = [
  {
    kind: 'group',
    id: 'replicas',
    label: 'Replicas',
    items: [
      {
        kind: 'action',
        id: 'replica-a',
        label: 'replica a',
        icon: 'server',
        metadata: 'Running',
        onSelect: noop,
      },
      {
        kind: 'action',
        id: 'replica-b',
        label: 'replica b',
        icon: 'server',
        metadata: 'Running',
        onSelect: noop,
      },
    ],
  },
  {
    kind: 'group',
    id: 'workers',
    label: 'Workers',
    items: [
      {
        kind: 'action',
        id: 'worker-1',
        label: 'worker 1',
        icon: 'server',
        metadata: 'Waiting',
        disabled: 'worker 1 is not running yet',
        onSelect: noop,
      },
      {
        kind: 'action',
        id: 'worker-2',
        label: 'worker 2',
        icon: 'server',
        metadata: 'Running',
        onSelect: noop,
      },
    ],
  },
];

/**
 * A command that acts on one of several targets is a menu button: its label, a chevron after it, and the targets as a dropdown. Pressing it opens the menu and does not run the command; the chosen target's own `onSelect` runs. Here the primary and a
 * secondary are, each filled or bordered as its place says, and Restart is the plain button it was. Open a menu to see the groups, the glyphs, the state text and the target that cannot be used.
 */
export const TargetMenu = () => (
  <PageHeader
    path={path}
    tile={{ icon: 'layers', tone: 'blue' }}
    title="orders-api"
    state={{ role: 'running', label: 'Running' }}
    facts={facts}
    commands={{
      ...detailCommands,
      primary: { id: 'attach', label: 'Attach', icon: 'plug', onSelect: noop, menu: targets },
      secondary: [
        { id: 'watch', label: 'Watch', icon: 'eye', onSelect: noop, menu: targets },
        { id: 'restart', label: 'Restart', onSelect: noop },
      ],
    }}
  />
);

/** A command with targets that cannot be used keeps its chevron, so the control does not change shape, and opens nothing: it is the button that cannot be used, with its reason in the identity line (design 14 P2). */
export const TargetMenuDisabled = () => (
  <PageHeader
    path={path}
    tile={{ icon: 'layers', tone: 'blue' }}
    title="orders-api"
    state={{ role: 'running', label: 'Running' }}
    facts={facts}
    commands={{
      ...detailCommands,
      primary: {
        id: 'attach',
        label: 'Attach',
        icon: 'plug',
        onSelect: noop,
        menu: targets,
        disabledReason: 'No replica is running',
      },
    }}
  />
);

/** The overflow menu with submenus: an entry with `items` opens the caller's own items, and a third secondary command that has targets goes in the same way, so it is still reachable when the lane has no room for its button. */
export const OverflowSubmenu = () => (
  <PageHeader
    title="Items"
    commands={{
      secondary: [
        { id: 'edit', label: 'Edit', onSelect: noop },
        { id: 'restart', label: 'Restart', onSelect: noop },
        { id: 'attach', label: 'Attach', icon: 'plug', onSelect: noop, menu: targets },
      ],
      utility: { id: 'refresh', label: 'Refresh items', onSelect: noop },
      menu: [
        { id: 'copy', label: 'Copy list link', icon: 'copy', onSelect: noop },
        {
          id: 'send',
          label: 'Send to',
          icon: 'external-link',
          items: [
            {
              kind: 'action',
              id: 'send-a',
              label: 'replica a',
              icon: 'server',
              metadata: 'Running',
              onSelect: noop,
            },
            {
              kind: 'action',
              id: 'send-b',
              label: 'worker 1',
              icon: 'server',
              metadata: 'Waiting',
              disabled: 'worker 1 is not running yet',
              onSelect: noop,
            },
          ],
        },
      ],
    }}
  />
);

/** A flow's header has no state and no facts: one plain muted note under the title, 16 px. */
export const Note = () => (
  <PageHeader title="Create item" level={2} note="Name and group · step 1 of 3" />
);

// An operation is the caller's record; these hold one phase each.
const running: PageOperation = {
  title: 'Scale orders-api',
  state: 'running',
  text: 'Scaling orders-api: 2 of 5 replicas',
  progress: 0.4,
  actions: [{ id: 'cancel', kind: 'cancel', label: 'Cancel', onSelect: noop }],
};

const succeeded: PageOperation = {
  title: 'Scale orders-api',
  state: 'succeeded',
  text: 'Scaled orders-api to 5 replicas',
  onDismiss: noop,
};

const failed: PageOperation = {
  title: 'Scale orders-api',
  state: 'failed',
  text: 'The API server refused: the quota allows 3 replicas.',
  actions: [{ id: 'retry', kind: 'retry', label: 'Retry', onSelect: noop }],
  onDismiss: noop,
};

const withOperation = (operation: PageOperation | null) => (
  <PageHeader
    path={path}
    tile={{ icon: 'layers', tone: 'blue' }}
    title="orders-api"
    state={{ role: 'running', label: 'Running' }}
    facts={facts}
    commands={detailCommands}
    operation={operation}
  />
);

/** The slot at rest: it is there, at the end of the identity line, and it has no width and no line of its own, so the header is exactly as tall as one with no slot. */
export const OperationRest = () => withOperation(null);

/** While work runs the slot shows one step label over a 4 px track, and Cancel; it is 360 px wide (480 px from 1000 px of page width) and the line stays 28 px. */
export const OperationRunning = () => withOperation(running);

/** A success is one sentence on up to two lines in the same cell, and Dismiss; it clears itself 8 s later, unless the pointer or the focus is in it. */
export const OperationSucceeded = () => withOperation(succeeded);

/** A failure stays until it is dismissed: the sentence, a Retry as the primary command, and Dismiss. */
export const OperationFailed = () => withOperation(failed);

const STEPS = 5;

/** The whole life of an operation, driven by buttons: start it, let it fail on the second step, cancel it, retry, dismiss. Nothing below the header moves in any phase. */
export const OperationLive = () => {
  const [record, setRecord] = useState<PageOperation | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const fails = useRef(false);

  useEffect(
    () => () => {
      window.clearTimeout(timer.current);
    },
    [],
  );

  const finish = (next: PageOperation) => {
    window.clearTimeout(timer.current);
    setRecord(next);
  };

  const dismiss = () => {
    window.clearTimeout(timer.current);
    setRecord(null);
  };

  const run = (step: number) => {
    if (fails.current && step === 2) {
      finish({
        title: 'Scale orders-api',
        state: 'failed',
        text: 'The API server refused: the quota allows 3 replicas.',
        actions: [
          {
            id: 'retry',
            kind: 'retry',
            label: 'Retry',
            onSelect: () => {
              fails.current = false;
              run(1);
            },
          },
        ],
        onDismiss: dismiss,
      });
      return;
    }

    if (step > STEPS) {
      finish({
        title: 'Scale orders-api',
        state: 'succeeded',
        text: 'Scaled orders-api to 5 replicas',
        onDismiss: dismiss,
      });
      return;
    }

    setRecord({
      title: 'Scale orders-api',
      state: 'running',
      text: `Scaling orders-api: ${String(step)} of ${String(STEPS)} replicas`,
      progress: step / STEPS,
      actions: [
        {
          id: 'cancel',
          kind: 'cancel',
          label: 'Cancel',
          onSelect: () => {
            finish({
              title: 'Scale orders-api',
              state: 'cancelled',
              text: 'Stopped before every replica was started',
              onDismiss: dismiss,
            });
          },
        },
      ],
    });
    timer.current = window.setTimeout(() => {
      run(step + 1);
    }, 1400);
  };

  const start = () => {
    run(1);
  };

  return (
    <Stack gap={12} data-example-wide="">
      {withOperation(record)}
      <Stack direction="row" gap={8}>
        <Button
          onClick={() => {
            fails.current = false;
            start();
          }}
        >
          Run an operation
        </Button>
        <Button
          onClick={() => {
            fails.current = true;
            start();
          }}
        >
          Run one that fails
        </Button>
      </Stack>
    </Stack>
  );
};

const STALE_LABEL =
  'Items may be out of date. Showing the last results received. Refresh to update.';

/** Rows that may be out of date: the page keeps them and the header says so with the warning glyph alone, beside Refresh, which asks again. It is drawn at once here (`graceMs: 0`). The labelled command stays where it is, unavailable for the mark's label, and no line is written for it. */
export const Stale = () => (
  <PageHeader
    title="Items"
    stale={{ label: STALE_LABEL, graceMs: 0 }}
    commands={{
      primary: { id: 'create', label: 'Create item', onSelect: noop },
      utility: { id: 'refresh', label: 'Refresh items', onSelect: noop },
    }}
  />
);

/** The grace, live: mark the data out of date and the glyph appears 3 s later (a page uses `STALE_GRACE_MS`, 10 s); mark it current again before that and it never shows. The command is unavailable from the moment the data is marked, and available again with it. */
export const StaleLive = () => {
  const [stale, setStale] = useState(false);
  return (
    <Stack gap={12}>
      <PageHeader
        title="Items"
        stale={stale ? { label: STALE_LABEL, graceMs: 3000 } : undefined}
        commands={{
          primary: { id: 'create', label: 'Create item', onSelect: noop },
          utility: { id: 'refresh', label: 'Refresh items', onSelect: noop },
        }}
      />
      <Stack direction="row" gap={8}>
        <Button
          onClick={() => {
            setStale(true);
          }}
        >
          Mark out of date
        </Button>
        <Button
          onClick={() => {
            setStale(false);
          }}
        >
          Mark current
        </Button>
      </Stack>
    </Stack>
  );
};

/** Counts that lead to what they count, after the facts that only say: each is a link in the identity line, which stays one line, and those that do not fit are in its `+n` menu. */
export const LinkedFacts = () => (
  <LinkProvider handler={{ hrefOf: (to) => `#${to.page}`, onOpen: noop }}>
    <div className={styles.narrow}>
      <PageHeader
        title="Releases"
        facts={[
          {
            text: 'production-east',
            identity: { visual: 'conn:acme/prod', name: 'production-east' },
            copy: { label: 'cluster', onCopy: noop },
          },
          { text: 'i-02048ad7d2f67a78c', mono: true, copy: { label: 'id', onCopy: noop } },
          { text: 'Live' },
          ...[
            '10 missing',
            '14 degraded',
            '7 failed',
            '5 stuck',
            '2 running',
            '1 unreadable',
            '3 unknown',
          ].map((text) => ({ text, to: { page: 'releases', params: { status: text } } })),
        ]}
      />
    </div>
  </LinkProvider>
);

type Item = { readonly id: string };
const items: readonly Item[] = [{ id: 'orders-api' }, { id: 'orders-worker' }];

/** A host draws the header of a list on the line of its toolbar (`PageLineProvider`): the primary command and Refresh stay buttons, every other command is in the menu, and the title is read and not drawn, as the tab says it. */
export const LineOfList = () => {
  const [query, setQuery] = useState('');
  return (
    <PageLineProvider before={<Button variant="ghost">All groups</Button>}>
      <DataView<Item>
        data-example-wide=""
        label="Items"
        header={<PageHeader title="Items" commands={detailCommands} />}
        toolbar={
          <WorkspaceToolbar label="Search items">
            <SearchField label="Search items" value={query} onValueChange={setQuery} />
          </WorkspaceToolbar>
        }
        table={{
          rows: items,
          getRowKey: ({ id }) => id,
          columns: [{ id: 'name', header: 'Name', cell: ({ id }) => id, fit: 'id' }],
        }}
        footer={{ shown: 2, total: { kind: 'exact', value: 2 }, noun: 'item', plural: 'items' }}
      />
    </PageLineProvider>
  );
};

/** The header of an object on the line of its tabs: the way back, the state and the name first. The facts stand in the line of a wide window, and under it in a narrow one. */
export const LineOfDetail = () => {
  const [selected, setSelected] = useState('overview');
  return (
    <div className={styles.page} data-example-wide="">
      <PageLineProvider>
        <ViewFrame
          label="orders-api content"
          header={
            <PageHeader
              path={path}
              title="orders-api"
              state={{ role: 'running', label: 'Running' }}
              facts={facts}
              commands={detailCommands}
            />
          }
          tabs={
            <Tabs
              id="detail-in-a-line"
              label="Sections"
              selected={selected}
              onSelect={setSelected}
              tabs={[
                { id: 'overview', label: 'Overview' },
                { id: 'events', label: 'Events' },
              ]}
            />
          }
        >
          <TabPanel id="detail-in-a-line" selected={selected}>
            The section that is shown.
          </TabPanel>
        </ViewFrame>
      </PageLineProvider>
    </div>
  );
};
