// A line that its producer hands over as it was written, read into what a view draws: for a feed that no engine stands behind (`createPushLogFeed`). The lines of a log session come read.
import { detectLevel } from './detectLevel';
import { SpanWriter, writerColor } from './spans';
import type { LogFeedLine } from './types';

const ESC = '\u001B';
/** An escape sequence: a control (`ESC [ … m` is a color), a command to the terminal (`ESC ] …`, up to its end), or a short one. One that is cut off goes as far as it goes. */
const SEQUENCE = new RegExp(
  `${ESC}(?:\\[([0-?]*)[ -/]*([@-~]?)|\\][^\u0007${ESC}]*(?:\u0007|${ESC}\\\\)?|[ -/]*(?:[0-Z^-~]|$))?`,
  'g',
);

/** What a writer of a line has chosen so far. */
type Chosen = { bold: boolean; color: number | undefined };

/** What the parameters of a color sequence choose. What the view does not draw (a background, an italic, a color past the sixteen) chooses nothing. */
function choose(chosen: Chosen, parameters: string): void {
  const codes = parameters.split(';').map(Number);
  for (let at = 0; at < codes.length; at += 1) {
    const code = codes[at] ?? 0;
    if (code === 0) {
      chosen.bold = false;
      chosen.color = undefined;
    } else if (code === 1 || code === 22) {
      chosen.bold = code === 1;
    } else if (code >= 30 && code <= 37) {
      chosen.color = code - 30;
    } else if (code >= 90 && code <= 97) {
      chosen.color = code - 90 + 8;
    } else if (code === 39) {
      chosen.color = undefined;
    } else if (code === 38 || code === 48) {
      const index = codes[at + 2] ?? 16;
      if (code === 38) {
        chosen.color = codes[at + 1] === 5 && index < 16 ? index : undefined;
      }

      at += codes[at + 1] === 2 ? 4 : 2;
    }
  }
}

/** The line without its escapes, with the colors that they chose as its places and the level that its text says, unless it has its own. */
export function readPlainLine(line: LogFeedLine): LogFeedLine {
  if (!line.text.includes(ESC)) {
    const level = line.marker === true ? undefined : (line.level ?? detectLevel(line.text));
    return level === line.level ? line : { ...line, level };
  }

  const spans = new SpanWriter();
  const chosen: Chosen = { bold: false, color: undefined };
  let text = '';
  let from = 0;
  const take = (to: number): void => {
    spans.add(to - from, writerColor(chosen.bold, chosen.color));
    text += line.text.slice(from, to);
  };

  for (const match of line.text.matchAll(SEQUENCE)) {
    take(match.index);
    from = match.index + match[0].length;
    if (match[2] === 'm') {
      choose(chosen, match[1] ?? '');
    }
  }

  take(line.text.length);
  return { ...line, text, spans: spans.end(), level: line.level ?? detectLevel(text) };
}
