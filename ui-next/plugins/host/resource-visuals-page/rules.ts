import { isLost } from '../connections/words';
import { failureText } from '../../../shell/core/failure';
import {
  HOST_SCOPE,
  touches,
  type HostSnapshot,
  type SettingsClient,
} from '../../../shell/settings/model/types';

// The person's visual rules as the Resource Visuals page edits them: one versioned document among the host's settings (`resourceVisuals.configuration`, version 2) that the backend's visual
// engine reads, a second one of what they change of the packs beside it, and the engine's own account of what it knows (the catalog) and of what a draft would do (the preview). The host refuses a commit whose revision is not the
// stored one plus one (another window wrote first), a rule the commit makes invalid, and an image it does not hold. A stored rule that no longer validates is skipped and
// reported, and it never blocks a change to another rule: the host compares its text, so the editor writes such a rule back exactly as it is stored.

export const VISUAL_SETTING = 'resourceVisuals.configuration';

/** What the person changes of the packs beside their rules (`resourceVisuals.overrides`, version 1): a release that knows only the rules leaves a setting it does not know as it is. */
export const OVERRIDES_SETTING = 'resourceVisuals.overrides';

/** The category of the host's settings that holds it: the store asks the host again for a commit that wrote to it, and for none other. */
const CATEGORY = 'resourceVisuals';

/** The most rules the editor writes (the host's own bound). */
export const MAX_VISUAL_RULES = 256;

/** The most conditions of a rule, and the most values of one condition (the engine's bounds). */
export const MAX_CONDITIONS = 8;
export const MAX_CONDITION_VALUES = 32;

/** The largest document the host stores, in UTF-8 bytes. */
const DOCUMENT_LIMIT = 256 * 1024;

export type VisualRuleTone =
  | 'neutral'
  | 'orange'
  | 'green'
  | 'blue'
  | 'purple'
  | 'pink'
  | 'red'
  | 'teal';

/** A style the engine resolved, as the window's visual store holds one (`VisualStyle` of the runtime): what the editor draws a pack's rule and a preview's winner with. */
export type VisualStyle = {
  readonly id: number;
  readonly icon?: string | undefined;
  readonly src?: string | undefined;
  readonly mode?: 'mask' | 'image' | undefined;
  readonly tone?: VisualRuleTone | undefined;
  readonly identity?: string | undefined;
};

/** The tones a rule may give, in the order the editor offers them. */
export const VISUAL_TONES: readonly VisualRuleTone[] = [
  'neutral',
  'blue',
  'green',
  'orange',
  'pink',
  'purple',
  'red',
  'teal',
];

export type VisualScalar = string | number | boolean;
export type VisualOp = 'eq' | 'in' | 'present';

/** One condition of a rule: a fact, the key of a map fact, and the test. */
export type VisualSelector = {
  readonly field: string;
  readonly key?: string | undefined;
  readonly op: VisualOp;
  readonly value?: VisualScalar | undefined;
  readonly values?: readonly VisualScalar[] | undefined;
};

/** What a rule applies to: the resources of one type, or every connection or folder of one plugin. */
export type VisualTarget =
  | { readonly provider: string; readonly type: string }
  | { readonly connection: { readonly plugin: string } }
  | { readonly folder: { readonly plugin: string } };

/** What a rule draws: a glyph of the kit, or an image (`asset`, the id `PutAsset` answered); a tone; and the name a reader hears for it. */
export type VisualRuleStyle = {
  readonly icon?: string | undefined;
  readonly asset?: string | undefined;
  readonly tone?: VisualRuleTone | undefined;
  readonly identity?: string | undefined;
};

export type VisualRule = {
  readonly id: string;
  readonly label?: string | undefined;
  readonly enabled?: boolean | undefined;
  readonly target: VisualTarget;
  readonly when?: readonly VisualSelector[] | undefined;
  /** The category of the parts the rule styles (`container`) instead of the resource. */
  readonly part?: string | undefined;
  readonly style: VisualRuleStyle;
  /** The resource's style is inherited by what it owns. */
  readonly propagate?: boolean | undefined;
  /** Among rules that match as specifically, the lower order wins. */
  readonly order?: number | undefined;
};

/** A rule of the stored document: its text, written back as it is until the person changes the rule, and the rule, when the text has a rule's shape. */
export type StoredRule = { readonly text: string; readonly rule: VisualRule | undefined };

/** The person's own style of the types a target covers. It stands among the packs' type styles, below every rule. */
export type VisualTypeRule = {
  readonly target: { readonly provider: string; readonly type: string };
  readonly style: VisualRuleStyle;
};

/** A type style of the stored document, kept as a rule is: by its text. */
export type StoredType = { readonly text: string; readonly rule: VisualTypeRule | undefined };

/** What the person changes of one rule of a pack: it is off, or the resource's visual is its own and not that of what it owns. */
export type VisualPackChange = {
  readonly rule: string;
  readonly off?: boolean | undefined;
  readonly own?: boolean | undefined;
  /** `false`: kept, and in no force. */
  readonly enabled?: boolean | undefined;
  /** The rule of the person's that it was made for: without that rule it is in no force. */
  readonly by?: string | undefined;
};

export type StoredChange = { readonly text: string; readonly rule: VisualPackChange | undefined };

/** What the person has of one entry, as they saw it. */
export type Seen = {
  readonly rules: readonly StoredRule[];
  readonly changes: readonly StoredChange[];
  readonly type: StoredType | undefined;
};

export const UNSEEN: Seen = Object.freeze({
  rules: Object.freeze([]),
  changes: Object.freeze([]),
  type: undefined,
});

export type VisualDocument = {
  readonly revision: number;
  readonly rules: readonly StoredRule[];
  readonly types: readonly StoredType[];
  readonly changes: readonly StoredChange[];
  readonly disabledPacks: readonly string[];
  /** What is changed of the packs is stored, and cannot be read: the engine says why. */
  readonly damaged?: boolean | undefined;
};

export const EMPTY_VISUAL_DOCUMENT: VisualDocument = Object.freeze({
  revision: 0,
  rules: Object.freeze([]),
  types: Object.freeze([]),
  changes: Object.freeze([]),
  disabledPacks: Object.freeze([]),
});

/** A problem the engine reports: of a rule (`index` in its list, `rule` its id) or, at -1, of the whole document or pack. */
export type VisualIssue = {
  readonly index: number;
  readonly rule?: string | undefined;
  readonly message: string;
};

export type VisualFactKind = 'string' | 'strings' | 'stringMap' | 'bool' | 'number';
export type VisualFactField = {
  readonly name: string;
  readonly kind: VisualFactKind;
  readonly description?: string | undefined;
};

/** The facts of every connection and folder (the engine's own). */
export const NAMED_FACTS: readonly VisualFactField[] = Object.freeze([
  { name: 'name', kind: 'string' },
  { name: 'id', kind: 'string' },
  { name: 'labels', kind: 'stringMap' },
]);

export type VisualCatalogTarget = {
  readonly provider: string;
  readonly type: string;
  readonly label: string;
  readonly facts: readonly VisualFactField[];
  readonly parts?: readonly string[] | undefined;
};

export type VisualCatalogNamed = {
  readonly plugin: string;
  readonly id: string;
  readonly name: string;
};

/** A rule of a plugin's pack, as the pack holds it, with the style it resolves to. */
export type VisualPackRule = {
  readonly id: string;
  /** The id that a rule and the same rule for each part share. */
  readonly group: string;
  readonly label?: string | undefined;
  readonly target: VisualTarget;
  readonly when?: readonly VisualSelector[] | undefined;
  readonly part?: string | undefined;
  readonly style: VisualStyle | null;
  readonly propagate?: boolean | undefined;
  readonly order?: number | undefined;
  /** The stored id of the image the style draws. */
  readonly asset?: string | undefined;
  /** How many things the group matches among what is read, null where nothing was read that it targets. */
  readonly matches: number | null;
  /** On the first rule of a group of more: how many things met each set of its rules, a bit for each in their order. */
  readonly hits?: ReadonlyArray<{ readonly rules: number; readonly matches: number }> | undefined;
};

/** The style a pack gives the types a target covers. */
export type VisualPackType = {
  readonly target: { readonly provider: string; readonly type: string };
  readonly label?: string | undefined;
  readonly style: VisualStyle | null;
  readonly asset?: string | undefined;
  readonly matches: number | null;
};

export type VisualPack = {
  readonly id: string;
  readonly plugin: string;
  readonly enabled: boolean;
  readonly rules: readonly VisualPackRule[];
  readonly types: readonly VisualPackType[];
  readonly issues: readonly VisualIssue[];
};

/** What the engine knows: the types it has seen, the connections and folders, the plugins' packs, and the problems of the person's rules. */
export type VisualCatalog = {
  readonly targets: readonly VisualCatalogTarget[];
  readonly connections: readonly VisualCatalogNamed[];
  readonly folders: readonly VisualCatalogNamed[];
  readonly packs: readonly VisualPack[];
  /** What the person's rules match, by group. */
  readonly userMatches: Readonly<Record<string, number | null>>;
  readonly userIssues: readonly VisualIssue[];
  /** Those of what the person changes of the packs: by their place among the types and then the changes, or -1 of all of it. */
  readonly overrideIssues: readonly VisualIssue[];
};

/** What a person is changing, as one: a rule and the same rule for each part, or the style of a type. */
export type VisualPreviewDraft = {
  readonly rules?: readonly VisualRule[] | undefined;
  readonly types?: readonly VisualTypeRule[] | undefined;
  /** The rules of a pack it stands over, each as the draft has it. */
  readonly packs?: readonly VisualPackChange[] | undefined;
  /** The stored rules it leaves out. */
  readonly drops?: readonly string[] | undefined;
};

/** One thing a draft matches: what it shows now and what it would show. */
export type VisualMatch = {
  readonly key: string;
  readonly name: string;
  readonly kind?: string | undefined;
  readonly plugin?: string | undefined;
  readonly connection?: string | undefined;
  readonly now: VisualStyle | null;
  readonly next: VisualStyle | null;
};

/** What a draft matches: how many things, the first of them, and what is wrong with the draft. */
export type VisualPreview = {
  readonly matches: number;
  readonly items: readonly VisualMatch[];
  readonly issues: readonly VisualIssue[];
  /** `false`: nothing was read that the draft targets. */
  readonly read: boolean;
};

export type VisualAsset = { readonly id: string; readonly src: string };

/** The engine's calls the editor makes: a seam, so a test answers from memory. The production one is `service.ts`. */
export type VisualEngineClient = {
  readonly catalog: () => Promise<VisualCatalog>;
  readonly preview: (draft: VisualPreviewDraft) => Promise<VisualPreview>;
  /** Stores the image of a rule. */
  readonly putAsset: (name: string, base64: string) => Promise<VisualAsset>;
  /** Stores the image of a type, which only the overrides name, so that a release that does not read them leaves it. */
  readonly putPicture: (name: string, base64: string) => Promise<VisualAsset>;
};

/** What the editor needs of the host's settings service. */
export type VisualSettingsClient = Pick<
  SettingsClient,
  'snapshot' | 'commit' | 'onChanged' | 'onReconnect'
>;

/** The address the host serves a stored image at. */
export const assetSource = (id: string): string | undefined =>
  /^[0-9a-f]{64}$/u.test(id) ? `/_visuals/${id}.png` : undefined;

/** The ids of the person's rules the engine skips (they no longer validate): the editor never rewrites one, or the host would refuse the change. */
export const skippedRules = (issues: readonly VisualIssue[]): ReadonlySet<string> =>
  new Set(
    issues.flatMap((issue) => (issue.index >= 0 && issue.rule !== undefined ? [issue.rule] : [])),
  );

const isObject = (value: unknown): value is Readonly<Record<string, unknown>> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

const isText = (value: unknown): value is string => typeof value === 'string';

function targetOf(value: unknown): VisualTarget | undefined {
  if (!isObject(value)) {
    return undefined;
  }

  if (isText(value.provider) && isText(value.type)) {
    return { provider: value.provider, type: value.type };
  }

  if (isObject(value.connection) && isText(value.connection.plugin)) {
    return { connection: { plugin: value.connection.plugin } };
  }

  if (isObject(value.folder) && isText(value.folder.plugin)) {
    return { folder: { plugin: value.folder.plugin } };
  }

  return undefined;
}

/** A stored rule the editor can show and change: a user rule with a target and a style. The host validates the rest. */
export function ruleOf(value: unknown): VisualRule | undefined {
  if (
    !isObject(value) ||
    !isText(value.id) ||
    !value.id.startsWith('user/') ||
    !isObject(value.style)
  ) {
    return undefined;
  }

  const target = targetOf(value.target);
  return target === undefined ? undefined : { ...(value as VisualRule), target };
}

function typeRuleOf(value: unknown): VisualTypeRule | undefined {
  const target = isObject(value) && isObject(value.style) ? targetOf(value.target) : undefined;
  return target !== undefined && 'provider' in target
    ? { target, style: (value as VisualTypeRule).style }
    : undefined;
}

function changeOf(value: unknown): VisualPackChange | undefined {
  return isObject(value) && isText(value.rule) ? (value as VisualPackChange) : undefined;
}

/** Where the JSON string that opens at `at` ends: the index of its closing quote. */
function stringEnd(text: string, at: number): number {
  let index = at + 1;
  while (text[index] !== '"') {
    index += text[index] === '\\' ? 2 : 1;
  }

  return index;
}

/** The text of each element of the top-level array `list` of a JSON document that parses, as it is written there. */
export function storedTexts(text: string, list: 'rules' | 'types' | 'packs'): readonly string[] {
  const texts: string[] = [];
  let depth = 0;
  let expectKey = false;
  let member = '';
  let inside = false;
  let start = -1;
  for (let index = 0; index < text.length; index++) {
    const char = text[index];
    if (char === ' ' || char === '\n' || char === '\r' || char === '\t') {
      continue;
    }

    if (inside && depth === 2 && start < 0 && char !== ']' && char !== ',') {
      start = index;
    }

    if (char === '"') {
      const end = stringEnd(text, index);
      if (depth === 1 && expectKey) {
        member = JSON.parse(text.slice(index, end + 1)) as string;
        expectKey = false;
      }

      index = end;
    } else if (char === '{' || char === '[') {
      depth++;
      expectKey = depth === 1;
      if (depth === 2 && member === list) {
        // Of a member that is there twice the last counts, as it does for a parser.
        texts.length = 0;
        inside = char === '[';
      }
    } else if (char === '}' || char === ']') {
      if (inside && depth === 2) {
        if (start >= 0) {
          texts.push(text.slice(start, index).trimEnd());
        }

        inside = false;
        start = -1;
      }

      depth--;
    } else if (char === ',') {
      expectKey = depth === 1;
      if (inside && depth === 2) {
        texts.push(text.slice(start, index).trimEnd());
        start = -1;
      }
    }
  }

  return texts;
}

/** The elements of the list `member` of a document, each with its text. */
function listOf<T>(
  text: string,
  value: Readonly<Record<string, unknown>>,
  member: 'rules' | 'types' | 'packs',
  read: (element: unknown) => T | undefined,
): ReadonlyArray<{ readonly text: string; readonly rule: T | undefined }> {
  const list = value[member];
  if (!Array.isArray(list)) {
    return [];
  }

  const texts = storedTexts(text, member);
  return list.map((element: unknown, at) => ({
    text: texts[at] ?? JSON.stringify(element),
    rule: read(element),
  }));
}

/** The overrides a stored value holds, or undefined where it holds none that this editor reads. */
function overridesOf(text: string): Readonly<Record<string, unknown>> | undefined {
  if (text === '') {
    return {};
  }

  try {
    const value: unknown = JSON.parse(text);
    return isObject(value) && value.version === 1 ? value : undefined;
  } catch {
    return undefined;
  }
}

/** The document the two stored values hold. Throws when the first is not a version 2 document. */
export function documentOf(text: string, overrides = ''): VisualDocument {
  const value: unknown = JSON.parse(text);
  if (!isObject(value) || value.version !== 2) {
    throw new Error('The visual rules are not a version 2 document.');
  }

  const others = overridesOf(overrides);
  const known = others ?? {};
  const { revision, packs } = value;
  return {
    revision:
      typeof revision === 'number' && Number.isSafeInteger(revision) && revision >= 0
        ? revision
        : 0,
    rules: listOf(text, value, 'rules', ruleOf),
    types: listOf(overrides, known, 'types', typeRuleOf),
    changes: listOf(overrides, known, 'packs', changeOf),
    disabledPacks:
      isObject(packs) && Array.isArray(packs.disabled) ? packs.disabled.filter(isText) : [],
    ...(others === undefined ? { damaged: true } : {}),
  };
}

/** The text of `held` at `revision`: every rule as its text holds it. */
export function documentText(held: VisualDocument, revision: number): string {
  const members = [
    '"version":2',
    `"revision":${String(revision)}`,
    `"rules":[${held.rules.map((rule) => rule.text).join(',')}]`,
  ];
  if (held.disabledPacks.length > 0) {
    members.push(`"packs":${JSON.stringify({ disabled: held.disabledPacks })}`);
  }

  return `{${members.join(',')}}`;
}

/** The text of what `held` changes of the packs. */
export function overridesText(held: VisualDocument): string {
  const members = ['"version":1'];
  if (held.types.length > 0) {
    members.push(`"types":[${held.types.map((rule) => rule.text).join(',')}]`);
  }

  if (held.changes.length > 0) {
    members.push(`"packs":[${held.changes.map((rule) => rule.text).join(',')}]`);
  }

  return `{${members.join(',')}}`;
}

/** A rule the person wrote, as the document stores it. */
export const storedRule = (rule: VisualRule): StoredRule => ({ text: JSON.stringify(rule), rule });

const CHANGED = 'This rule was changed in another window. Review it and try again.';

type Stored<T> = { readonly text: string; readonly rule: T | undefined };

/**
 * `held` with `next` in place of `seen`, what the person saw of one entry, as one action. The host may hold another document by now. What the person saw must still be there as they saw it, and what they write must not be there
 * unless they saw it: the change fails otherwise, and says why. One with the id of one that was seen takes its place, one that has no successor goes, and the others go after them.
 */
function replaced<T>(
  held: ReadonlyArray<Stored<T>>,
  next: readonly T[],
  seen: ReadonlyArray<Stored<T>>,
  idOf: (rule: T) => string,
): ReadonlyArray<Stored<T>> {
  if (next.length + seen.length === 0) {
    return held;
  }

  const places = new Map<number, string | undefined>();
  for (const stored of seen) {
    const id = stored.rule === undefined ? undefined : idOf(stored.rule);
    const at = held.findIndex(({ text }, index) => text === stored.text && !places.has(index));
    if (at < 0) {
      throw new Error(
        id !== undefined && held.some(({ rule }) => rule !== undefined && idOf(rule) === id)
          ? CHANGED
          : 'This rule was deleted in another window.',
      );
    }

    places.set(at, id);
  }

  const left = new Map(next.map((rule) => [idOf(rule), { text: JSON.stringify(rule), rule }]));
  const end = places.size === 0 ? held.length : Math.max(...places.keys()) + 1;
  const out: Array<Stored<T>> = [];
  let behind = 0;
  held.forEach((stored, at) => {
    const id = stored.rule === undefined ? undefined : idOf(stored.rule);
    const mine = id === undefined ? undefined : left.get(id);
    if (places.has(at)) {
      if (mine !== undefined && id !== undefined) {
        out.push(mine);
        left.delete(id);
      }
    } else {
      if (mine !== undefined && id !== undefined) {
        // It is there already: what an earlier try of the same change wrote, or another window's.
        if (mine.text !== stored.text) {
          throw new Error(CHANGED);
        }

        left.delete(id);
      }

      out.push(stored);
    }

    if (at < end) {
      behind = out.length;
    }
  });
  return out.toSpliced(behind, 0, ...left.values());
}

const NO_CHANGES: readonly VisualPackChange[] = [];

/** `held` with the rules and the changes of a pack that one entry has. `ranked`: an entry without an order yet comes after every other. */
export function withEntry(
  held: VisualDocument,
  next: {
    readonly rules: readonly VisualRule[];
    readonly changes?: readonly VisualPackChange[] | undefined;
  },
  seen: Seen,
  ranked = false,
): VisualDocument {
  const order = 1 + Math.max(-1, ...held.rules.map(({ rule }) => rule?.order ?? 0));
  const rules = ranked
    ? next.rules.map((rule) => (rule.order === undefined ? { ...rule, order } : rule))
    : next.rules;
  return {
    ...held,
    rules: replaced(held.rules, rules, seen.rules, ({ id }) => id),
    changes: replaced(held.changes, next.changes ?? NO_CHANGES, seen.changes, ({ rule }) => rule),
  };
}

/**
 * `held` with the entry of the person's own at `at` moved one place up or down. `entries` are those entries in their order, each with its rules. The rules of one entry have one order, and only the orders of these entries
 * change. `skipped` are the rules the engine skips, which keep their text.
 */
export function moved(
  held: VisualDocument,
  entries: ReadonlyArray<readonly StoredRule[]>,
  at: number,
  step: -1 | 1,
  skipped: ReadonlySet<string>,
): VisualDocument {
  const [mine, other] = [entries[at], entries[at + step]];
  if (mine === undefined || other === undefined) {
    return held;
  }

  // Both are as the person saw them, or the change fails.
  replaced(held.rules, [], [...mine, ...other], ({ id }) => id);
  const next = entries.with(at, other).with(at + step, mine);
  const placeOf = new Map(
    next.flatMap((stored, place) => stored.map(({ text }) => [text, place] as const)),
  );
  const slots = held.rules.flatMap(({ text }, index) => (placeOf.has(text) ? [index] : []));
  const listed = slots
    .map((index) => held.rules[index])
    .toSorted((a, b) => (placeOf.get(a.text) ?? 0) - (placeOf.get(b.text) ?? 0));
  const rules = [...held.rules];
  slots.forEach((slot, index) => {
    const stored = listed[index];
    const order = placeOf.get(stored.text);
    rules[slot] =
      stored.rule === undefined || skipped.has(stored.rule.id) || stored.rule.order === order
        ? stored
        : storedRule({ ...stored.rule, order });
  });
  return { ...held, rules };
}

/** `held` with the person's style of the types `target` covers, or without one. */
export function withType(
  held: VisualDocument,
  target: VisualTypeRule['target'],
  style: VisualRuleStyle | undefined,
  seen: StoredType | undefined,
): VisualDocument {
  return {
    ...held,
    types: replaced(
      held.types,
      style === undefined ? [] : [{ target, style }],
      seen === undefined ? [] : [seen],
      (rule) => `${rule.target.provider}\n${rule.target.type}`,
    ),
  };
}

/** `held` without a type style, which may be one that cannot be read. */
export const withoutType = (held: VisualDocument, seen: StoredType): VisualDocument => ({
  ...held,
  types: replaced(held.types, [], [seen], () => ''),
});

/** `seen` after a change of this window's, which made `after` of `before`: what the person saw there is what the change made of it, so their draft stands on it. */
export function followed(seen: Seen, before: VisualDocument, after: VisualDocument): Seen {
  const follow = <T>(
    stored: Stored<T>,
    was: ReadonlyArray<Stored<T>>,
    is: ReadonlyArray<Stored<T>>,
    idOf: (rule: T) => string,
  ): Stored<T> => {
    const { rule } = stored;
    return rule === undefined || !was.some(({ text }) => text === stored.text)
      ? stored
      : (is.find((each) => each.rule !== undefined && idOf(each.rule) === idOf(rule)) ?? stored);
  };
  return {
    rules: seen.rules.map((each) => follow(each, before.rules, after.rules, ({ id }) => id)),
    changes: seen.changes.map((each) =>
      follow(each, before.changes, after.changes, ({ rule }) => rule),
    ),
    type: seen.type,
  };
}

/** `held` with the pack turned on or off. */
export function withPack(held: VisualDocument, pack: string, enabled: boolean): VisualDocument {
  const others = held.disabledPacks.filter((id) => id !== pack);
  return { ...held, disabledPacks: enabled ? others : [...others, pack] };
}

/** The words a failed call says, when they are words for a person: one line, not too long. */
export function visualProblem(error: unknown, fallback: string): string {
  if (isLost(error)) {
    return fallback;
  }

  const said = error instanceof Error ? error.message : typeof error === 'string' ? error : '';
  const message = failureText(said).text;
  return message !== '' &&
    !message.startsWith('rpc error:') &&
    message.length <= 300 &&
    !message.includes('\n') &&
    !message.trimStart().startsWith('{')
    ? message
    : fallback;
}

/** The two stored texts. */
function storedText(snapshot: HostSnapshot): readonly [rules: string, overrides: string] {
  const settings = snapshot.categories.resourceVisuals?.settings;
  const textOf = (id: 'configuration' | 'overrides'): string | undefined => {
    const raw = settings?.[id]?.value ?? settings?.[id]?.default;
    return typeof raw === 'string' ? raw : undefined;
  };
  const rules = textOf('configuration');
  if (rules === undefined) {
    throw new Error('The visual rules are unavailable.');
  }

  return [rules, textOf('overrides') ?? ''];
}

export type VisualDocumentState = {
  readonly phase: 'loading' | 'ready' | 'failed';
  readonly document: VisualDocument;
};

export type VisualDocumentStore = {
  readonly getSnapshot: () => VisualDocumentState;
  readonly subscribe: (listener: () => void) => () => void;
  readonly refresh: () => Promise<void>;
  /** Writes `update` of the document the host holds now as its next revision. One change at a time; a change that changes nothing writes nothing. Told what it made of what, before it is shown. It fails when the host does not answer in time, and goes on then: an answer that comes later is taken as it comes. */
  readonly change: (
    update: (current: VisualDocument) => VisualDocument,
    made?: (before: VisualDocument, after: VisualDocument) => void,
  ) => Promise<void>;
};

/** How long the host may take over a call: as long as the kit waits for a read before it says that nothing is known. */
export const PATIENCE_MS = 5_000;

/** `call`, or `late` as a failure once it took too long. What comes of it later is not waited for. */
export async function within<T>(
  call: Promise<T>,
  late: string | Error,
  limit = PATIENCE_MS,
): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const over = new Promise<never>((_, fail) => {
    timer = setTimeout(() => {
      fail(typeof late === 'string' ? new Error(late) : late);
    }, limit);
  });
  try {
    return await Promise.race([call, over]);
  } finally {
    clearTimeout(timer);
  }
}

const SILENT = 'The host did not answer. Nothing was saved.';

const NOT_KNOWN = 'The host did not answer. It is not known whether this was saved.';

/** A change that the host did not answer in time. `answered` settles with the answer, if one comes. */
class Unanswered extends Error {
  constructor(readonly answered: Promise<unknown>) {
    super(NOT_KNOWN);
  }
}

/** Says why a change failed, and, where only the answer was late, what the answer is once it comes: nothing for one that was saved. What was said since stays. */
export function tellProblem(
  error: unknown,
  fallback: string,
  say: (next: (held: string | undefined) => string | undefined) => void,
): void {
  const message = visualProblem(error, fallback);
  say(() => message);
  if (error instanceof Unanswered) {
    const instead = (next: string | undefined): void => {
      say((held) => (held === message ? next : held));
    };
    error.answered.then(
      () => {
        instead(undefined);
      },
      (later: unknown) => {
        // A call that broke says nothing of what the host did with it.
        if (!isLost(later)) {
          instead(visualProblem(later, fallback));
        }
      },
    );
  }
}

/** The stored document, read while something listens, and written one change at a time over what the host holds then. */
export function createVisualDocumentStore(client: VisualSettingsClient): VisualDocumentStore {
  const listeners = new Set<() => void>();
  let state: VisualDocumentState = { phase: 'loading', document: EMPTY_VISUAL_DOCUMENT };
  let held: readonly [string, string] | undefined;
  let reads = 0;
  let writing: Promise<unknown> = Promise.resolve();
  let stops: ReadonlyArray<() => void> = [];

  const publish = (phase: VisualDocumentState['phase'], next = state.document): void => {
    if (state.phase !== phase || state.document !== next) {
      state = { phase, document: next };
      for (const listener of [...listeners]) {
        listener();
      }
    }
  };

  /** The document of a stored text: the one held when the text is the same, so a read that finds nothing new draws nothing. */
  const read = (texts: readonly [string, string]): VisualDocument =>
    held !== undefined && texts[0] === held[0] && texts[1] === held[1]
      ? state.document
      : documentOf(...texts);
  const remember = (texts: readonly [string, string]): VisualDocument => {
    const document = read(texts);
    held = texts;
    return document;
  };

  const refresh = async (): Promise<void> => {
    const turn = ++reads;
    try {
      const texts = storedText(await client.snapshot(HOST_SCOPE));
      if (turn === reads) {
        publish('ready', remember(texts));
      }
    } catch {
      if (turn === reads) {
        publish('failed');
      }
    }
  };

  return {
    getSnapshot: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        const changed = (): void => {
          void refresh();
        };

        stops = [
          client.onChanged((change) => {
            if (touches(change, CATEGORY)) {
              changed();
            }
          }),
          ...(client.onReconnect === undefined ? [] : [client.onReconnect(changed)]),
        ];
        changed();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          ++reads;
          for (const stop of stops) {
            stop();
          }

          stops = [];
        }
      };
    },
    refresh,
    change: async (update, made) => {
      const write = writing.then(async () => {
        const texts = storedText(await within(client.snapshot(HOST_SCOPE), SILENT));
        const current = read(texts);
        const next = update(current);
        if (next === current) {
          return;
        }

        if (next.rules.length > MAX_VISUAL_RULES) {
          throw new Error(`A person's rules are at most ${String(MAX_VISUAL_RULES)}.`);
        }

        const written = documentText(next, current.revision + 1);
        const overrides = overridesText(next);
        const encoder = new TextEncoder();
        if ([written, overrides].some((text) => encoder.encode(text).length > DOCUMENT_LIMIT)) {
          throw new Error('The visual rules are too large.');
        }

        // The rules are written with every change: their revision orders the changes of both.
        const committed = client.commit(HOST_SCOPE, {
          [VISUAL_SETTING]: written,
          ...(next.types === current.types && next.changes === current.changes
            ? {}
            : { [OVERRIDES_SETTING]: overrides }),
        });
        let waited = true;
        const taken = committed.then((result) => {
          if (!result.applied || result.uncertain) {
            throw new Error(
              result.message === '' ? 'The visual rules could not be saved.' : result.message,
            );
          }

          const after = storedText(result.snapshot);
          if (waited) {
            ++reads;
            const document = remember(after);
            made?.(current, document);
            publish('ready', document);
          } else {
            // Others may have written since: what is stored now is read again.
            made?.(current, documentOf(...after));
            void refresh();
          }
        });
        try {
          await within(taken, new Unanswered(taken));
        } catch (error) {
          throw isLost(error) ? new Error(NOT_KNOWN) : error;
        } finally {
          waited = false;
        }
      });
      writing = write.catch(() => undefined);
      return write;
    },
  };
}
