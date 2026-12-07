import { isIconName, type IconName } from '../components/Icon';

/**
 * A reference to what the host's visual store holds for a thing, in the store's own words: the key of the thing itself (its own visual, when a rule or a pack gave it one), the key of its kind (what it defaults to) and the glyph of
 * the kit's registry to draw until the store has a visual for either. A part that carries one hands it to `ResourceGlyph`, which reads the store through the host's `VisualSourceProvider`; the part itself reads none of it.
 */
export type VisualRef = {
  readonly visual?: string | undefined;
  readonly type?: string | undefined;
  readonly fallback?: IconName | undefined;
};

/**
 * The glyph a reference draws until the store has a visual for it: its own when the registry has it, else the generic box. A reference comes from outside the kit (the sources of a log are the plugin's words, read from its session), and a name the
 * registry lacks must never reach `Icon`, which would throw in the middle of a strip or a list.
 */
export function fallbackOf(ref: VisualRef): IconName {
  const name: unknown = ref.fallback;
  return typeof name === 'string' && isIconName(name) ? name : 'box';
}
