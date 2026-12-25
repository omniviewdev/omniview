/** A name from outside the host as it is drawn: a control or bidi formatting character is its code, so that no name reorders or hides the words around it. */
export function drawnText(text: string): string {
  return text.replaceAll(/[\p{Cc}\p{Cf}]/gu, (character) => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`);
}

/**
 * A key of an action's input or output as words (`gracePeriodSeconds`: "Grace period seconds"). A key that is not one word of code (`app.example/note`, a path, a sentence) is left as it is: nothing is guessed of it.
 */
export function worded(key: string): string {
  if (!/^[A-Za-z][A-Za-z0-9]*(?:[_-][A-Za-z0-9]+)*$/.test(key)) {
    return drawnText(key);
  }

  const words = key.replaceAll(/[_-]+/g, ' ').replaceAll(/([a-z0-9])([A-Z])/g, '$1 $2').replaceAll(/([A-Z]+)([A-Z][a-z])/g, '$1 $2').split(' ');
  // An initialism keeps its capitals.
  return words.map((word, at) => {
    if (/^[A-Z][A-Z0-9]+$/.test(word)) {
      return word;
    }

    return at === 0 ? `${word.charAt(0).toUpperCase()}${word.slice(1).toLowerCase()}` : word.toLowerCase();
  }).join(' ');
}
