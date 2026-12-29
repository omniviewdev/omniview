import { isPlacementOf } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ExtensionCatalogue, LiveSlot } from './extensionAuthority';
import { pluginOf } from './extensionDeclarations';
import {
  couldNotRead,
  DOES_NOT_APPLY,
  NOT_KNOWN_YET,
  PLACEMENT_WORD,
  waitingToHear,
} from '../../../shell/plugins-page/extensionWords';

// What the slot overlay says of a place (EX5b): which point it is (`<owner>/<point>`), what kind of place, and who fills it, in the names of the plugins, or that nobody does. Pure: the layer reads the authority and gives this the facts.

/** How many contributors a label names before it counts the rest: the legend has little room for a place that many fill, and the Extensions page has the whole. */
const NAMED = 3;

export type SlotLabel = {
  /** The qualified point, which is what a plugin's author looks for in the manifest. */
  readonly point: string;
  /** What the point is: its placement, and its own label when a running plugin declares it. */
  readonly what: string;
  /** Who fills it: the contributors' names with the offers' labels, `empty` when nobody does, and the sentence for a place that names a point no running plugin declares. */
  readonly fill: string;
  readonly state: 'filled' | 'empty' | 'undeclared';
};

/** What the layer knows when it labels a place: what the live pages place now, every point and who could fill it, and how a plugin and a connection are called. */
export type SlotFacts = {
  readonly live: ReadonlyMap<string, LiveSlot>;
  readonly catalogue: ExtensionCatalogue;
  readonly name: (plugin: string) => string;
  readonly connection: (plugin: string, connection: string) => string;
};

const NOT_DECLARED = (point: string): SlotLabel => ({
  point,
  what: 'Not declared',
  fill: 'No running plugin declares this point.',
  state: 'undeclared',
});

function said(point: string, what: string, names: readonly string[]): SlotLabel {
  if (names.length === 0) {
    return { point, what, fill: 'empty', state: 'empty' };
  }

  const shown = names.slice(0, NAMED);
  const more = names.length - shown.length;
  return {
    point,
    what,
    fill: more > 0 ? `${shown.join(', ')} +${String(more)}` : shown.join(', '),
    state: 'filled',
  };
}

/**
 * The label of a point. A place a live page placed is said by that placement: what it shows now, conditions applied. A declared point nobody placed (the menu of a row is placed when it opens) is said by who could fill it: the extensions active at it, with the condition of one
 * that has one. A point no running plugin declares is said so.
 */
export function labelOf(
  point: string,
  { live, catalogue, name, connection }: SlotFacts,
): SlotLabel {
  const slot = live.get(point);
  if (slot !== undefined) {
    const label = said(
      point,
      `${PLACEMENT_WORD[slot.placement]} · ${slot.label}`,
      slot.filledBy.map((filler) => `${filler.contributor} › ${filler.label}`),
    );
    const { unfilled } = slot;
    if (unfilled === undefined) {
      return label;
    }

    if (unfilled === 'away' || unfilled === 'unknown') {
      return { ...label, fill: unfilled === 'away' ? DOES_NOT_APPLY : NOT_KNOWN_YET };
    }

    const failed = unfilled.startsWith('!');
    const named = connection(
      ...(JSON.parse(failed ? unfilled.slice(1) : unfilled) as [string, string]),
    );
    return { ...label, fill: failed ? couldNotRead(named) : waitingToHear(named) };
  }

  const declared = catalogue.points.find((candidate) => candidate.point === point);
  if (declared === undefined) {
    return NOT_DECLARED(point);
  }

  const active = declared.entries.filter((entry) => entry.state === 'active');
  return said(
    point,
    `${PLACEMENT_WORD[declared.placement]} · ${declared.label}`,
    active.map(
      (entry) =>
        `${name(pluginOf(entry.offer))} › ${entry.label}${entry.when === undefined ? '' : ` (when ${entry.when})`}`,
    ),
  );
}

/**
 * The labels of what a page marked. A qualified point (`owner/point`) is one place. A bare plugin ID is a menu whose point the page chooses when the menu opens (a row's, a custom page's, a terminal's): the places are the menu points that plugin declares, which is all the
 * window can say of it before it opens.
 */
export function labelsOf(token: string, facts: SlotFacts): readonly SlotLabel[] {
  if (token.includes('/')) {
    return [labelOf(token, facts)];
  }

  const menus = facts.catalogue.points.filter(
    (point) => point.owner === token && isPlacementOf('menu', point.placement),
  );
  return menus.length === 0
    ? [
        {
          point: token,
          what: 'Menu',
          fill: `${facts.name(token)} declares no context-menu point.`,
          state: 'undeclared',
        },
      ]
    : menus.map((menu) => labelOf(menu.point, facts));
}
