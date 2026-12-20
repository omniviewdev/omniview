import type { GraphChip } from '@omniviewdev/kit';
import { fact } from './hints';
import type { ReadNode } from './read';
import type { SceneWords } from './scene';

// The host says four facts by name, in the caller's words: how often a part restarted, how many replicas are ready of how many are wanted, and how long ago a resource was created.
// A plugin may declare chips for the same facts. The host's chip takes over such a fact: it lends the plugin's tone to its own chip, and the plugin's chip is not drawn a second time.

type ChipWords = NonNullable<SceneWords['chips']>;

/** A card says an age while it is news and no longer: under an hour, in the kit's unit for an instant, microseconds. */
const RECENT = 3_600_000_000n;

/** A recorded count is a whole number of at least zero. Zero is a recorded value, not a missing one. */
function countOf(facts: ReadNode['attributes'], name: string): number | undefined {
  const value = fact(facts, name);
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : undefined;
}

/**
 * Whole seconds from the recorded creation (Unix milliseconds) to the picture's instant, while that is recent. An instant
 * the caller did not certify says nothing, and neither does a creation after it.
 */
function ageOf(facts: ReadNode['attributes'], pictureAt: bigint | undefined): number | undefined {
  const created = fact(facts, 'createdAt');
  if (pictureAt === undefined || typeof created !== 'number' || !Number.isSafeInteger(created) || created <= 0) {
    return undefined;
  }

  const elapsed = pictureAt - BigInt(created) * 1_000n;
  return elapsed >= 0n && elapsed < RECENT ? Number(elapsed / 1_000_000n) : undefined;
}

/**
 * The chips of one node: the host's first, in a fixed order (restarts, ready, age), then the plugin's own, as `nodeHint` made them.
 * A host chip takes the tone of the plugin's chip of the same fact and replaces the plugin's chips of the facts it says, so that no fact is drawn twice.
 * A fact that is missing, or is not a whole count (or, for the age, is not recent at `pictureAt`), says nothing; a recorded zero is said.
 * Without words the host says none. `pictureAt` is the kit's `parseInstant` of an instant the caller certified, never a local clock.
 */
export function graphChips(facts: ReadNode['attributes'], declared: readonly GraphChip[] | undefined, words: ChipWords | undefined, pictureAt: bigint | undefined): readonly GraphChip[] | undefined {
  if (words === undefined) {
    return declared;
  }

  const restarts = countOf(facts, 'restarts');
  const ready = countOf(facts, 'readyReplicas');
  const age = ageOf(facts, pictureAt);
  if (restarts === undefined && ready === undefined && age === undefined) {
    return declared;
  }

  const chips: GraphChip[] = [];
  const said = new Set<string>();
  const add = (id: string, text: string, ...names: readonly string[]): void => {
    const tone = declared?.find((chip) => chip.id === id)?.tone;
    chips.push(tone === undefined ? { id, text } : { id, text, tone });
    for (const name of names) {
      said.add(name);
    }
  };
  if (restarts !== undefined) {
    add('restarts', words.restarts(restarts), 'restarts');
  }
  if (ready !== undefined) {
    // A wanted count that is not a count leaves the ready count alone, and its own chip is not drawn either.
    add('readyReplicas', words.ready(ready, countOf(facts, 'desiredReplicas')), 'readyReplicas', 'desiredReplicas');
  }
  if (age !== undefined) {
    add('createdAt', words.age(age), 'createdAt');
  }

  if (declared !== undefined) {
    for (const chip of declared) {
      if (!said.has(chip.id)) {
        chips.push(chip);
      }
    }
  }
  return chips;
}
