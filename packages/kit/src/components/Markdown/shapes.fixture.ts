/** Texts that a stranger could write to keep a page busy, each as long as asked: one kind of block, and two kinds that make each other dear. */
const repeat = (text: string, size: number) =>
  text.repeat(Math.ceil(size / text.length)).slice(0, size);
const lines = (before: string, piece: string, after: string, size: number, width = 80) =>
  repeat(`${before}${repeat(piece, width).replaceAll('\n', ' ')}${after}\n`, size);
const name = (at: number) => at.toString(36).padStart(3, 'x');
const names = (size: number, line: (name: string) => string) => {
  let text = '';
  for (let at = 0; text.length < size; at += 1) {
    text += line(name(at));
  }

  return text;
};

export type Shape = (piece: string, size: number) => string;

/** One kind of block, filled with a piece. */
export const SHAPES: Readonly<Record<string, Shape>> = {
  raw: repeat,
  heading: (piece, size) => lines('# ', piece, '', size),
  quote: (piece, size) => lines('> ', piece, '', size),
  list: (piece, size) => lines('- ', piece, '', size),
  'one item': (piece, size) => `- ${repeat(piece, size)}`,
  rows: (piece, size) => `|a|b|\n|-|-|\n${lines('|', piece, '|', size, 30)}`,
  paragraphs: (piece, size) => lines('', piece, '\n', size, 900),
  notes: (piece, size) => `[^a]\n\n${lines('[^a]: ', piece, '\n', size, 40)}`,
  tags: (piece, size) => lines('<p>', piece, '', size),
  fence: (piece, size) => `\`\`\`js\n${repeat(piece, size)}`,
  fences: (piece, size) => repeat(`\`\`\`js\n${repeat(piece, 40)}\n\`\`\`\n\n`, size),
  'code in a list': (piece, size) =>
    repeat(`- \`\`\`js\n  ${repeat(piece, 40).replaceAll('\n', ' ')}\n  \`\`\`\n`, size),
  'indented code in a list': (piece, size) => lines('-     ', piece, '', size, 8),
  'a list in a quote': (piece, size) => lines('> - ', piece, '', size, 30),
  'a table in a quote': (piece, size) =>
    `> |${'a|'.repeat(60)}\n> |${'-|'.repeat(60)}\n${lines('> ', piece, '', size, 8)}`,
};

/** Texts whose cost lies in how their parts are put together. */
export const PAIRS: Readonly<Record<string, (size: number) => string>> = {
  'names, and a table of them': (size) =>
    `${names(size / 2, (one) => `[${one}]: x\n`)}\n|a|\n|-|\n${names(size / 2, (one) => `[${one}]\n`)}`,
  'names, and a paragraph of them': (size) =>
    `${names(size / 2, (one) => `[${one}]: x\n`)}\n${names(size / 2, (one) => `[${one}]${one.endsWith('9') ? '\n\n' : ' '}`)}`,
  'names, and one line of them': (size) =>
    `${names(size / 2, (one) => `[${one}]: x\n`)}\n${names(Math.min(size / 2, 2400), (one) => `[${one}] `)}`,
  'names, and lists of them': (size) =>
    `${names(size / 2, (one) => `[${one}]: x\n`)}\n${names(size / 2, (one) => `- [${one}] [${one}a]\n`)}`,
  'notes, and a table of them': (size) =>
    `${names(size / 2, (one) => `[^${one}]: x\n\n`)}\n|a|\n|-|\n${names(size / 2, (one) => `[^${one}]\n`)}`,
  'long addresses, and paragraphs that name them': (size) => {
    const all = Array.from({ length: 14 }, (_, at) => name(at));
    const addresses = all.map(
      (one) => `[${one}]: https://a.test/${one.repeat(Math.min(2600, size / 100))}`,
    );
    return `${addresses.join('\n')}\n\n${repeat(`${all.map((one) => `[${one}]`).join('')}\n\n`, size / 2)}`;
  },
  'a wide table with short rows': (size) =>
    `|${'a|'.repeat(120)}\n|${'-|'.repeat(120)}\n${repeat('a\n', size)}`,
  'a heading of marks, and a row for each line': (size) =>
    repeat(`|${']a|'.repeat(120)}\n|${'-|'.repeat(120)}\n${']\n'.repeat(800)}\n`, size),
  'fewer marks in a heading, and as many rows': (size) =>
    repeat(`|${']|'.repeat(80)}\n|${'-|'.repeat(80)}\n${']\n'.repeat(800)}\n`, size),
  'bare addresses in capitals': (size) => repeat('WWW.a ', size),
  'a link around paragraphs': (size) => `<a href=https://b.c>x${repeat('<p>c', size)}`,
  'a link around paragraphs of an item': (size) =>
    `- <a href=https://b.c>x\n${repeat('  c\n\n', size)}`,
  'code of letters that are none to it': (size) =>
    repeat(`\`\`\`js\n${'1é'.repeat(200)}\n\`\`\`\n`, size),
  'letters of two directions': (size) => repeat('אa', size),
  'entities of two directions': (size) => repeat('&#1488;a', size),
  'paragraphs of two directions': (size) => repeat(`${'אa'.repeat(4000)}\n\n`, size),
  'code of two directions': (size) => `\`\`\`js\n${repeat('אa', size)}`,
  'words of two directions': (size) => repeat('אבג abc ', size),
  'tags of two directions': (size) => `<p>${repeat('&#1488;a', size)}`,
  'tags that show nothing': (size) => repeat('<i></i>\n\n', size),
  'letters and digits from right to left': (size) => repeat('א٠', size),
  'letters of the higher planes': (size) => repeat('𞤀中', size),
  'short words of two directions': (size) => `<p>${repeat('אa ', Math.min(size, 120_000))}</p>`,
  'a region of links and paragraphs': (size) =>
    `<div>\n\n<a href=//b.c>x\n\n${repeat(`${'<p>c'.repeat(2500)}\n\n`, size)}</div>`,
  'a language without an end': (size) => `~~~${repeat('𞤀中', size)}\na: 1\n~~~`,
  'a picture of many words': (size) => `<p><img alt="${repeat('א٠', Math.min(size, 120_000))}">`,
  'a picture of two fonts': (size) => `<p><img alt="${repeat('a中', Math.min(size, 120_000))}">`,
  'words with spaces that do not break': (size) =>
    `<p>${repeat('א٠\u00A0', Math.min(size, 60_000))}`,
  'coloured lines from right to left': (size) =>
    `\`\`\`js\n${repeat(`${'א٠'.repeat(2000)}\n`, Math.min(size, 60_000))}`,
  'lists of names': (size) =>
    `${names(size / 2, (one) => `[@${one}]: //b.c\n`)}\n${names(size / 2, (one) => `- [@${one}]\n`)}`,
  'quotes in quotes': (size) => repeat(`${'>'.repeat(16)}a\n\n`, size),
  'items in items': (size) => repeat(`${'- + '.repeat(8)}a\n\n`, size),
  'items deeper with each line of a quote': (size) =>
    repeat(
      `${Array.from({ length: 120 }, (_, at) => `>${' '.repeat(at * 2 + 1)}- a`).join('\n')}\n\n`,
      size,
    ),
  'items that fill a part': (size) =>
    repeat(`${'- a\n'.repeat(1020)}- ${'[a]'.repeat(490)}\n`, size),
  'code of single signs': (size) => repeat(`\`\`\`js\n${'1='.repeat(5000)}\n\`\`\`\n`, size),
  alerts: (size) => repeat('> [!TIP]\n> a\n\n', size),
  links: (size) => repeat('[a](//b.c) https://a.b ', size),
  'tables of tags': (size) => repeat('<table><td>', size),
};
