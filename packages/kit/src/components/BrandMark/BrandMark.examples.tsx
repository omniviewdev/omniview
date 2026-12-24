import { BRAND_MARK_IDS, BrandMark, Stack } from '@omniviewdev/kit';

/** The mark of a brand, in the 20 px box of a tile in a list. It is decoration: the name of the kind stands beside it. */
export const Mark = () => <BrandMark brand="postgresql" icon="database" tone="teal" />;

/** Every mark the kit draws, in a tile of 20. A mark draws the owner's version for the theme: one version for a light surface and one for a dark one, or the same colour icon for both. */
export const Marks = () => (
  <Stack direction="row" gap={8}>
    {BRAND_MARK_IDS.map((id) => (
      <BrandMark key={id} brand={id} icon="database" tone="teal" />
    ))}
  </Stack>
);

/** The sizes of a tile: 16 in a dense tree, 20 beside a name in a list, 24 in a card. The mark is 16 px in the first two and 20 in the last. */
export const Sizes = () => (
  <Stack direction="row" gap={8}>
    <BrandMark brand="postgresql" icon="database" tone="teal" size={16} />
    <BrandMark brand="postgresql" icon="database" tone="teal" size={20} />
    <BrandMark brand="postgresql" icon="database" tone="teal" size={24} />
  </Stack>
);

/** A kind whose brand has no mark in the kit, or that has no brand: the kind's own glyph in its hue, as any other kind. */
export const WithoutMark = () => (
  <Stack direction="row" gap={8}>
    <BrandMark brand="unlisted-brand" icon="database" tone="teal" />
    <BrandMark icon="database" tone="teal" />
  </Stack>
);
