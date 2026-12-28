import {
  dataOf,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { fitsUtf8 } from '../tabs/json';
import {
  admitSelection,
  admitSubjectForRecord,
  cut,
  freezeSelection,
  ownList,
  sameLabelled,
  sameSelection,
} from './admit';
import { PAGE_CONTEXT_LIMITS } from './limits';
import type {
  PageContextV1,
  PageInput,
  PageKindV1,
  PanelToolV1,
  ScopeDimensionV1,
  SelectionV1,
} from './types';

// The deriver: the bounded record of the page on screen, from what the host gathered. It is a pure function of its input and the record it made last, pulled by its readers and never pushed on a clock.
//
// It bounds each member where it enters, chooses what a record may hold by the page's kind (a host fact: never by a plugin, a resource type or a resource key), measures the whole record against 8 KiB of UTF-8 JSON, and answers
// the record it was given (`before`) for an input whose bounded result equals it, member by member, so a change that changes no member makes no record, and a member that did not change is the same object in the new record.

/**
 * What each page kind has: a subject of which arm, a focus, a selection, and whether its focus may be of another connection than the page's (`linked`). A custom page and the host's pages are about no subject (a custom page says its own with `describe`,
 * later); an extension view and the host's pages have no focus.
 */
type Holds = {
  readonly subject: SubjectV1['kind'] | undefined;
  readonly focus: boolean;
  readonly selection: boolean;
  readonly linked: boolean;
};

/**
 * The arm of subject a page of each kind is about: a list is about a type, a detail page and the graph about a resource, an overview and an extension view about a connection.
 *
 * Evidence is of the page: its subject, its focus and its selection are of the plugin and the connection the page is read in, and what is of another is refused, since a record that holds it describes something that is not on screen. There are two
 * named exceptions. The graph page's focus may be of another connection (`linked`): the links of a graph reach across connections. The bottom panel's subject is not the page's evidence at all (a session is opened in its own connection); it is held as it is.
 */
const HOLDS: Readonly<Record<PageKindV1, Holds>> = {
  list: { subject: 'type', focus: true, selection: true, linked: false },
  'filter-list': { subject: 'type', focus: true, selection: true, linked: false },
  detail: { subject: 'resource', focus: true, selection: false, linked: false },
  overview: { subject: 'connection', focus: true, selection: false, linked: false },
  custom: { subject: undefined, focus: true, selection: false, linked: false },
  graph: { subject: 'resource', focus: true, selection: false, linked: true },
  'extension-view': { subject: 'connection', focus: false, selection: false, linked: false },
  host: { subject: undefined, focus: false, selection: false, linked: false },
};

const TOOLS: Readonly<Record<PanelToolV1, true>> = {
  logs: true,
  terminal: true,
  problems: true,
  operations: true,
  activity: true,
  ports: true,
};

/** How many places of a list of values are looked at to find those that can be held: more than the record holds, and still bounded. The rest are counted, not read. */
const SCAN_VALUES = 64;

type Panel = { readonly tool: PanelToolV1; readonly subject?: SubjectV1 };

/** The record's members, bounded and not yet frozen where they are new. A member equal to `before`'s is `before`'s object. */
type Draft = {
  visit: number;
  page: PageContextV1['page'];
  connection: string | undefined;
  subject: SubjectV1 | undefined;
  focus: SubjectV1 | undefined;
  selection: SelectionV1 | undefined;
  scope: readonly ScopeDimensionV1[] | undefined;
  panel: Panel | undefined;
  unsaved: boolean;
};

const identifier = (value: unknown): value is string =>
  typeof value === 'string' && value.length <= PAGE_CONTEXT_LIMITS.identifier;

/**
 * The scope as a draft: `{ scope }`, or `undefined` when it is not one that can be held, which is no record for the page. A scope is the choice a person made, and a record that leaves part of it out reads as a wider choice, so nothing is left out quietly:
 * a malformed one (a dimension that is empty, too long, repeated or not text; values that are not a list of text) is refused; a page in more than 2 dimensions is refused (the host's scope model has one); and a value that is not held (past the
 * first 16, or longer than the host allows) is counted in `omitted`, so that a dimension whose values all went says so and never reads as a choice of nothing. Scope text is never cut.
 */
function admitScope(
  value: unknown,
): { readonly scope: ScopeDimensionV1[] | undefined } | undefined {
  if (value === undefined || value === null) {
    return { scope: undefined };
  }

  const entries = ownList(value, PAGE_CONTEXT_LIMITS.dimensions);
  if (
    entries === undefined ||
    entries.length > PAGE_CONTEXT_LIMITS.dimensions ||
    entries.items.length !== entries.length
  ) {
    return undefined;
  }

  const scope: ScopeDimensionV1[] = [];
  for (const entry of entries.items) {
    const members = dataOf(entry, ['dimension', 'values']);
    const dimension = members?.[0];
    const listed = ownList(members?.[1], SCAN_VALUES);
    if (
      typeof dimension !== 'string' ||
      dimension === '' ||
      dimension.length > PAGE_CONTEXT_LIMITS.scopeText ||
      scope.some((held) => held.dimension === dimension) ||
      listed === undefined
    ) {
      return undefined;
    }

    const values: string[] = [];
    for (const item of listed.items) {
      if (typeof item !== 'string') {
        return undefined;
      }

      if (
        item.length <= PAGE_CONTEXT_LIMITS.scopeText &&
        values.length < PAGE_CONTEXT_LIMITS.values
      ) {
        values.push(item);
      }
    }

    // What was looked at and not an entry of data (a hole, an accessor) is not a value; what was not looked at is counted.
    if (listed.items.length !== Math.min(listed.length, SCAN_VALUES)) {
      return undefined;
    }

    const omitted = listed.length - values.length;
    scope.push(omitted === 0 ? { dimension, values } : { dimension, values, omitted });
  }

  return { scope: scope.length === 0 ? undefined : scope };
}

/** Whether a subject is of the page: its connection is the one the page is read in, and a type is of the page's plugin. A page that is read in no connection has no subject that is of it. */
function isOfPage(
  subject: SubjectV1 | undefined,
  plugin: string,
  connection: string | undefined,
): boolean {
  return (
    subject !== undefined &&
    subject.route.connection === connection &&
    (subject.kind !== 'type' || subject.plugin === plugin)
  );
}

function admitPanel(value: unknown): Panel | undefined {
  const members = dataOf(value, ['tool', 'subject']);
  const tool = members?.[0];
  if (typeof tool !== 'string' || !Object.hasOwn(TOOLS, tool)) {
    return undefined;
  }

  const subject = admitSubjectForRecord(members?.[1]);
  return subject === undefined || subject.kind === 'type'
    ? { tool: tool as PanelToolV1 }
    : { tool: tool as PanelToolV1, subject };
}

/** The input bounded, or `undefined` when it is not a page: a member of the wrong type, a kind that is not one, an identifier too long to hold as it is. */
function bound(input: unknown): Draft | undefined {
  const members = dataOf(input, [
    'visit',
    'page',
    'connection',
    'subject',
    'focus',
    'selection',
    'scope',
    'panel',
    'unsaved',
  ]);
  const page = dataOf(members?.[1], ['plugin', 'contribution', 'kind', 'title', 'crumbs']);
  if (members === undefined || page === undefined) {
    return undefined;
  }

  const [visit, , connection, subject, focus, selection, scope, panel, unsaved] = members;
  const [plugin, contribution, kind, title, crumbs] = page;
  if (
    typeof visit !== 'number' ||
    !Number.isSafeInteger(visit) ||
    visit < 0 ||
    !identifier(plugin) ||
    !identifier(contribution) ||
    typeof kind !== 'string' ||
    !Object.hasOwn(HOLDS, kind) ||
    typeof title !== 'string'
  ) {
    return undefined;
  }

  if (connection !== undefined && connection !== '' && !identifier(connection)) {
    return undefined;
  }

  const scoped = admitScope(scope);
  if (scoped === undefined) {
    return undefined;
  }

  const pageKind = kind as PageKindV1;
  const crumbList: string[] = [];
  for (const crumb of ownList(crumbs, PAGE_CONTEXT_LIMITS.crumbs)?.items ?? []) {
    if (typeof crumb === 'string') {
      crumbList.push(cut(crumb, PAGE_CONTEXT_LIMITS.crumb));
    }
  }

  const holds = HOLDS[pageKind];
  const readIn = typeof connection === 'string' && connection !== '' ? connection : undefined;
  const aboutSubject = admitSubjectForRecord(subject);
  const aboutFocus = holds.focus ? admitSubjectForRecord(focus) : undefined;
  const selected = holds.selection ? admitSelection(selection) : undefined;
  return {
    visit,
    page: {
      plugin,
      contribution,
      kind: pageKind,
      title: cut(title, PAGE_CONTEXT_LIMITS.title),
      crumbs: crumbList,
    },
    connection: readIn,
    subject:
      aboutSubject?.kind === holds.subject && isOfPage(aboutSubject, plugin, readIn)
        ? aboutSubject
        : undefined,
    focus: holds.linked || isOfPage(aboutFocus, plugin, readIn) ? aboutFocus : undefined,
    // One subject of another connection makes the selection one of another page: the count is of that page's rows too.
    selection: selected?.subjects.every((held) => isOfPage(held, plugin, readIn))
      ? selected
      : undefined,
    scope: scoped.scope,
    panel: admitPanel(panel),
    unsaved: unsaved === true,
  };
}

const sameList = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && a.every((text, at) => text === b[at]);

const samePage = (a: PageContextV1['page'], b: PageContextV1['page']): boolean =>
  a.plugin === b.plugin &&
  a.contribution === b.contribution &&
  a.kind === b.kind &&
  a.title === b.title &&
  sameList(a.crumbs, b.crumbs);

const sameScope = (
  a: readonly ScopeDimensionV1[] | undefined,
  b: readonly ScopeDimensionV1[] | undefined,
): boolean =>
  a === b ||
  (a !== undefined &&
    b !== undefined &&
    a.length === b.length &&
    a.every(
      (entry, at) =>
        entry.dimension === b[at]?.dimension &&
        entry.omitted === b[at]?.omitted &&
        sameList(entry.values, b[at]?.values ?? []),
    ));

const samePanel = (a: Panel | undefined, b: Panel | undefined): boolean =>
  a === b ||
  (a !== undefined && b !== undefined && a.tool === b.tool && sameLabelled(a.subject, b.subject));

/** Puts `before`'s object in the place of each member that equals it. */
function reuse(draft: Draft, before: PageContextV1 | undefined): void {
  if (before === undefined) {
    return;
  }

  draft.page = samePage(before.page, draft.page) ? before.page : draft.page;
  draft.subject = sameLabelled(before.subject, draft.subject) ? before.subject : draft.subject;
  draft.focus = sameLabelled(before.focus, draft.focus) ? before.focus : draft.focus;
  draft.selection = sameSelection(before.selection, draft.selection)
    ? before.selection
    : draft.selection;
  draft.scope = sameScope(before.scope, draft.scope) ? before.scope : draft.scope;
  draft.panel = samePanel(before.panel, draft.panel) ? before.panel : draft.panel;
}

/** Whether `reuse` found every member equal: a record that holds these members is `before`. */
const isBefore = (draft: Draft, before: PageContextV1 | undefined): boolean =>
  before !== undefined &&
  draft.visit === before.visit &&
  draft.connection === before.connection &&
  draft.unsaved === before.unsaved &&
  draft.page === before.page &&
  draft.subject === before.subject &&
  draft.focus === before.focus &&
  draft.selection === before.selection &&
  draft.scope === before.scope &&
  draft.panel === before.panel;

/** The record's text, as the bounded draft would be written. */
const textOf = (draft: Draft): string =>
  JSON.stringify({
    v: 1,
    visit: draft.visit,
    page: draft.page,
    connection: draft.connection,
    subject: draft.subject,
    focus: draft.focus,
    selection: draft.selection,
    scope: draft.scope,
    panel: draft.panel,
    unsaved: draft.unsaved,
  });

const fits = (draft: Draft): boolean => fitsUtf8(textOf(draft), PAGE_CONTEXT_LIMITS.bytes);

/**
 * Takes members out until the record fits in 8 KiB, in this order: the selection's subjects from the end (the count stays), the panel's subject, the focus, the subject. What the person is on matters more than what they selected. `false` when the
 * record does not fit with all four gone.
 */
function shrink(draft: Draft): boolean {
  if (fits(draft)) {
    return true;
  }

  const { selection } = draft;
  if (selection !== undefined && selection.subjects.length > 0) {
    // Fewer subjects is a smaller record, so the most that fit is found by halving: at most five measurements for 20 subjects.
    let low = 0;
    let high = selection.subjects.length - 1;
    while (low < high) {
      const middle = Math.ceil((low + high) / 2);
      draft.selection = { count: selection.count, subjects: selection.subjects.slice(0, middle) };
      if (fits(draft)) {
        low = middle;
      } else {
        high = middle - 1;
      }
    }

    draft.selection = { count: selection.count, subjects: selection.subjects.slice(0, low) };
    if (fits(draft)) {
      return true;
    }
  }

  if (draft.panel?.subject !== undefined) {
    draft.panel = { tool: draft.panel.tool };
    if (fits(draft)) {
      return true;
    }
  }

  if (draft.focus !== undefined) {
    draft.focus = undefined;
    if (fits(draft)) {
      return true;
    }
  }

  draft.subject = undefined;
  return fits(draft);
}

function freezeDraft(draft: Draft, before: PageContextV1 | undefined): PageContextV1 {
  const page =
    draft.page === before?.page
      ? draft.page
      : Object.freeze({ ...draft.page, crumbs: Object.freeze([...draft.page.crumbs]) });
  const selection =
    draft.selection === undefined || draft.selection === before?.selection
      ? draft.selection
      : freezeSelection(draft.selection);
  const scope =
    draft.scope === undefined || draft.scope === before?.scope
      ? draft.scope
      : Object.freeze(
          draft.scope.map((entry) =>
            Object.freeze({
              dimension: entry.dimension,
              values: Object.freeze([...entry.values]),
              ...(entry.omitted === undefined ? {} : { omitted: entry.omitted }),
            }),
          ),
        );
  const panel =
    draft.panel === undefined || draft.panel === before?.panel
      ? draft.panel
      : Object.freeze({ ...draft.panel });
  return Object.freeze({
    v: 1,
    visit: draft.visit,
    page,
    ...(draft.connection === undefined ? {} : { connection: draft.connection }),
    ...(draft.subject === undefined ? {} : { subject: draft.subject }),
    ...(draft.focus === undefined ? {} : { focus: draft.focus }),
    ...(selection === undefined ? {} : { selection }),
    ...(scope === undefined ? {} : { scope }),
    ...(panel === undefined ? {} : { panel }),
    unsaved: draft.unsaved,
  } satisfies PageContextV1);
}

/**
 * The record of the page on screen, bounded, or `undefined` when there is no page or the input is not one, or the record does not fit in 8 KiB with the subject, the focus and the panel's subject taken out. It answers `before` itself when the
 * bounded result equals it. `before` is the answer the caller last held; it is not read for anything but that comparison.
 */
export function derivePageContext(
  input: PageInput | undefined,
  before: PageContextV1 | undefined,
): PageContextV1 | undefined {
  const draft = bound(input);
  if (draft === undefined) {
    return undefined;
  }

  // The usual change is none: every member equals the last record's, which fit, so this one does, and nothing is measured or made.
  reuse(draft, before);
  if (isBefore(draft, before)) {
    return before;
  }

  if (!shrink(draft)) {
    return undefined;
  }

  // A record that had to be cut can be the one held already.
  reuse(draft, before);
  return isBefore(draft, before) ? before : freezeDraft(draft, before);
}
