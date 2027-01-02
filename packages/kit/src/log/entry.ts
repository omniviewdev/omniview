// The entry the view keeps for a line of a feed. Made ONCE, at ingest (HLT-5), from what the feed says of the line, and nothing after this reads a line again but the places to color of a row that is drawn. An entry is immutable, so a row compares it by identity and a
// flush that appends lines renders no row it already drew (HLT-2).
import type { LineEntry, LogFeedLine } from './types';

/** The entry of a feed line, numbered `n` in its view; `sourceIndex` is the interned index of the line's source (undefined for a line that names none). */
export const makeLineEntry = (line: LogFeedLine, n: number, sourceIndex?: number): LineEntry => ({
  kind: 'line',
  n,
  seq: line.seq,
  source: line.source,
  timestamp: line.timestamp,
  atUs: line.atUs,
  text: line.text,
  level: line.level,
  spans: line.spans,
  sourceIndex,
  system: line.origin === 'system' ? true : undefined,
});
