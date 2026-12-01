import { createContext } from 'react';
import { LogSources, type SourceTag } from '../../log/sources';
import type { LogFeedDimension, LogFeedSource } from '../../log/types';

/**
 * The tags the log view that holds the strip gives its sources: the hue and the words each has in the Source column, from the view's own registry, so that a chip and a row of one source always agree. `LogView` provides
 * it to the strip in its `sources` slot; a strip outside a view has none and reads its own (`tagsOf`).
 */
export const SourceTagsContext = createContext<ReadonlyMap<string, SourceTag> | undefined>(undefined);

/**
 * The tags a view would give a listing: the registry of the kit's log view run over it, with every source that is not merely available heard of, in the order the listing gives them. A pure function of the listing: a strip
 * outside a view has no lines to hear a source from, so a source that is selected has its hue now.
 */
export function tagsOf(sources: readonly LogFeedSource[], dimensions: readonly LogFeedDimension[] | undefined): ReadonlyMap<string, SourceTag> {
  const registry = new LogSources();
  registry.learn(sources, dimensions);
  for (const source of sources) {
    if (source.state !== 'available') {
      registry.note(source.id);
    }
  }

  return registry.tags();
}
