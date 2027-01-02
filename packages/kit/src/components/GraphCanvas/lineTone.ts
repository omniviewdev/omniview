import type { GraphSceneEdge } from './engine';
import type { CanvasEdge, GraphLegendEntry } from './types';

type Toned = Pick<CanvasEdge, 'tone' | 'meaning'>;
type Tone = { readonly tone: NonNullable<CanvasEdge['tone']>; readonly meaning: string };

/** The tone of a line with what it means, or nothing: a tone that nothing says the meaning of is not drawn. */
export function lineTone({ tone, meaning }: Toned): Tone | undefined {
  return tone === undefined || meaning === undefined || meaning.trim() === ''
    ? undefined
    : { tone, meaning };
}

/** What tells the ink of a line from another: its tone with the meaning, or nothing for a plain line. */
export function inkOf(line: Toned): string | undefined {
  if (line.tone === undefined) {
    return undefined;
  }

  const held = lineTone(line);
  return held === undefined ? undefined : `${held.tone} ${held.meaning}`;
}

export const sameTone = (a: Toned, b: Toned): boolean =>
  a.tone === b.tone && a.meaning === b.meaning;

/** The status that a line is drawn with: a failure of a connection that is there and is sure. */
export function failingRole({
  status,
  weak,
  state,
}: Pick<GraphSceneEdge, 'status' | 'weak' | 'state'>): 'error' | 'attention' | undefined {
  const role = status?.role;
  return (role === 'error' || role === 'attention') && !weak && state === 'present'
    ? role
    : undefined;
}

/**
 * What a canvas says of the tones that its lines have now: each tone and meaning once, in the order of the lines. A line in the ink of a comparison mark or of a failure does not show its tone. One that is selected still counts, so that the list does not change under the
 * person who chooses it.
 */
export function lineEntries(edges: readonly GraphSceneEdge[]): readonly GraphLegendEntry[] {
  const entries = new Map<string, GraphLegendEntry>();
  for (const edge of edges) {
    const isInked = edge.mark !== undefined || (!edge.dimmed && failingRole(edge) !== undefined);
    const held = isInked ? undefined : lineTone(edge);
    if (held !== undefined) {
      const { tone, meaning } = held;
      entries.set(`${tone} ${meaning}`, {
        kind: 'edge',
        state: 'present',
        directed: false,
        tone,
        label: meaning,
      });
    }
  }

  return [...entries.values()];
}
