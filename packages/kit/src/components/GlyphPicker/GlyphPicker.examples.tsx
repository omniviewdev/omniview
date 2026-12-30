import { Button, GlyphPicker, type IconName, type KindTileTone } from '@omniviewdev/kit';
import { useState } from 'react';

const SOME: readonly IconName[] = [
  'activity',
  'archive',
  'box',
  'boxes',
  'cpu',
  'database',
  'folder',
  'globe',
  'hard-drive',
  'key-round',
  'layers',
  'network',
  'package',
  'server',
  'shield',
  'wrench',
];

function Picked({
  initial,
  tone,
  searchable,
  glyphs = SOME,
}: {
  readonly initial: string | null;
  readonly tone?: KindTileTone;
  readonly searchable?: boolean;
  readonly glyphs?: readonly IconName[];
}) {
  const [value, setValue] = useState(initial);
  return (
    <GlyphPicker
      label="Glyph"
      glyphs={glyphs}
      tone={tone}
      search={searchable === true ? 'Search glyphs' : undefined}
      actions={searchable === true ? <Button icon="plus">Add SVG…</Button> : undefined}
      value={value}
      onValueChange={setValue}
    />
  );
}

/** A curated set with a search field and a command beside it, as the identity editor has it. */
export const Searchable = () => <Picked initial="shield" searchable />;

/** Drawn in the tone chosen for the visual, with a picture of a pack first and the person's own image last. */
export const TonedWithChoices = () => {
  const [value, setValue] = useState<string | null>('activity');
  return (
    <GlyphPicker
      label="Visual"
      tone="teal"
      glyphs={SOME}
      choices={[{ id: 'pack', label: 'Pack image', visual: { icon: 'package', tone: 'orange' } }]}
      trailing={[{ id: 'own', label: 'Own image', visual: { icon: 'image' } }]}
      value={value}
      onValueChange={setValue}
    />
  );
};

/** Nothing chosen: nothing is checked, and the first cell is the Tab stop. */
export const NothingChosen = () => <Picked initial={null} />;

/** A search that finds nothing says so. */
export const NoMatches = () => <Picked initial={null} searchable glyphs={[]} />;
