// What a person sees of a name that is cut: the words that are drawn, inside the box they stand in, and their color. The text of the document holds the whole name however little of it is drawn.

/**
 * Runs in the page. For each element that `selector` finds: `words`, what is drawn of the name in it, `whole`, the name, `cut`, whether that is less, `color`, that of the drawn words, and `font`.
 */
export const DRAWN = (selector) => {
  const ruler = document.createElement('canvas').getContext('2d');
  const fontOf = (style) => `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
  // As many letters, from the start or from the end, as the room holds.
  const fits = (words, room, style) => {
    ruler.font = fontOf(style);
    let kept = Array.from(words);
    while (kept.length > 0 && ruler.measureText(kept.join('')).width > room + 0.5)
      kept = kept.slice(0, -1);
    return kept.join('');
  };
  return [...document.querySelectorAll(selector)].map((element) => {
    const name =
      element.closest('[data-ov-shape="split"], [data-ov-shape="plain"]') ??
      element.querySelector('[data-ov-shape="split"], [data-ov-shape="plain"]') ??
      element;
    const whole = name.querySelector('[data-ov-whole]')?.textContent ?? name.textContent;
    const pseudo = getComputedStyle(name, '::before');
    if (name.hasAttribute('data-ov-cut') && name.hasAttribute('data-ov-fit'))
      return {
        whole,
        cut: true,
        fit: name.getAttribute('data-ov-fit'),
        words: fits(name.getAttribute('data-ov-fit'), name.clientWidth, pseudo),
        color: pseudo.color,
        font: fontOf(pseudo),
      };
    let text = name.querySelector('[data-ov-whole]') ?? name;
    while (text.firstElementChild !== null) text = text.firstElementChild;
    const style = getComputedStyle(text);
    const cut = name.scrollWidth > name.clientWidth;
    ruler.font = fontOf(style);
    const room = name.clientWidth - ruler.measureText('…').width;
    return {
      whole,
      cut,
      words: cut ? `${fits(whole, room, style)}…` : whole,
      color: style.color,
      font: fontOf(style),
    };
  });
};

/** What is wrong with names that should all be drawn in one color and one type, each with the end that tells it apart: `ends` is that end for each name, or '' where it has none. */
export function drawnFaults(names, ends) {
  const faults = [];
  if (names.length !== ends.length)
    return [`${names.length} names are drawn, wanted ${ends.length}`];
  names.forEach((name, at) => {
    if (name.fit !== undefined && name.fit !== name.words)
      faults.push(`"${name.fit}" is drawn past its box, which shows "${name.words}"`);
    if (!name.words.endsWith(ends[at]))
      faults.push(`the end "${ends[at]}" of "${name.whole}" is cut away: "${name.words}" is drawn`);
    if (name.color !== names[0].color)
      faults.push(
        `"${name.words}" is drawn in ${name.color}, "${names[0].words}" beside it in ${names[0].color}`,
      );
    if (name.font !== names[0].font)
      faults.push(
        `"${name.words}" is drawn in ${name.font}, "${names[0].words}" beside it in ${names[0].font}`,
      );
  });
  return faults;
}
