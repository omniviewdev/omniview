import { PagedPicker, selectionMatchesRow, SourceChips, type LogFeedSource, type MenuItem, type PagedPickerFacetPage, type PagedPickerFacetRequest, type PagedPickerPage, type PagedPickerRequest, type PagedPickerResult, type SourceChipsChange, type SourceChipsProps } from '@omniviewdev/kit';
import { useMemo, useState, useSyncExternalStore, type ReactElement, type RefObject } from 'react';
import { DEFAULT_SELECTION, type LogSelectionResult, type LogSourceCatalog, type LogSourceSelection } from './catalog';
import { createLogChoice } from './choice';
import type { LogFeedHandle, LogSourceListing } from './feed';
import type { LogFeedStatusStore } from './LogStreams';
import { footerText, grownKnown, hiddenIds, localPageOf, onlyThis, PICKER_STATES, raiseLimitOf, retrySteps, rowOf, sameSelection, shownIds, stalledText, statusNoteOf, triggerText, turnedOff, turnedOn, withReasons } from './sources';

// The sources of a Logs session as the host's body draws and runs them (LOGS-MS S4b): the strip in the log's filter row (a chip for each source while they fit, one summary button that opens the picker when they do not), the picker
// over the feed's catalog, the choice the person makes and what the feed is told of it, the sources whose lines the view does not draw, and the two sentences the host gives the view (why nothing streams, how the session ended or
// what a change the feed refused could not do). The host knows no kind of source: everything it says comes from the feed's own listing, counts, dimensions and words.

const NO_LISTING: readonly LogSourceListing[] = [];
const NO_IDS: ReadonlySet<string> = new Set();
const NO_OVERLAY: ReadonlyMap<string, boolean> = new Map();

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
};

/** What the body gives the log view. */
export type LogSourcesView = {
  /** The strip of sources, for the view's filter row; none while the feed lists one source or none and says its catalog holds no more. */
  readonly sources: ReactElement<SourceChipsProps, typeof SourceChips> | undefined;
  /** The sources whose lines the view does not draw. The same set until its members change. */
  readonly hiddenSources: ReadonlySet<string>;
  /** Why nothing streams, when every selected source failed. */
  readonly emptyNotice: string | undefined;
  /** What the status strip says after the state. */
  readonly statusNote: string | undefined;
  /** The list asks to choose sources: the picker opens, or the chips take the focus. Absent while there is no strip. */
  readonly onSourcesChange: (() => void) | undefined;
};

const STATE_IDS: ReadonlySet<string> = new Set(PICKER_STATES.map((state) => state.id));
const isState = (id: string): id is NonNullable<LogSourceListing['state']> => STATE_IDS.has(id);

/** A page of the feed's catalog for the picker: the rows the feed lists for the query, its counts and the values of each dimension that come with the first page. */
async function loadPage(catalog: LogSourceCatalog, request: PagedPickerRequest, signal: AbortSignal, limit: number | undefined): Promise<PagedPickerPage> {
  const page = await catalog.list({ text: request.text, where: request.where, states: request.states.length === 0 ? undefined : request.states.filter(isState) }, request.cursor, signal);
  return { rows: page.sources.map((row) => rowOf(row, limit)), next: page.next, total: page.total, matching: page.matching, facets: page.facets };
}

async function loadFacetValues(catalog: LogSourceCatalog, request: PagedPickerFacetRequest, signal: AbortSignal): Promise<PagedPickerFacetPage> {
  return catalog.facetValues(request.key, request.text, request.cursor, signal);
}

/**
 * Runs the sources of one session. The feed's status is read from the registry (`status`), so the body adds no listener to the feed. A feed with calls to choose its sources with (`feed.sources`) has the choice
 * of the person made on the screen at once and sent to it after (`choice.ts`); a feed that lists several sources and has none has the view's own filter, where a press only hides lines and the feed is asked for nothing.
 */
export function useLogSources({ feed, status, initial, select, root }: LogSourcesInput): LogSourcesView {
  const snapshot = useSyncExternalStore(status.subscribe, status.getSnapshot);
  const catalog = feed.sources;
  const [choice] = useState(() => createLogChoice(initial, catalog === undefined ? undefined : select));
  const mine = useSyncExternalStore(choice.subscribe, choice.getSnapshot);
  /** What the dialog holds while it is open, for the footer to say that its changes are not applied. */
  const [draft, setDraft] = useState<PagedPickerResult | undefined>(undefined);
  /** The sources the feed has listed, ever: a source that is turned off may be gone from the listing, and its lines are still in the log. */
  const [known, setKnown] = useState<ReadonlySet<string>>(NO_IDS);
  const listing = snapshot.sources ?? NO_LISTING;
  const summary = snapshot.summary;
  const limit = summary?.limit;

  // A source the feed lists for the first time is remembered at once, in the render that heard of it (state adjusted while rendering, as React documents it: the render is run again with it before anything is drawn).
  const seen = catalog === undefined ? known : grownKnown(known, listing);
  if (seen !== known) {
    setKnown(seen);
  }

  // What the person turned on and off stays on the screen while the feed has not said the same: until its calls are answered, and until the summary has the revision the answer named.
  const waiting = mine.pending > 0 || (mine.revision !== undefined && summary !== undefined && summary.revision < mine.revision);
  const overlay = waiting ? mine.overlay : NO_OVERLAY;
  const shown = useMemo(() => shownIds(listing, catalog !== undefined, overlay, mine.hidden), [listing, catalog, overlay, mine.hidden]);
  const hiddenKey = [...hiddenIds(listing, seen, shown, mine.hidden, catalog !== undefined)].sort().join('\u0000');
  // The view draws its buffer again when this set changes, so it is the same set until a member changes.
  const hiddenSources = useMemo((): ReadonlySet<string> => new Set(hiddenKey === '' ? [] : hiddenKey.split('\u0000')), [hiddenKey]);
  const chipSources = useMemo(() => withReasons(listing, limit), [listing, limit]);
  const present = Math.max(summary?.total ?? 0, listing.length) > 1;

  const request = (steps: readonly LogSourceSelection[], turned: ReadonlyMap<string, boolean>, withLimit?: number): void => {
    choice.request(steps.map((selection) => ({ selection, limit: withLimit })), turned);
  };

  const onShownChange = (change: SourceChipsChange): void => {
    const next = new Set(shown);
    for (const id of change.off) {
      next.delete(id);
    }

    for (const id of change.on) {
      next.add(id);
    }

    if (catalog === undefined) {
      // The view's own filter: nothing is asked of the feed.
      if (change.action === 'only') {
        choice.setHidden(new Set(listing.filter((listed) => !next.has(listed.id)).map((listed) => listed.id)));
      } else if (change.action === 'all') {
        choice.setHidden(NO_IDS);
      } else {
        choice.hide(change.off, true);
        choice.hide(change.on, false);
      }

      return;
    }

    // A source that is gone from the catalog has nothing to stop: turning it off only hides what it wrote.
    const gone = new Set(listing.filter((listed) => listed.state === 'removed').map((listed) => listed.id));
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

      choice.hide([...gone].filter((id) => id !== only), true);
      choice.hide([only], false);
    } else if (change.action === 'all') {
      selection = DEFAULT_SELECTION;
      // A source the person left out comes back; one the feed lists and its default rule does not take is the feed's to say.
      for (const id of change.on) {
        if (now.selection.exclude.includes(id) && !gone.has(id)) {
          turned.set(id, true);
        }
      }

      choice.hide(gone, false);
    } else {
      for (const id of change.off) {
        if (gone.has(id)) {
          choice.hide([id], true);
        } else {
          selection = turnedOff(selection, id);
          turned.set(id, false);
        }
      }

      for (const id of change.on) {
        if (gone.has(id)) {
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
    request(retrySteps(choice.getSnapshot().selection, id), NO_OVERLAY);
  };

  const menuItems =
    catalog === undefined
      ? undefined
      : (listed: LogFeedSource): readonly MenuItem[] =>
        listed.state === 'failed'
          ? [
            {
              kind: 'action',
              id: 'retry',
              label: 'Retry',
              onSelect: () => {
                retry(listed.id);
              },
            },
          ]
          : [];

  const differs = draft !== undefined && (!sameSelection(draft.selection, mine.selection) || (limit !== undefined && draft.limit !== undefined && draft.limit !== limit));
  const trigger = triggerText(summary, { shown: shown.size, listed: listing.length });

  const picker =
    catalog === undefined ? (
      <PagedPicker
        data-log-sources-picker=""
        label="Sources"
        trigger={trigger}
        selection={{ rules: [], include: [...shown], exclude: [] }}
        dimensions={snapshot.dimensions}
        states={PICKER_STATES}
        loadPage={async (asked) => Promise.resolve(localPageOf(listing, asked))}
        onApply={(result) => {
          choice.setHidden(new Set(listing.filter((listed) => !selectionMatchesRow(result.selection, { id: listed.id, label: listed.label ?? listed.id, values: listed.labels, default: true })).map((listed) => listed.id)));
        }}
      />
    ) : (
      <PagedPicker
        data-log-sources-picker=""
        label="Sources"
        trigger={trigger}
        selection={mine.selection}
        dimensions={snapshot.dimensions}
        states={PICKER_STATES}
        revision={summary?.revision}
        footer={summary === undefined ? undefined : footerText(summary, differs)}
        limit={summary === undefined ? undefined : { label: 'Streams at once', value: summary.limit, min: 1, max: summary.ceiling }}
        raiseLimit={summary === undefined ? undefined : raiseLimitOf(summary)}
        loadPage={async (asked, signal) => loadPage(catalog, asked, signal, limit)}
        loadFacetValues={async (asked, signal) => loadFacetValues(catalog, asked, signal)}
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
      dimensions={snapshot.dimensions}
      shown={shown}
      total={summary?.total}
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
      strip?.querySelector<HTMLElement>('button[aria-pressed]')?.focus();
    }
  };

  return {
    sources,
    hiddenSources,
    emptyNotice: snapshot.stalled === undefined ? undefined : stalledText(snapshot.stalled),
    // The refusal of a change is the person's news; how the session ended is the feed's, and so is that it stopped following its catalog: they are said when nothing newer is.
    statusNote: statusNoteOf(mine.note, snapshot),
    onSourcesChange: present ? choose : undefined,
  };
}
