import { graphHintAttributes, graphLensChoices, typeVisualKey, type GraphLens, type ReadNeighbourhood, type VisualKey, type VisualReader, type VisualStyle } from '@omniviewdev/runtime/ui/v2';

type Layout = 'rings' | 'flow';

/** What the page draws the neighbourhood through now: rings or a flow, the lens of a flow (none: the types' own defaults) and whether the status of the resources is shown. */
export type GraphProjection = { readonly layout: 'rings' | 'flow'; readonly lens: GraphLens | undefined; readonly status: boolean };
type Time = 'now' | 'fixed' | 'compare-live';
type Interest = { readonly stop: () => void; graph: VisualStyle['graph']; seen: number };

const sameFacts = (a: readonly string[], b: readonly string[]): boolean => a.length === b.length && a.every((name, index) => name === b[index]);

/** One tab's projection. Only a choice or a changed pack can request a read. Learning the types of an answer prepares the next read without starting one. */
export function createGraphVisuals(source: VisualReader | undefined, changed: () => void) {
  let layout: Layout = 'rings';
  let lens: GraphLens | undefined;
  /** The id of the preset the person chose. It stays while the centre offers none by that id, and is the lens again when a read offers it. */
  let chosen: string | undefined;
  let status = false;
  let active: GraphProjection = { layout, lens, status };
  let recordedStatus = false;
  let liveStatus: boolean | undefined;
  let time: Time = 'now';
  let choices = graphLensChoices();
  let known: ReadNeighbourhood | undefined;
  let attributes: readonly string[] = [];
  let sent = attributes;
  let earlier = attributes;
  let sentEarlier = earlier;
  let requested = false;
  let replacing = false;
  let attached = false;
  let centre: VisualKey | undefined;
  let revision = 0;
  const interests = new Map<VisualKey, Interest>();

  /** The host's preference reads the status of the system as it is now, and only a flow draws it: rings would follow facts at a cost and show nothing of them. */
  const preferred = (): boolean => liveStatus === true && layout === 'flow' && time !== 'fixed';

  const project = (ask: boolean): void => {
    const reader = layout === 'flow' ? source : undefined;
    // A projection may explicitly request recorded facts. The host can forbid them, and its live
    // preference alone never adds them to an earlier instant, even in a comparison ending now.
    recordedStatus = status && liveStatus !== false;
    const current = recordedStatus || preferred();
    const next = graphHintAttributes(lens, current, known, reader);
    const before = time === 'compare-live' && current !== recordedStatus ? graphHintAttributes(lens, recordedStatus, known, reader) : next;
    if (!sameFacts(next, attributes) || !sameFacts(before, earlier)) {
      attributes = next;
      earlier = before;
      requested = ask && (!sameFacts(next, sent) || !sameFacts(before, sentEarlier));
    }
  };

  /** The projection the page draws now: the same object until one of its parts changes. */
  const publish = (): void => {
    if (active.layout !== layout || active.lens !== lens || active.status !== status) {
      active = { layout, lens, status };
    }
  };

  const refresh = (ask: boolean): void => {
    const next = graphLensChoices(known, source);
    // A chosen preset follows a reload and another centre by id, and waits while the centre offers none by that id. An inline lens belongs to the caller, even if it started from a preset.
    if (chosen !== undefined) {
      lens = next.find((choice) => choice.id === chosen);
    }

    choices = next;
    publish();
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
    get earlierAttributes() {
      return earlier;
    },
    /** An explicit projection can already have requested the current facts before the host preference binds. */
    get currentStatus() {
      return liveStatus === undefined ? time !== 'fixed' && status : preferred();
    },
    get recordedStatus() {
      return recordedStatus;
    },
    get liveStatus() {
      return preferred();
    },
    setLiveStatus: (enabled: boolean) => {
      if (liveStatus === enabled) {
        return;
      }

      const was = liveStatus;
      liveStatus = enabled;
      if (!status && (layout !== 'flow' || time === 'fixed' || (was === undefined && !enabled))) {
        return;
      }

      project(true);
      changed();
    },
    // The route already starts a read when the time changes.
    setTime: (next: Time) => {
      if (time !== next) {
        time = next;
        project(false);
      }
    },
    get requested() {
      return requested; 
    },
    get active() {
      return active;
    },
    started: () => {
      sent = attributes;
      sentEarlier = earlier;
      replacing = requested;
      requested = false;
    },
    choose: (next: GraphLens | undefined, showStatus: boolean, mode: Layout = next === undefined ? 'rings' : 'flow') => {
      const selected = mode === 'flow' ? next : undefined;
      if (layout === mode && lens === selected && status === showStatus) {
        return;
      }

      const switched = layout !== mode;
      // Another lens or layout is a choice again; showing the status keeps the preset that waits for its centre.
      if (switched || selected !== lens) {
        chosen = selected !== undefined && choices.includes(selected) ? selected.id : undefined;
      }

      layout = mode;
      lens = selected;
      status = showStatus;
      publish();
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
      // What the types of an answer hint is asked for once, at a fixed instant too. Forgetting the answer asks for nothing.
      if (follow() || read === undefined) {
        refresh(read !== undefined);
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
