// How names from outside the host are drawn, for the actions' dialogs and the host's question about them. It stands in the consent window's own graph, which takes
// no module from the rest of the shell (vite.consent.ts).

/** A selector after the rune that takes it, and a joiner between two emoji, are how one emoji is drawn: they are no code. */
export const EMOJI_PART = String.raw`(?<=\p{Extended_Pictographic})\uFE0F|(?<=[#*0-9])\uFE0F(?=\u20E3)|(?<=[\p{Extended_Pictographic}\p{Emoji_Modifier}]\uFE0F?)\u200D(?=\p{Extended_Pictographic})`;
const UNPRINTED = new RegExp(String.raw`(?!${EMOJI_PART})[\p{Cc}\p{Cf}]`, 'gu');

/** A name from outside the host as it is drawn: a control or bidi formatting character is its code, so that no name reorders or hides the words around it. */
export function drawnText(text: string): string {
  return text.replaceAll(UNPRINTED, (character) => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`);
}

/** The words of a key of code: an initialism stays one word in the plural too (`URLs`, `CIDRs`), and so does a word with a version in it (`IPv4`, `W3c`, `v1beta1`). */
const WORD = /IPv\d|[A-Z]{2,}s(?![a-z])|[A-Z]+\d+[a-z]*(?:\d+[a-z]*)*|[A-Z]+(?![a-z])|[A-Z]?[a-z]+(?:\d+[a-z]*)*|\d+[a-z]*/g;
/** A word that keeps its capitals. */
const INITIALISM = /^(?:IPv\d|[A-Z][A-Z0-9]+|[A-Z]{2,}s)$/;

/**
 * A key of an action's input or output as words (`gracePeriodSeconds`: "Grace period seconds"). A key that is not one word of code (`app.example/note`, a path, a sentence) is left as it is: nothing is guessed of it.
 */
export function worded(key: string): string {
  if (!/^[A-Za-z][A-Za-z0-9]*(?:[_-][A-Za-z0-9]+)*$/.test(key)) {
    return drawnText(key);
  }

  return (key.match(WORD) ?? [key]).map((word, at) => {
    if (INITIALISM.test(word)) {
      return word;
    }

    return at === 0 ? `${word.charAt(0).toUpperCase()}${word.slice(1).toLowerCase()}` : word.toLowerCase();
  }).join(' ');
}

/** The labels of keys that stand beside each other, in their order. Where two would read alike, each is said as it is written: a person has to tell them apart. */
export function wordedKeys(keys: readonly string[]): readonly string[] {
  const labels = keys.map(worded);
  const seen = new Map<string, number>();
  for (const label of labels) {
    seen.set(label, (seen.get(label) ?? 0) + 1);
  }

  return labels.map((label, at) => ((seen.get(label) ?? 0) > 1 ? drawnText(keys[at]) : label));
}
