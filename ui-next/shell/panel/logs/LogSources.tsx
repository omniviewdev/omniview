import {
  PagedPicker,
  SourceChips,
  type LogFeedSource,
  type MenuItem,
  type PagedPickerFacetPage,
  type PagedPickerFacetRequest,
  type PagedPickerPage,
  type PagedPickerRequest,
  type PagedPickerResult,
  type PagedPickerRow,
  type SourceChipsChange,
  type SourceChipsProps,
} from '@omniviewdev/kit';
import { useMemo, useState, useSyncExternalStore, type ReactElement, type RefObject } from 'react';
import {
  DEFAULT_SELECTION,
  type LogSelectionResult,
  type LogSourceCatalog,
  type LogSourceSelection,
} from './catalog';
import { createLogChoice } from './choice';
import type { LogFeedHandle, LogSourceListing } from './feed';
import { localFacetValues, localPageOf } from './local';
import type { LogFeedStatusStore } from './LogStreams';
import {
  fixedSelection,
  grownKnown,
  hiddenIds,
  shownIds,
  type KnownSources,
  type ViewInput,
} from './shown';
import {
  emptyNoticeOf,
  endedNoticeOf,
  failureOf,
  footerText,
  isOver,
  leftIn,
  onlyThis,
  PICKER_STATES,
  raiseLimitOf,
  retrySteps,
  rowOf,
  sameSelection,
  statusNoteOf,
  triggerText,
  turnedAllOn,
  turnedOff,
  turnedOn,
  waitingNoticeOf,
  withReasons,
} from './sources';

// The sources of a Logs session as the host's body draws and runs them (LOGS-MS S4b): the strip in the log's filter row (a chip for each source while they fit, one summary button that opens the picker when they do not), the picker
// over the feed's catalog, the choice the person makes and what the feed is told of it, the sources whose lines the view does not draw, and the two sentences the host gives the view (why nothing streams, how the session ended or
// what a change the feed refused could not do). The host knows no kind of source: everything it says comes from the feed's own listing, counts, dimensions and words.

const NO_LISTING: readonly LogSourceListing[] = [];
const NO_KNOWN: KnownSources = new Map();
const NO_OVERLAY: ReadonlyMap<string, boolean> = new Map();
const NO_ITEMS: readonly MenuItem[] = [];

/** What the body gives the hook. */
export type LogSourcesInput = {
  readonly feed: Omit<LogFeedHandle, 'close'>;
  /** The status of the feed as the registry hears it: no listener of the feed's own. */
  readonly status: LogFeedStatusStore;
  /** The selection the session has when the body is made: the registry's record. */
  readonly initial: LogSourceSelection;
  /** Changes which sources the session streams (the registry's `select`, which keeps the record). */
  readonly select: (selection: LogSourceSelection, limit?: number) => Promise<LogSelectionResult>;
  /** The element that holds the view: where the strip is looked for when the list asks to choose sources. */
  readonly root: RefObject<HTMLElement | null>;
  /** The news of what the reader asked of the log besides its sources (the log was read again, or could not be): the strip says it when nothing outranks it, which are the person's refusal of a change of the sources and what the feed says of itself (`statusNoteOf`). */
  readonly news?: string | undefined;
  /** The reader changed which sources show: what the strip said of how the log was read is said of the log as it was, and is forgotten. */
  readonly onChange?: (() => void) | undefined;
};

/** What the body gives the log view. */
export type LogSourcesView = {
  /** The strip of sources, for the view's filter row; none while the feed lists one source or none and says its catalog holds no more. */
  readonly sources: ReactElement<SourceChipsProps, typeof SourceChips> | undefined;
  /** The sources whose lines the view does not draw. The same set until its members change. */
  readonly hiddenSources: ReadonlySet<string>;
  /** Why nothing streams, when every selected source failed. */
  readonly emptyNotice: string | undefined;
  /** The notice says what the sources wait for before they start: the way to the page of what is read goes with it. */
  readonly waiting: boolean;
  /** What the status strip says after the state. */
  readonly statusNote: string | undefined;
  /** The list asks to choose sources: the picker opens, or the chips take the focus. Absent while there is no strip. */
  readonly onSourcesChange: (() => void) | undefined;
  /** A change of the sources is on its way to the feed: it has not taken it yet, and a log read again now would be read with the selection from before. */
  readonly changing: boolean;
  /** Drops what the strip said of a change the feed refused. */
  readonly dismiss: () => void;
};

const STATE_IDS: ReadonlySet<string> = new Set(PICKER_STATES.map((state) => state.id));
const isState = (id: string): id is NonNullable<LogSourceListing['state']> => STATE_IDS.has(id);

/** A page of the feed's catalog for the picker: the rows the feed lists for the query, its counts and the values of each dimension that come with the first page. */
async function loadPage(
  catalog: LogSourceCatalog,
  request: PagedPickerRequest,
  signal: AbortSignal,
  limit: number | undefined,
): Promise<PagedPickerPage> {
  const page = await catalog.list(
    {
      text: request.text,
      where: request.where,
      states: request.states.length === 0 ? undefined : request.states.filter(isState),
    },
    request.cursor,
    signal,
  );
  return {
    rows: page.sources.map((row) => rowOf(row, limit)),
    next: page.next,
    total: page.total,
    matching: page.matching,
    facets: page.facets,
  };
}

async function loadFacetValues(
  catalog: LogSourceCatalog,
  request: PagedPickerFacetRequest,
  signal: AbortSignal,
): Promise<PagedPickerFacetPage> {
  return catalog.facetValues(request.key, request.text, request.cursor, signal);
}

/** Whether two sets have the same members. */
function sameMembers(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  if (a.size !== b.size) {
    return false;
  }

  for (const id of a) {
    if (!b.has(id)) {
      return false;
    }
  }

  return true;
}

/**
 * Runs the sources of one session. The feed's status is read from the registry (`status`), so the body adds no listener to the feed. A feed with calls to choose its sources with (`feed.sources`) has the choice of the person
 * made on the screen at once and sent to it after (`choice.ts`), for as long as its session is open; a feed that lists several sources and has none, and a session that is over (it ended, failed, was stopped or kept by an unload),
 * has the view's own filter: the person's selection over the sources the feed listed, where a press only hides lines and the feed is asked for nothing (`shown.ts`). A session that is over starts that filter from what the strip showed
 * while it ran.
 */
export function useLogSources({
  feed,
  status,
  initial,
  select,
  root,
  news,
  onChange,
}: LogSourcesInput): LogSourcesView {
  const snapshot = useSyncExternalStore(status.subscribe, status.getSnapshot);
  const canSelect = (): boolean => !isOver(status.getSnapshot());
  const [made, setMade] = useState(() => ({
    feed,
    choice: createLogChoice(initial, feed.sources === undefined ? undefined : select, canSelect),
  }));
  let { choice } = made;
  if (made.feed !== feed) {
    // The session has another feed (the log was read again): it starts from what the reader chose, the selection it was opened with, the sources hidden in the view alone and the view's own filter, and from nothing else: the
    // calls that were on their way went to the feed that is gone, and the revision its answers named is not the new feed's (state adjusted while rendering).
    const before = choice.getSnapshot();
    choice = createLogChoice(
      before.selection,
      feed.sources === undefined ? undefined : select,
      canSelect,
    );
    choice.hide(before.hidden, true);
    if (before.view !== undefined) {
      choice.setView(before.view);
    }

    setMade({ feed, choice });
  }

  const mine = useSyncExternalStore(choice.subscribe, choice.getSnapshot);
  /** What the dialog holds while it is open, for the footer to say that its changes are not applied. */
  const [draft, setDraft] = useState<PagedPickerResult | undefined>(undefined);
  /** The sources the feed has listed, ever (a bounded number): a source that is gone from the listing may still have lines in the log. */
  const [known, setKnown] = useState<KnownSources>(NO_KNOWN);
  /** What the strip showed when the session ended, as a selection of the view's own filter. */
  const [frozen, setFrozen] = useState<LogSourceSelection | undefined>(undefined);
  /** What the feed itself lists: what follows from a listing (that every source ended, why nothing streams) is read from it. */
  const own = snapshot.sources ?? NO_LISTING;
  // The strip goes on showing the sources of the stream that went, with their dimensions, until the feed lists its own (`LogSessionStatus.carried`); nothing else is read from them.
  const kept = own.length === 0 ? snapshot.carried : undefined;
  const listing = kept?.sources ?? own;
  const dimensions = kept === undefined ? snapshot.dimensions : kept.dimensions;
  const summary = snapshot.summary;
  const limit = summary?.limit;
  /** The feed's calls to choose its sources with, while its session is open to choose them. */
  const calls = isOver(snapshot) ? undefined : feed.sources;
  const live = calls !== undefined;

  // A source the feed lists for the first time is remembered at once, in the render that heard of it (state adjusted while rendering, as React documents it: the render is run again with it before anything is drawn).
  // Of a feed whose access ended, nothing that it named is kept.
  const seen = snapshot.revoked === true ? NO_KNOWN : grownKnown(known, listing);
  if (seen !== known) {
    setKnown(seen);
  }

  // What the person turned on and off stays on the screen while the feed has not said the same: until its calls are answered, and until the summary has the revision the answer named.
  const waiting =
    mine.pending > 0 ||
    (mine.revision !== undefined && summary !== undefined && summary.revision < mine.revision);
  const overlay = waiting ? mine.overlay : NO_OVERLAY;

  // The session of a feed with calls is over: its strip becomes the view's own filter, and starts from the sources the strip drew at that moment (the ones it did not hide).
  if (feed.sources !== undefined && !live && frozen === undefined) {
    const was: ViewInput = {
      listing,
      known: seen,
      live: true,
      selection: mine.selection,
      overlay,
      reader: mine.hidden,
      view: DEFAULT_SELECTION,
    };
    const hidden = hiddenIds(was, shownIds(was));
    setFrozen(fixedSelection([...seen.keys()].filter((id) => !hidden.has(id))));
  }

  const view = mine.view ?? frozen ?? DEFAULT_SELECTION;
  const input = useMemo(
    (): ViewInput => ({
      listing,
      known: seen,
      live,
      selection: mine.selection,
      overlay,
      reader: mine.hidden,
      view,
    }),
    [listing, seen, live, mine.selection, overlay, mine.hidden, view],
  );
  const shown = useMemo(() => shownIds(input), [input]);
  const hiddenNow = useMemo(() => hiddenIds(input, shown), [input, shown]);
  // The view draws its buffer again when this set changes, so it is the same set until a member changes: a new one that has the members of the one before is not kept (state adjusted while rendering).
  const [held, setHeld] = useState({ from: hiddenNow, set: hiddenNow });
  let hiddenSources = held.set;
  if (held.from !== hiddenNow) {
    hiddenSources = sameMembers(held.set, hiddenNow) ? held.set : hiddenNow;
    setHeld({ from: hiddenNow, set: hiddenSources });
  }

  const chipSources = useMemo(() => withReasons(listing, limit), [listing, limit]);
  // A feed with calls whose summary has no total does not say how big its catalog is: what it lists may be a part of it, and the picker is the way to the rest.
  const partial = live && summary !== undefined && summary.total === undefined;
  const present =
    partial || (live ? Math.max(summary?.total ?? 0, listing.length) : listing.length) > 1;

  const request = (
    steps: readonly LogSourceSelection[],
    turned: ReadonlyMap<string, boolean>,
    withLimit?: number,
  ): void => {
    onChange?.();
    choice.request(
      steps.map((selection) => ({ selection, limit: withLimit })),
      turned,
    );
  };

  const onShownChange = (change: SourceChipsChange): void => {
    const next = new Set(shown);
    for (const id of change.off) {
      next.delete(id);
    }

    for (const id of change.on) {
      next.add(id);
    }

    if (!live) {
      // The view's own filter: the reader's selection changes, and nothing is asked of the feed.
      let chosen = view;
      if (change.action === 'only') {
        const [only] = next;
        if (only === undefined) {
          return;
        }

        chosen = onlyThis(only);
      } else if (change.action === 'all') {
        chosen = DEFAULT_SELECTION;
      } else {
        for (const id of change.off) {
          chosen = turnedOff(chosen, id);
        }

        for (const id of change.on) {
          chosen = turnedOn(chosen, id);
        }
      }

      if (!sameSelection(chosen, view)) {
        onChange?.();
        choice.setView(chosen);
      }

      return;
    }

    // A source that is gone from the catalog has nothing to stop: turning it off hides what it wrote, and leaves it out of the selection so that it stays off if it comes back with the same id.
    const gone = new Set(
      listing.filter((listed) => listed.state === 'removed').map((listed) => listed.id),
    );
    const now = choice.getSnapshot();
    let selection = now.selection;
    const turned = new Map<string, boolean>();
    if (change.action === 'only') {
      const [only] = next;
      if (only === undefined) {
        return;
      }

      selection = onlyThis(only);
      for (const listed of listing) {
        if (!gone.has(listed.id)) {
          turned.set(listed.id, listed.id === only);
        }
      }

      choice.hide(
        [...gone].filter((id) => id !== only),
        true,
      );
      choice.hide([only], false);
    } else if (change.action === 'all') {
      // Every source that is listed and not gone from the catalog comes back at once, by the rule or the pin that takes it (`turnedAllOn`); the sources that are gone are shown again.
      const back = change.on.filter((id) => !gone.has(id));
      selection = turnedAllOn(now.selection, back);
      for (const id of back) {
        turned.set(id, true);
      }

      choice.hide(gone, false);
    } else {
      for (const id of change.off) {
        selection = turnedOff(selection, id);
        if (gone.has(id)) {
          choice.hide([id], true);
        } else {
          turned.set(id, false);
        }
      }

      for (const id of change.on) {
        if (gone.has(id)) {
          // Never pinned: it only stops being left out.
          selection = leftIn(selection, id);
          choice.hide([id], false);
        } else {
          selection = turnedOn(selection, id);
          turned.set(id, true);
        }
      }
    }

    if (!sameSelection(selection, now.selection)) {
      request([selection], turned);
    }
  };

  const retry = (id: string): void => {
    // The source is on while the calls run, so that it does not go off between the call that takes its pin away and the one that puts it back.
    request(retrySteps(choice.getSnapshot().selection, id), new Map([[id, true]]));
  };

  const retryItem = (id: string): MenuItem => ({
    kind: 'action',
    id: 'retry',
    label: 'Retry',
    onSelect: () => {
      retry(id);
    },
  });

  const menuItems = live
    ? (listed: LogFeedSource): readonly MenuItem[] =>
        listed.state === 'failed' ? [retryItem(listed.id)] : NO_ITEMS
    : undefined;
  const rowActions = (row: PagedPickerRow): readonly MenuItem[] =>
    row.state === 'failed' ? [retryItem(row.id)] : NO_ITEMS;

  const differs =
    draft !== undefined &&
    (!sameSelection(draft.selection, mine.selection) ||
      (limit !== undefined && draft.limit !== undefined && draft.limit !== limit));
  // What the feed says of the failures behind sources that do not stream: when failures hold sources back (and not the limit), the strip and the footer say how many failed, why and how many are held back, and the picker offers no higher limit.
  const failure = useMemo(
    () => (live ? failureOf(summary, own, snapshot.stalled) : undefined),
    [live, summary, own, snapshot.stalled],
  );
  const trigger = triggerText(
    live ? summary : undefined,
    { shown: shown.size, listed: listing.length },
    failure,
  );

  const picker =
    calls === undefined ? (
      <PagedPicker
        data-log-sources-picker=""
        label="Sources"
        trigger={trigger}
        selection={view}
        dimensions={dimensions}
        states={PICKER_STATES}
        loadPage={async (asked) => Promise.resolve(localPageOf(listing, asked, dimensions))}
        loadFacetValues={async (asked) => Promise.resolve(localFacetValues(listing, asked))}
        onApply={(result) => {
          if (!sameSelection(result.selection, view)) {
            onChange?.();
            choice.setView(result.selection);
          }
        }}
      />
    ) : (
      <PagedPicker
        data-log-sources-picker=""
        label="Sources"
        trigger={trigger}
        selection={mine.selection}
        dimensions={dimensions}
        states={PICKER_STATES}
        revision={summary?.revision}
        footer={summary === undefined ? undefined : footerText(summary, differs, failure)}
        limit={
          summary === undefined
            ? undefined
            : { label: 'Streams at once', value: summary.limit, min: 1, max: summary.ceiling }
        }
        raiseLimit={summary === undefined ? undefined : raiseLimitOf(summary, failure)}
        loadPage={async (asked, signal) => loadPage(calls, asked, signal, limit)}
        loadFacetValues={async (asked, signal) => loadFacetValues(calls, asked, signal)}
        rowActions={rowActions}
        onDraftChange={setDraft}
        onOpenChange={(open) => {
          if (!open) {
            setDraft(undefined);
          }
        }}
        onApply={(result) => {
          setDraft(undefined);
          request([result.selection], NO_OVERLAY, result.limit);
        }}
      />
    );

  const sources = present ? (
    <SourceChips
      data-log-sources=""
      label="Sources"
      sources={chipSources}
      dimensions={dimensions}
      shown={shown}
      total={live ? summary?.total : undefined}
      partial={partial}
      onShownChange={onShownChange}
      menuItems={menuItems}
      picker={picker}
    />
  ) : undefined;

  const choose = (): void => {
    const strip = root.current?.querySelector('[data-log-sources]');
    const opener = strip?.querySelector<HTMLElement>('[data-log-sources-picker]');
    if (opener !== null && opener !== undefined) {
      opener.click();
    } else {
      // The group's Tab stop: the chip that last had the focus, else the pressed one, else the first.
      (
        strip?.querySelector<HTMLElement>('button[aria-pressed][tabindex="0"]') ??
        strip?.querySelector<HTMLElement>('button[aria-pressed]')
      )?.focus();
    }
  };

  const waits = isOver(snapshot) ? undefined : waitingNoticeOf(own);
  const notice = emptyNoticeOf(
    snapshot.stalled,
    failure,
    isOver(snapshot) ? undefined : snapshot.retrying,
    waits,
  );
  return {
    sources,
    hiddenSources,
    // Why nothing streams comes first; when every source ended instead, the list says that (a session that goes on after its sources ended is not one that waits for lines).
    emptyNotice: notice ?? (isOver(snapshot) ? undefined : endedNoticeOf(own)),
    waiting: waits !== undefined && notice === waits,
    // The refusal of a change is the person's news and stands until they ask again; how the session ended is the feed's, and so is that it stopped following its catalog or that every source ended; what became of a reading they asked for comes after those.
    statusNote: statusNoteOf(mine.note, snapshot, news),
    onSourcesChange: present ? choose : undefined,
    changing: mine.pending > 0,
    dismiss: choice.dismiss,
  };
}
