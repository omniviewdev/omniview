// The guard of the less-text rule: a main surface carries names, values, numbers, times and labels of a few words, and no sentence. `proseOf` lists the visible text of a surface that is longer than that, and `expectNoProse` fails on any.
// A test of a surface calls it on the surface in every state it tests, so a sentence that finds its way back onto the page fails a test and not a review. The words that a surface moves off the page (the tip, the accessible name, the details
// popover, a confirm dialog) are not read: only what a person sees on the page is.
//
//   - a text node is read as the text of the element that holds it directly, so a sentence split into inline pieces is still one;
//   - a word is a run of letters: a number, a time, a name with a digit in it, a code in capitals (CST, API) and the names of a month or a day are not words, so `Dec 7, 20:02` is no words at all and `Dec 7, 20:02 · Back to live` is three;
//   - at most `MAX_WORDS` (4) words in one text node; a banner (`Notice`) may hold `MAX_NOTICE_WORDS` (8) in all, its commands not counted;
//   - not read: tips, dialogs and popovers (a guide, a confirm dialog), `[hidden]` and visually hidden text, scripts and styles, and what the caller names as data (`ignore`: a code editor, the table of an answer) or as a name (`exempt`).

/** The most words one visible text node may hold. */
export const MAX_WORDS = 4;

/** The most words one banner may hold in all, its commands not counted. */
export const MAX_NOTICE_WORDS = 8;

export type ProseOptions = {
  /** The most words of one text node. Default `MAX_WORDS`. */
  readonly max?: number;
  /** The most words of one banner. Default `MAX_NOTICE_WORDS`. */
  readonly noticeMax?: number;
  /** Selectors of what is data and not words of the page: a code editor, the rows of a table of results, a resource's own name. Nothing under them is read. A name may also be marked in the page with `data-ov-prose="data"`. */
  readonly ignore?: string | readonly string[];
  /** Text that is a name or a value of the person's, not a word of the page: it is not counted. Called with the text and the element that holds it. */
  readonly exempt?: (text: string, element: Element) => boolean;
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
};

const MONTHS = ['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'sept', 'oct', 'nov', 'dec', 'january', 'february', 'march', 'april', 'june', 'july', 'august', 'september', 'october', 'november', 'december'];
const DAYS = ['mon', 'tue', 'tues', 'wed', 'thu', 'thur', 'thurs', 'fri', 'sat', 'sun', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday'];
/** The words of a time that are not prose: the names of its parts, and `ago`. */
const TIME_WORDS: ReadonlySet<string> = new Set([...MONTHS, ...DAYS, 'am', 'pm', 'ago']);

/** The words of a text, as the rule counts them: runs of letters that are not a number, a time, a code in capitals or a part of a date. */
export function wordsOf(text: string): readonly string[] {
  return text
    .split(/\s+/u)
    .map((token) => token.replaceAll(/^[^\p{L}\p{N}]+|[^\p{L}\p{N}]+$/gu, ''))
    .filter((token) => /\p{L}/u.test(token) && !/\p{N}/u.test(token) && !/^\p{Lu}{2,}$/u.test(token) && !TIME_WORDS.has(token.toLowerCase()));
}

/** What a part of the page that is not read is: it is not drawn, or it is the words that were moved off the page. */
const NOT_READ = 'script, style, template, [hidden], [role="tooltip"], [role="dialog"], [role="alertdialog"], dialog, [popover], [data-ov-prose="data"]';

/** The class names that CSS modules give a visually hidden box: `hidden` in a part's own stylesheet, and the kit's shared one. */
const VISUALLY_HIDDEN = /(?:^|[_-])(?:hidden|visuallyHidden(?:-module)?_root)(?:[_-]|$)/u;

const normal = (text: string): string => text.replaceAll(/\s+/gu, ' ').trim();

/** Whether the element, or one of its ancestors up to `root`, is a part of the page that is not read. */
function unread(element: Element, root: Element, selector: string): boolean {
  for (let at: Element | null = element; at !== null; at = at.parentElement) {
    if ((selector !== '' && at.matches(selector)) || [...at.classList].some((name) => VISUALLY_HIDDEN.test(name))) {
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
  const { max = MAX_WORDS, noticeMax = MAX_NOTICE_WORDS, exempt } = options;
  const ignored = typeof options.ignore === 'string' ? [options.ignore] : (options.ignore ?? []);
  const skip = [NOT_READ, ...ignored].join(', ');
  const found: Prose[] = [];

  // A banner is counted whole, and what is inside it is not counted again.
  const notices = [...root.querySelectorAll('[data-ov-part="notice"]')].filter((notice) => !unread(notice, root, skip));
  for (const notice of notices) {
    const message = notice.querySelector('[data-ov-part="message"]');
    if (message === null) {
      continue;
    }

    const text = normal(textOf(message, notice, skip, exempt));
    const words = wordsOf(text).length;
    if (words > noticeMax) {
      found.push({ text, words, limit: noticeMax, element: notice });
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

    const words = wordsOf(text).length;
    if (words > max) {
      found.push({ text, words, limit: max, element });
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
function textOf(element: Element, root: Element, skip: string, exempt: ProseOptions['exempt']): string {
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

/** Fails when the surface says a sentence: names each text with its words and its limit. */
export function expectNoProse(root: Element, options: ProseOptions = {}): void {
  const prose = proseOf(root, options);
  if (prose.length > 0) {
    throw new Error(`A main surface carries no sentence, and this one does:\n${prose.map((entry) => `  ${String(entry.words)} words (at most ${String(entry.limit)}): "${entry.text}"`).join('\n')}`);
  }
}
