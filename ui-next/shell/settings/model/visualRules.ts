import { HOST_SCOPE, touches, type HostSnapshot, type SettingsClient } from './types';

// The person's visual rules as Settings edits them: one versioned document among the host's settings (`resourceVisuals.configuration`, version 2) that the backend's visual
// engine reads, and the engine's own account of what it knows (the catalog) and of what a draft would do (the preview). The host refuses a commit whose revision is not the
// stored one plus one (another window wrote first), a rule the commit makes invalid, and an image it does not hold. A stored rule that no longer validates is skipped and
// reported, and it never blocks a change to another rule: the host compares its text, so the editor writes such a rule back exactly as it is stored.

export const VISUAL_SETTING = 'resourceVisuals.configuration';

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

export type VisualDocument = {
  readonly revision: number;
  readonly rules: readonly StoredRule[];
  readonly disabledPacks: readonly string[];
};

export const EMPTY_VISUAL_DOCUMENT: VisualDocument = Object.freeze({
  revision: 0,
  rules: Object.freeze([]),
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

/** A rule of a plugin's pack, with the style it resolves to. */
export type VisualPackRule = {
  readonly id: string;
  readonly label?: string | undefined;
  readonly target: VisualTarget;
  readonly when?: readonly VisualSelector[] | undefined;
  readonly part?: string | undefined;
  readonly style: VisualStyle | null;
};

export type VisualPack = {
  readonly id: string;
  readonly plugin: string;
  readonly enabled: boolean;
  readonly rules: readonly VisualPackRule[];
  readonly issues: readonly VisualIssue[];
};

/** What the engine knows: the types it has seen, the connections and folders, the plugins' packs, and the problems of the person's rules. */
export type VisualCatalog = {
  readonly targets: readonly VisualCatalogTarget[];
  readonly connections: readonly VisualCatalogNamed[];
  readonly folders: readonly VisualCatalogNamed[];
  readonly packs: readonly VisualPack[];
  readonly userIssues: readonly VisualIssue[];
};

/** What a draft would do: how many things it matches, some of them, the ones it would restyle (with their style), and its problems. */
export type VisualPreview = {
  readonly matches: number;
  readonly samples: ReadonlyArray<{ readonly key: string; readonly label: string }>;
  readonly winners: ReadonlyArray<{
    readonly key: string;
    readonly label: string;
    readonly style: VisualStyle | null;
  }>;
  readonly issues: readonly VisualIssue[];
};

export type VisualAsset = { readonly id: string; readonly src: string };

/** The engine's calls the editor makes: a seam, so a test answers from memory. The production one is `../visualService.ts`. */
export type VisualEngineClient = {
  readonly catalog: () => Promise<VisualCatalog>;
  readonly preview: (draft: VisualRule) => Promise<VisualPreview>;
  readonly putAsset: (name: string, base64: string) => Promise<VisualAsset>;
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

/** Where the JSON string that opens at `at` ends: the index of its closing quote. */
function stringEnd(text: string, at: number): number {
  let index = at + 1;
  while (text[index] !== '"') {
    index += text[index] === '\\' ? 2 : 1;
  }

  return index;
}

/** The text of each element of the top-level `rules` array of a JSON document that parses, as it is written there. */
export function storedRuleTexts(text: string): readonly string[] {
  const texts: string[] = [];
  let depth = 0;
  let expectKey = false;
  let member = '';
  let inRules = false;
  let start = -1;
  for (let index = 0; index < text.length; index++) {
    const char = text[index];
    if (char === ' ' || char === '\n' || char === '\r' || char === '\t') {
      continue;
    }

    if (inRules && depth === 2 && start < 0 && char !== ']' && char !== ',') {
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
      inRules ||= depth === 2 && char === '[' && member === 'rules';
    } else if (char === '}' || char === ']') {
      if (inRules && depth === 2) {
        if (start >= 0) {
          texts.push(text.slice(start, index).trimEnd());
        }

        inRules = false;
        start = -1;
      }

      depth--;
    } else if (char === ',') {
      expectKey = depth === 1;
      if (inRules && depth === 2) {
        texts.push(text.slice(start, index).trimEnd());
        start = -1;
      }
    }
  }

  return texts;
}

/** The document a stored value holds. Throws when it is not a version 2 document. */
export function documentOf(text: string): VisualDocument {
  const value: unknown = JSON.parse(text);
  if (!isObject(value) || value.version !== 2) {
    throw new Error('The visual rules are not a version 2 document.');
  }

  const { revision, rules, packs } = value;
  const stored = Array.isArray(rules) ? rules : [];
  const texts = storedRuleTexts(text);
  return {
    revision:
      typeof revision === 'number' && Number.isSafeInteger(revision) && revision >= 0
        ? revision
        : 0,
    rules: stored.map((rule: unknown, at) => ({
      text: texts[at] ?? JSON.stringify(rule),
      rule: ruleOf(rule),
    })),
    disabledPacks:
      isObject(packs) && Array.isArray(packs.disabled) ? packs.disabled.filter(isText) : [],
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

/** A rule the person wrote, as the document stores it. */
export const storedRule = (rule: VisualRule): StoredRule => ({ text: JSON.stringify(rule), rule });

/** The rules with each one the editor may rewrite numbered by its place: the place in the list is the order among rules that match as specifically. A rule it cannot read, or one the engine skips, keeps its text. */
export function numbered(
  rules: readonly StoredRule[],
  skipped: ReadonlySet<string>,
): readonly StoredRule[] {
  return rules.map((stored, order) =>
    stored.rule === undefined || skipped.has(stored.rule.id) || stored.rule.order === order
      ? stored
      : storedRule({ ...stored.rule, order }),
  );
}

/**
 * Where the rule the person saw stands in `held`, the document the host holds now: the rule of its id, or for a rule the editor cannot read the same text. Another window may have written since the
 * person saw it, so a rule that is gone, or whose text is not what they saw, is not touched: the change fails and says why.
 */
function placeOf(held: VisualDocument, seen: StoredRule): number {
  const id = seen.rule?.id;
  const at = held.rules.findIndex((stored) =>
    id === undefined
      ? stored.rule === undefined && stored.text === seen.text
      : stored.rule?.id === id,
  );
  if (at < 0) {
    throw new Error('This rule was deleted in another window.');
  }

  if (held.rules[at]?.text !== seen.text) {
    throw new Error('This rule was changed in another window. Review it and try again.');
  }

  return at;
}

/**
 * `held` with `rule` in place of `seen`, the rule as the person saw it. A new rule (`seen` absent) goes after the others, or in place of the rule of its id when an earlier save of the same draft
 * already wrote it.
 */
export function withRule(
  held: VisualDocument,
  rule: VisualRule,
  seen?: StoredRule,
): VisualDocument {
  if (seen !== undefined) {
    return { ...held, rules: held.rules.with(placeOf(held, seen), storedRule(rule)) };
  }

  const at = held.rules.findIndex((stored) => stored.rule?.id === rule.id);
  return at >= 0
    ? { ...held, rules: held.rules.with(at, storedRule({ ...rule, order: at })) }
    : { ...held, rules: [...held.rules, storedRule({ ...rule, order: held.rules.length })] };
}

/** `held` with the rule the person saw moved one place up or down; `skipped` are the rules the engine skips, which keep their text. */
export function moved(
  held: VisualDocument,
  seen: StoredRule,
  step: -1 | 1,
  skipped: ReadonlySet<string>,
): VisualDocument {
  const from = placeOf(held, seen);
  const to = from + step;
  if (to < 0 || to >= held.rules.length) {
    return held;
  }

  const rules = held.rules.slice();
  [rules[from], rules[to]] = [rules[to], rules[from]];
  return { ...held, rules: numbered(rules, skipped) };
}

/** `held` without the rule the person saw. */
export function without(held: VisualDocument, seen: StoredRule): VisualDocument {
  const at = placeOf(held, seen);
  return { ...held, rules: held.rules.filter((_, index) => index !== at) };
}

/** `held` with the pack turned on or off. */
export function withPack(held: VisualDocument, pack: string, enabled: boolean): VisualDocument {
  const others = held.disabledPacks.filter((id) => id !== pack);
  return { ...held, disabledPacks: enabled ? others : [...others, pack] };
}

/** The words a failed call says, when they are words for a person: one line, not too long. */
export function visualProblem(error: unknown, fallback: string): string {
  const message = error instanceof Error ? error.message : typeof error === 'string' ? error : '';
  return message !== '' &&
    message.length <= 300 &&
    !message.includes('\n') &&
    !message.trimStart().startsWith('{')
    ? message
    : fallback;
}

function storedText(snapshot: HostSnapshot): string {
  const setting = snapshot.categories.resourceVisuals?.settings.configuration;
  const raw = setting?.value ?? setting?.default;
  if (typeof raw !== 'string') {
    throw new Error('The visual rules are unavailable.');
  }

  return raw;
}

export type VisualDocumentState = {
  readonly phase: 'loading' | 'ready' | 'failed';
  readonly document: VisualDocument;
};

export type VisualDocumentStore = {
  readonly getSnapshot: () => VisualDocumentState;
  readonly subscribe: (listener: () => void) => () => void;
  readonly refresh: () => Promise<void>;
  /** Writes `update` of the document the host holds now as its next revision. One change at a time; a change that changes nothing writes nothing. */
  readonly change: (update: (current: VisualDocument) => VisualDocument) => Promise<void>;
};

/** The stored document, read while something listens, and written one change at a time over what the host holds then. */
export function createVisualDocumentStore(client: VisualSettingsClient): VisualDocumentStore {
  const listeners = new Set<() => void>();
  let state: VisualDocumentState = { phase: 'loading', document: EMPTY_VISUAL_DOCUMENT };
  let held: string | undefined;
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
  const remember = (text: string): VisualDocument => {
    if (text !== held) {
      held = text;
      return documentOf(text);
    }

    return state.document;
  };

  const refresh = async (): Promise<void> => {
    const read = ++reads;
    try {
      const text = storedText(await client.snapshot(HOST_SCOPE));
      if (read === reads) {
        publish('ready', remember(text));
      }
    } catch {
      if (read === reads) {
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
    change: async (update) => {
      const write = writing.then(async () => {
        const text = storedText(await client.snapshot(HOST_SCOPE));
        const current = text === held ? state.document : documentOf(text);
        const next = update(current);
        if (next === current) {
          return;
        }

        if (next.rules.length > MAX_VISUAL_RULES) {
          throw new Error(`A person's rules are at most ${String(MAX_VISUAL_RULES)}.`);
        }

        const written = documentText(next, current.revision + 1);
        if (new TextEncoder().encode(written).byteLength > DOCUMENT_LIMIT) {
          throw new Error('The visual rules are too large.');
        }

        const result = await client.commit(HOST_SCOPE, { [VISUAL_SETTING]: written });
        if (!result.applied || result.uncertain) {
          throw new Error(
            result.message === '' ? 'The visual rules could not be saved.' : result.message,
          );
        }

        ++reads;
        publish('ready', remember(storedText(result.snapshot)));
      });
      writing = write.catch(() => undefined);
      return write;
    },
  };
}
