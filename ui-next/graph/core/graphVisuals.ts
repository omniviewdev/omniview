import type { GraphEdgeRole } from '@omniviewdev/kit';
import { NAME_FACT } from '@omniviewdev/runtime/api';
import {
  graphHintAttributes,
  graphLensChoices,
  offeredGraphLenses,
  typeVisualKey,
  type GraphLens,
  type ReadNeighbourhood,
  type VisualKey,
  type VisualReader,
  type VisualStyle,
} from '@omniviewdev/runtime/ui/v2';
import type { QueryProjection, StructureProjection } from './types';
import { isRecord } from '../../shell/core/values';

/** What the page draws the neighbourhood through now: rings or a flow, the lens of a flow (none: the types' own defaults), the person's frames and direction (none: the lens's), and whether the status of the resources is shown. */
export type GraphProjection = StructureProjection & { readonly status: boolean };
type Time = 'now' | 'fixed' | 'compare-live';
type Interest = { readonly stop: () => void; graph: VisualStyle['graph']; seen: number };

function isGrouping(value: unknown): value is GraphLens['groupBy'] {
  return (
    Array.isArray(value) &&
    value.every(
      (group: unknown) =>
        isRecord(group) &&
        (group.by === 'kind' ||
          group.by === 'plugin' ||
          group.by === 'connection' ||
          (group.by === 'scope' && typeof group.dimension === 'string') ||
          (group.by === 'fact' && typeof group.name === 'string') ||
          (group.by === 'relation' && typeof group.type === 'string')),
    )
  );
}

/** What a tab's memory held of one drawing: the choices, and the id of the preset that was chosen. */
export type SavedProjection = {
  readonly state: QueryProjection;
  readonly preset: string | undefined;
};

/** Keep only a preset id, never a copy of a pack or its rules. A centre's presets can be resolved only when its neighbourhood is known; the built-in ones are known at once. */
export function readProjection(value: unknown): SavedProjection {
  const held = isRecord(value) ? value : {};
  const preset = typeof held.lens === 'string' ? held.lens : undefined;
  const state: QueryProjection = {
    layout: held.layout === 'rings' ? 'rings' : 'flow',
    lens:
      preset === undefined ? undefined : graphLensChoices().find((choice) => choice.id === preset),
    groupBy: isGrouping(held.groupBy) ? held.groupBy : undefined,
    direction: held.direction === 'right' || held.direction === 'down' ? held.direction : undefined,
    ...(held.display === 'graph' || held.display === 'list' ? { display: held.display } : {}),
  };
  return { state, preset };
}

// The projection has at most 16 distinct names. Priority decides which fit, but a permutation of those that fit needs no new read.
const sameFacts = (a: readonly string[], b: readonly string[]): boolean =>
  a.length === b.length && a.every((name, index) => name === b[index] || b.includes(name));

/**
 * One tab's projection. Only a choice or a changed pack can request a read. Learning the types of an answer prepares the next read without starting one. `changed` says what moved: a `choice` of the person redraws and may ask for other facts, a turn of the `direction` redraws
 * the same lines the other way, and a changed pack (`visuals`) redraws without anything to remember.
 */
export function createGraphVisuals(
  source: VisualReader | undefined,
  initial: SavedProjection,
  changed: (cause: 'choice' | 'direction' | 'visuals') => void,
) {
  let { layout, lens, groupBy, direction } = initial.state;
  /** The id of the preset the person chose. It stays while the centre offers none by that id, and is the lens again when a read offers it. */
  let chosen = source === undefined ? lens?.id : initial.preset;
  let status = false;
  let active: GraphProjection = { layout, lens, groupBy, direction, status };
  let recordedStatus = false;
  let liveStatus: boolean | undefined;
  let time: Time = 'now';
  let choices = graphLensChoices();
  let menu:
    | { readonly from: readonly GraphLens[]; readonly options: readonly GraphLens[] }
    | undefined;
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
    // Rings use no lens, and the person's frames replace the lens's but not its boundaries.
    const fields =
      layout === 'rings'
        ? undefined
        : groupBy === undefined
          ? lens
          : { groupBy, ...(lens?.boundaries && { boundaries: lens.boundaries }) };
    // A projection may explicitly request recorded facts. The host can forbid them, and its live
    // preference alone never adds them to an earlier instant, even in a comparison ending now.
    recordedStatus = status && liveStatus !== false;
    const current = recordedStatus || preferred();
    // A flow says some recorded facts as chips of its own (restarts, readiness, age) and the time its status began, so it asks for them in the places that are left: rings draw none of them, and ask only for what a resource is called.
    const hostFacts = layout === 'flow';
    const factsOf = (statuses: boolean): readonly string[] =>
      hostFacts
        ? graphHintAttributes(fields, statuses, known, reader, true)
        : [...graphHintAttributes(fields, statuses, known, reader), NAME_FACT];
    const next = factsOf(current);
    const before =
      time === 'compare-live' && current !== recordedStatus ? factsOf(recordedStatus) : next;
    if (!sameFacts(next, attributes) || !sameFacts(before, earlier)) {
      requested = ask && (!sameFacts(next, sent) || !sameFacts(before, sentEarlier));
    }

    attributes = next;
    earlier = before;
  };

  /** The projection the page draws now: the same object until one of its parts changes. */
  const publish = (): void => {
    if (
      active.layout !== layout ||
      active.lens !== lens ||
      active.groupBy !== groupBy ||
      active.direction !== direction ||
      active.status !== status
    ) {
      active = { layout, lens, groupBy, direction, status };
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
    changed('visuals');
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

  // The facts the first read asks for are the saved choices' too: a tab that was left in Structure reads for its frames at once.
  project(false);

  return {
    /** The id of the preset the person chose, which the tab's memory keeps in place of the lens. */
    get preset() {
      return chosen;
    },
    /** What the centre offers, in the same list until something about it changes. */
    choicesFor: (roles: readonly GraphEdgeRole[] | undefined): readonly GraphLens[] => {
      const options = offeredGraphLenses(choices, roles, lens);
      if (
        menu?.from !== choices ||
        menu.options.length !== options.length ||
        menu.options.some((option, index) => option !== options[index])
      ) {
        menu = { from: choices, options };
      }

      return menu.options;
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
      // The preference is the host's, not a choice of the person's: redraw, and remember nothing.
      changed('visuals');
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
    /** Every call says the whole choice: the lens, the frames and the direction the page draws with are those of the last call. */
    choose: (
      next: GraphLens | undefined,
      showStatus: boolean,
      mode: StructureProjection['layout'] = next === undefined ? 'rings' : 'flow',
      frames?: GraphLens['groupBy'],
      turn?: GraphLens['direction'],
    ) => {
      const switched = layout !== mode;
      if (!switched && lens === next && groupBy === frames && status === showStatus) {
        // Turning the drawing changes no fact and no line: it redraws the same ones.
        if (direction !== turn) {
          direction = turn;
          publish();
          changed('direction');
        }

        return;
      }

      // Another lens is a choice again. Turning to rings or a flow, or showing the status, keeps the preset that waits for its centre: the page says the lens it draws with, which is none while the preset waits.
      if (next !== lens) {
        chosen = next !== undefined && choices.includes(next) ? next.id : undefined;
      }

      layout = mode;
      lens = next;
      groupBy = frames;
      direction = turn;
      status = showStatus;
      publish();
      if (switched) {
        follow();
      }

      project(true);
      changed('choice');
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
