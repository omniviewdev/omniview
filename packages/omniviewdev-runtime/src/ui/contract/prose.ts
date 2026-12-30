// The guard of the less-text rule: a main surface carries names, values, numbers, times and labels of a few words, and no sentence. `proseOf` lists the visible text of a surface that is longer than that, and `expectNoProse` fails on any.
// A test of a surface calls it on the surface in every state it tests, so a sentence that finds its way back onto the page fails a test and not a review. The words that a surface moves off the page (the accessible name, the details
// popover, a confirm dialog) are not read: only what a person sees on the page is.
//
//   - a text node is read as the text of the element that holds it directly, so a sentence split into inline pieces is still one;
//   - a word is a run of letters: a number, a time, a name with a digit in it, a code in capitals (CST, API) and the names of a month or a day are not words, so `Dec 7, 20:02` is no words at all and `Dec 7, 20:02 · Back to live` is three;
//   - at most `MAX_WORDS` (4) words in one text node; a banner (`Notice`) may hold `MAX_NOTICE_WORDS` (8) in all, its commands not counted;
//   - not read: dialogs and popovers (a guide, a confirm dialog), `[hidden]` and visually hidden text, scripts and styles, and what the caller names as data (`ignore`: a code editor, the table of an answer) or as a name (`exempt`, `names`).
//
// A tip is read when the caller asks (`tips`), because a tip is a name too: the first line of `[data-ov-tip]` (the attribute `tip()` sets) has at most `MAX_TIP_WORDS` (3) words, and it has no second line unless it is the shortcut that the trigger names
// (`data-ov-tip-shortcut`). The names of kinds, relationships and resources are values, not words: the caller lists them (`names`). A tip is read wherever it is, in a dialog too. `watchTips` reads every tip a surface sets while a test runs, so that no state of it escapes.

/** The most words one visible text node may hold. */
export const MAX_WORDS = 4;

/** The most words one banner may hold in all, its commands not counted. */
export const MAX_NOTICE_WORDS = 8;

/** The most words the first line of a tip may hold: a tip is a name. */
export const MAX_TIP_WORDS = 3;

export type ProseOptions = {
  /** The most words of one text node. Default `MAX_WORDS`. */
  readonly max?: number;
  /** The most words of one banner. Default `MAX_NOTICE_WORDS`. */
  readonly noticeMax?: number;
  /** Selectors of what is data and not words of the page: a code editor, the rows of a table of results, a resource's own name. Nothing under them is read. A name may also be marked in the page with `data-ov-prose="data"`. */
  readonly ignore?: string | readonly string[];
  /** Text that is a name or a value of the person's, not a word of the page: it is not counted. Called with the text and the element that holds it. */
  readonly exempt?: (text: string, element: Element) => boolean;
  /** Read the tips of the surface too (`[data-ov-tip]`): the first line of one has at most `MAX_TIP_WORDS` words and its second line, if it has one, is the shortcut it names. Default: not read. */
  readonly tips?: boolean;
  /** The names of kinds, relationships and resources that the surface shows: values, not words, so they are not counted, in a text or in a tip. A name may hold several words (`Runs on`). */
  readonly names?: readonly string[];
};

/** A text of the page that is longer than it may be. */
export type Prose = {
  readonly text: string;
  /** The words counted. */
  readonly words: number;
  /** The most it may hold. */
  readonly limit: number;
  /** The element that holds it: the one that holds the text directly, or the banner. */
  readonly element: Element;
  /** What was read: the visible text of an element, the first line of a tip, or a line of a tip after the first that is not its shortcut. */
  readonly kind: 'text' | 'tip' | 'tip-line';
};

const MONTHS = [
  'jan',
  'feb',
  'mar',
  'apr',
  'may',
  'jun',
  'jul',
  'aug',
  'sep',
  'sept',
  'oct',
  'nov',
  'dec',
  'january',
  'february',
  'march',
  'april',
  'june',
  'july',
  'august',
  'september',
  'october',
  'november',
  'december',
];
const DAYS = [
  'mon',
  'tue',
  'tues',
  'wed',
  'thu',
  'thur',
  'thurs',
  'fri',
  'sat',
  'sun',
  'monday',
  'tuesday',
  'wednesday',
  'thursday',
  'friday',
  'saturday',
  'sunday',
];
/** The words of a time that are not prose: the names of its parts, and `ago`. */
const TIME_WORDS: ReadonlySet<string> = new Set([...MONTHS, ...DAYS, 'am', 'pm', 'ago']);

/** The text without the names the caller lists: each is a value and not a word. A longer name is taken out first, and only whole words are. */
function withoutNames(text: string, names: readonly string[] | undefined): string {
  if (names === undefined || names.length === 0) {
    return text;
  }

  const listed = [...names]
    .sort((a, b) => b.length - a.length)
    .map((name) => name.replaceAll(/[.*+?^${}()|[\]\\]/gu, String.raw`\$&`));
  return text.replaceAll(
    new RegExp(String.raw`(?<![\p{L}\p{N}])(?:${listed.join('|')})(?![\p{L}\p{N}])`, 'gu'),
    ' ',
  );
}

/** The words of a text, as the rule counts them: runs of letters that are not a number, a time, a code in capitals, a part of a date or one of the `names` of the caller. */
export function wordsOf(text: string, names?: readonly string[]): readonly string[] {
  return withoutNames(text, names)
    .split(/\s+/u)
    .map((token) => token.replaceAll(/^[^\p{L}\p{N}]+|[^\p{L}\p{N}]+$/gu, ''))
    .filter(
      (token) =>
        /\p{L}/u.test(token) &&
        !/\p{N}/u.test(token) &&
        !/^\p{Lu}{2,}$/u.test(token) &&
        !TIME_WORDS.has(token.toLowerCase()),
    );
}

/** What a part of the page that is not read is: it is not drawn, or it is the words that were moved off the page. */
const NOT_READ =
  'script, style, template, [hidden], [role="tooltip"], [role="dialog"], [role="alertdialog"], dialog, [popover], [data-ov-prose="data"]';

/** What is not read for a tip: what is not drawn, and data. A tip in a dialog or a popover is read, since the rule is for every tip. */
const TIP_NOT_READ = 'script, style, template, [hidden], [data-ov-prose="data"]';

/** The class names that CSS modules give a visually hidden box: `hidden` in a part's own stylesheet, and the kit's shared one. */
const VISUALLY_HIDDEN = /(?:^|[_-])(?:hidden|visuallyHidden(?:-module)?_root)(?:[_-]|$)/u;

const normal = (text: string): string => text.replaceAll(/\s+/gu, ' ').trim();

/** Whether the element, or one of its ancestors up to `root`, is a part of the page that is not read. */
function unread(element: Element, root: Element, selector: string): boolean {
  for (let at: Element | null = element; at !== null; at = at.parentElement) {
    if (
      (selector !== '' && at.matches(selector)) ||
      [...at.classList].some((name) => VISUALLY_HIDDEN.test(name))
    ) {
      return true;
    }

    if (at === root) {
      return false;
    }
  }

  return false;
}

/**
 * The visible text of `root` that is longer than the rule allows: each text node's element's own text above `max` words, and each banner above `noticeMax` in all. Empty when the surface says nothing in sentences.
 */
export function proseOf(root: Element, options: ProseOptions = {}): readonly Prose[] {
  const { max = MAX_WORDS, noticeMax = MAX_NOTICE_WORDS, exempt, names } = options;
  const ignored = typeof options.ignore === 'string' ? [options.ignore] : (options.ignore ?? []);
  const skip = [NOT_READ, ...ignored].join(', ');
  const found: Prose[] = [];

  // A banner is counted whole, and what is inside it is not counted again.
  const notices = [...root.querySelectorAll('[data-ov-part="notice"]')].filter(
    (notice) => !unread(notice, root, skip),
  );
  for (const notice of notices) {
    const message = notice.querySelector('[data-ov-part="message"]');
    if (message === null) {
      continue;
    }

    const text = normal(textOf(message, notice, skip, exempt));
    const words = wordsOf(text, names).length;
    if (words > noticeMax) {
      found.push({ text, words, limit: noticeMax, element: notice, kind: 'text' });
    }
  }

  const walker = root.ownerDocument.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const seen = new Set<Element>();
  for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
    const element = node.parentElement;
    if (element === null || seen.has(element) || normal(node.textContent ?? '') === '') {
      continue;
    }

    seen.add(element);
    if (unread(element, root, skip) || notices.some((notice) => notice.contains(element))) {
      continue;
    }

    const text = normal(ownText(element));
    if (text === '' || exempt?.(text, element) === true) {
      continue;
    }

    const words = wordsOf(text, names).length;
    if (words > max) {
      found.push({ text, words, limit: max, element, kind: 'text' });
    }
  }

  if (options.tips === true) {
    const tipSkip = [TIP_NOT_READ, ...ignored].join(', ');
    for (const element of root.querySelectorAll('[data-ov-tip]')) {
      if (!unread(element, root, tipSkip)) {
        found.push(...tipProse(element, names));
      }
    }
  }

  return found;
}

/** The text an element holds directly, its own text nodes and not its children's. */
function ownText(element: Element): string {
  return [...element.childNodes]
    .filter((child) => child.nodeType === Node.TEXT_NODE)
    .map((child) => child.textContent ?? '')
    .join(' ');
}

/** All the text under `element` that is read: not what is skipped, and not a name the caller exempts. */
function textOf(
  element: Element,
  root: Element,
  skip: string,
  exempt: ProseOptions['exempt'],
): string {
  const parts: string[] = [];
  const walk = (at: Element): void => {
    if (unread(at, root, skip)) {
      return;
    }

    for (const child of at.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) {
        const text = normal(child.textContent ?? '');
        if (text !== '' && exempt?.(text, at) !== true) {
          parts.push(text);
        }
      } else if (child instanceof Element) {
        walk(child);
      }
    }
  };

  walk(element);
  return parts.join(' ');
}

/**
 * What is wrong with the tip of one element: its first line is longer than a name, or a line after it is not its shortcut. The tip is the attribute `data-ov-tip`; the shortcut is the one the element names in `data-ov-tip-shortcut`, which must be
 * the last line. Nothing for a tip that is a name.
 */
export function tipProse(element: Element, names?: readonly string[]): readonly Prose[] {
  const [first = '', ...rest] = (element.getAttribute('data-ov-tip') ?? '').split('\n');
  const found: Prose[] = [];
  const words = wordsOf(first, names).length;
  if (words > MAX_TIP_WORDS) {
    found.push({ text: normal(first), words, limit: MAX_TIP_WORDS, element, kind: 'tip' });
  }

  const lines = rest.map(normal).filter((line) => line !== '');
  const chord = normal(element.getAttribute('data-ov-tip-shortcut') ?? '');
  const last = lines.length - 1;
  for (const [index, line] of lines.entries()) {
    if (chord === '' || line !== chord || index !== last) {
      found.push({
        text: line,
        words: wordsOf(line, names).length,
        limit: 0,
        element,
        kind: 'tip-line',
      });
    }
  }

  return found;
}

/** A static text of a contribution that is longer than it may be. */
export type WordyLabel = {
  /** Where it is, from the contribution: `sidebar.nodes[0].label`. */
  readonly at: string;
  readonly text: string;
  /** The words counted. */
  readonly words: number;
  /** The most it may hold: none for a line of a tip after its first. */
  readonly limit: number;
};

/** The members of a contribution that hold a label or a title: a node's or a command's `label`, a page's or a pane's `title`, a column's `header`, the `section` of a palette's results. Each string of a `words` object (a scope's) is one too. */
const LABEL_MEMBERS: ReadonlySet<string> = new Set(['label', 'title', 'header', 'section']);

/**
 * The static labels, titles and tips of a contribution that are longer than the rule allows: a label or a title has at most `MAX_WORDS` words, a `tip` is one line of at most `MAX_TIP_WORDS`, and neither the plugin's own name nor one of `names` (a kind's)
 * is counted. Empty when each is short. A plugin's test calls it on what it exports: what is too long is shortened, or, when it is a name, listed in `names`. It throws for what is no contribution, so that a test of the wrong value does not pass.
 *
 * Only what stands in the data is read: no hook, component or getter of the bundle is run, so an empty answer says nothing about the texts that code makes. The pages drawn from those are tested with `expectNoProse`.
 */
export function wordyLabels(
  contribution: unknown,
  options: Pick<ProseOptions, 'names'> = {},
): readonly WordyLabel[] {
  const plugin = data(contribution, 'plugin');
  const pages = data(contribution, 'pages');
  if (
    typeof plugin !== 'object' ||
    plugin === null ||
    typeof pages !== 'object' ||
    pages === null
  ) {
    throw new Error('wordyLabels: expected a contribution, with plugin and pages');
  }

  const found: WordyLabel[] = [];
  const names = [...(options.names ?? [])];
  const name = data(plugin, 'name');
  if (typeof name === 'string' && name.trim() !== '') {
    names.push(name.trim());
  }

  const say = (at: string, line: string, limit: number): void => {
    const text = normal(line);
    const words = wordsOf(text, names).length;
    if (words > limit) {
      found.push({ at, text, words, limit });
    }
  };

  // What is being read now, so that a tree that holds itself ends. One part in two places is read at both.
  const above = new Set<object>();
  const walk = (value: unknown, at: string, scopeWords: boolean): void => {
    if (typeof value !== 'object' || value === null || above.has(value) || !isData(value)) {
      return;
    }

    above.add(value);
    for (const key of Object.getOwnPropertyNames(value)) {
      const member = data(value, key);
      const where = Array.isArray(value)
        ? `${at}[${key}]`
        : /^[A-Za-z_$][\w$]*$/u.test(key)
          ? `${at}${at === '' ? '' : '.'}${key}`
          : `${at}[${JSON.stringify(key)}]`;
      if (typeof member !== 'string') {
        walk(member, where, key === 'words');
      } else if (key === 'tip') {
        const [first = '', ...rest] = member.split('\n');
        say(where, first, MAX_TIP_WORDS);
        for (const line of rest.map(normal).filter((line) => line !== '')) {
          found.push({ at: where, text: line, words: wordsOf(line, names).length, limit: 0 });
        }
      } else if (scopeWords || LABEL_MEMBERS.has(key)) {
        say(where, member, MAX_WORDS);
      }
    }

    above.delete(value);
  };

  walk(contribution, '', false);
  return found;
}

/** A member that an object holds as data: `undefined` for an accessor, which is not run, and for what is no object. */
function data(of: unknown, key: string): unknown {
  return typeof of === 'object' && of !== null
    ? (Object.getOwnPropertyDescriptor(of, key)?.value as unknown)
    : undefined;
}

/** Whether a value is a list or a plain object of data, of this realm or another: not an element or a component that React made, and not an instance of a class. */
function isData(value: object): boolean {
  if (Array.isArray(value)) {
    return true;
  }

  const above: object | null = Object.getPrototypeOf(value) as object | null;
  return (
    (above === null || Object.getPrototypeOf(above) === null) && !Object.hasOwn(value, '$$typeof')
  );
}

/** What one entry says, for the message of a failure. */
function described(entry: Prose): string {
  switch (entry.kind) {
    case 'text':
      return `${String(entry.words)} words (at most ${String(entry.limit)}): "${entry.text}"`;
    case 'tip':
      return `a tip of ${String(entry.words)} words (at most ${String(entry.limit)}): "${entry.text}"`;
    case 'tip-line':
      return `a tip with a second line that is not its shortcut: "${entry.text}"`;
  }
}

/** Fails when the surface says a sentence, or, with `tips`, a tip that is not a name: names each text with its words and its limit. */
export function expectNoProse(root: Element, options: ProseOptions = {}): void {
  const prose = proseOf(root, options);
  if (prose.length > 0) {
    throw new Error(
      `A main surface carries no sentence, and this one does:\n${prose.map((entry) => `  ${described(entry)}`).join('\n')}`,
    );
  }
}

/** A reading of every tip a surface sets while it is watched. */
export type TipWatch = {
  /** Stops watching and returns what was wrong with the tips that were set: empty when each was a name. */
  readonly stop: () => readonly Prose[];
};

/**
 * Reads every tip that is set under `root` from now on, in whatever state the surface passes through (a tip that a later render replaces is read too), and not only the ones that stand when a test looks. `within` limits it to what is inside an
 * element that matches (the page, and not the window around it); `ignore` and `names` are those of `proseOf`.
 */
export function watchTips(
  root: Element,
  options: Pick<ProseOptions, 'ignore' | 'names'> & { readonly within?: string } = {},
): TipWatch {
  const ignored = typeof options.ignore === 'string' ? [options.ignore] : (options.ignore ?? []);
  const skip = [TIP_NOT_READ, ...ignored].join(', ');
  const seen = new Map<string, Prose>();
  const read = (element: Element): void => {
    if (
      !element.hasAttribute('data-ov-tip') ||
      (options.within !== undefined && element.closest(options.within) === null) ||
      unread(element, element.ownerDocument.documentElement, skip)
    ) {
      return;
    }

    for (const entry of tipProse(element, options.names)) {
      seen.set(`${entry.kind}:${entry.text}`, entry);
    }
  };

  const walk = (node: Node): void => {
    if (node instanceof Element) {
      read(node);
      for (const element of node.querySelectorAll('[data-ov-tip]')) {
        read(element);
      }
    }
  };

  const take = (records: readonly MutationRecord[]): void => {
    for (const record of records) {
      if (record.type === 'attributes') {
        read(record.target as Element);
      } else {
        for (const added of record.addedNodes) {
          walk(added);
        }
      }
    }
  };

  // What stands when the watch begins was set before it, and is read first.
  walk(root);
  const observer = new MutationObserver(take);
  observer.observe(root, {
    subtree: true,
    childList: true,
    attributes: true,
    attributeFilter: ['data-ov-tip', 'data-ov-tip-shortcut'],
  });
  return {
    stop: () => {
      take(observer.takeRecords());
      observer.disconnect();
      return [...seen.values()];
    },
  };
}
