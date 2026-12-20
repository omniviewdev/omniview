import { graphHintAttributes, graphLensChoices, typeVisualKey, type GraphLens, type ReadNeighbourhood, type VisualKey, type VisualReader, type VisualStyle } from '@omniviewdev/runtime/ui/v2';

type Layout = 'rings' | 'flow';
type Interest = { readonly stop: () => void; graph: VisualStyle['graph']; seen: number };

const sameFacts = (a: readonly string[], b: readonly string[]): boolean => a.length === b.length && a.every((name, index) => name === b[index]);

/** One tab's projection. Only a choice or a changed pack can request a read. Learning the types of an answer prepares the next read without starting one. */
export function createGraphVisuals(source: VisualReader | undefined, changed: () => void) {
  let layout: Layout = 'rings';
  let lens: GraphLens | undefined;
  let status = false;
  let choices = graphLensChoices();
  let known: ReadNeighbourhood | undefined;
  let attributes: readonly string[] = [];
  let sent = attributes;
  let requested = false;
  let replacing = false;
  let attached = false;
  let centre: VisualKey | undefined;
  let revision = 0;
  const interests = new Map<VisualKey, Interest>();

  const project = (ask: boolean): void => {
    const next = graphHintAttributes(lens, status, known, layout === 'flow' ? source : undefined);
    if (!sameFacts(next, attributes)) {
      attributes = next;
      requested = ask && !sameFacts(next, sent);
    }
  };

  const refresh = (ask: boolean): void => {
    const next = graphLensChoices(known, source);
    // A chosen preset follows a reload by id. An inline lens belongs to the caller, even if it started from a preset.
    const selected = lens;
    if (selected !== undefined && choices.includes(selected)) {
      lens = next.find((choice) => choice.id === selected.id);
    }

    choices = next;
    project(ask);
  };

  const updated = (key: VisualKey): void => {
    const held = interests.get(key);
    if (!source || !held || held.graph === source.get(key)?.graph) {
      return;
    }

    // The store has applied the entire frame before telling each key. Reproject once, not once per affected type.
    for (const [id, interest] of interests) {
      interest.graph = source.get(id)?.graph;
    }

    refresh(true);
    changed();
  };

  /** A facts-only update keeps the same interests, choices and projection. */
  const follow = (): boolean => {
    if (!source || !attached) {
      return false;
    }

    // Rings only need the centre's presets. A stub or an unresolved reference contributes no hint, even at the centre.
    revision += 1;
    let first: VisualKey | undefined;
    let different = false;
    if (known) {
      for (const node of known.nodes) {
        const address = node.resource.reference?.address;
        if (!node.stub && !node.unresolved && address) {
          const key = typeVisualKey(address.provider, address.type);
          if (node === known.nodes[0]) {
            first = key;
          }

          const held = interests.get(key);
          if (held) {
            held.seen = revision;
          } else {
            const stop = source.subscribe(key, () => {
              updated(key); 
            });
            interests.set(key, { stop, graph: source.get(key)?.graph, seen: revision });
            different = true;
          }
        }

        if (layout === 'rings') {
          break;
        }
      }
    }

    for (const [key, interest] of interests) {
      if (interest.seen !== revision) {
        interest.stop();
        interests.delete(key);
        different = true;
      }
    }

    different ||= centre !== first;
    centre = first;
    return different;
  };

  return {
    get layout() {
      return layout; 
    },
    get lens() {
      return lens; 
    },
    get choices() {
      return choices; 
    },
    get attributes() {
      return attributes; 
    },
    get requested() {
      return requested; 
    },
    started: () => {
      sent = attributes;
      replacing = requested;
      requested = false;
    },
    choose: (next: GraphLens | undefined, showStatus: boolean, mode: Layout = next === undefined ? 'rings' : 'flow') => {
      const selected = mode === 'flow' ? next : undefined;
      if (layout === mode && lens === selected && status === showStatus) {
        return;
      }

      const switched = layout !== mode;
      layout = mode;
      lens = selected;
      status = showStatus;
      if (switched) {
        follow();
      }

      project(true);
      changed();
    },
    receive: (read: ReadNeighbourhood | undefined) => {
      if (!source || known === read) {
        return;
      }

      known = read;
      if (follow() || read === undefined) {
        refresh(false);
      }
    },
    attach: () => {
      attached = true;
      if (known) {
        follow();
        refresh(true);
      }
    },
    detach: (interrupted: boolean) => {
      // Fixed instants have no live signal to finish a projection interrupted by hiding the tab.
      requested ||= interrupted && replacing;
      attached = false;
      for (const interest of interests.values()) {
        interest.stop();
      }

      interests.clear();
    },
  };
}
