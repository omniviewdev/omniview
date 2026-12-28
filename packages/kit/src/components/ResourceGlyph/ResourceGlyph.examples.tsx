import {
  ResourceGlyph,
  Stack,
  VisualSourceProvider,
  type TileVisual,
  type VisualSource,
} from '@omniviewdev/kit';

// A fixed source in place of the host's store: two resources with visuals of their own, and a type default.
const VISUALS: Readonly<Record<string, TileVisual>> = {
  'res:orders-db': { icon: 'database', tone: 'teal', identity: 'Postgres' },
  'res:checkout': { icon: 'rocket', tone: 'orange' },
  'type:workloads': { icon: 'layers', tone: 'blue' },
};
const source: VisualSource = { get: (key) => VISUALS[key], subscribe: () => () => undefined };

/** No visual resolved and no source: the caller's fallback glyph. */
export const Fallback = () => <ResourceGlyph fallback="box" />;

/** The type's default, for an object with no visual of its own. */
export const TypeDefault = () => (
  <VisualSourceProvider source={source}>
    <ResourceGlyph visual="res:unmatched" type="type:workloads" fallback="box" />
  </VisualSourceProvider>
);

/** The object's own visual wins over its type's. Its identity is announced, because the label does not say it. */
export const Resolved = () => (
  <VisualSourceProvider source={source}>
    <ResourceGlyph
      visual="res:orders-db"
      type="type:workloads"
      fallback="box"
      label="orders-db-0"
    />
  </VisualSourceProvider>
);

/** A tool's glyph with the resource it belongs to as a badge: its own visual, its type's, or its fallback. */
export const Badged = () => (
  <VisualSourceProvider source={source}>
    <Stack direction="row" gap={8}>
      <ResourceGlyph
        fallback="square-terminal"
        size={16}
        badge={{ visual: 'res:checkout', type: 'type:workloads', fallback: 'box' }}
      />
      <ResourceGlyph
        fallback="square-terminal"
        size={16}
        badge={{ visual: 'res:unmatched', type: 'type:workloads', fallback: 'box' }}
      />
      <ResourceGlyph fallback="square-terminal" size={16} badge={{ fallback: 'box' }} />
    </Stack>
  </VisualSourceProvider>
);

/** What the glyph says (an upgrade) stays as a mark once the object's own visual takes its place. Until then it is drawn alone. */
export const Marked = () => (
  <VisualSourceProvider source={source}>
    <Stack direction="row" gap={8}>
      <ResourceGlyph visual="res:unmatched" fallback="arrow-up" marked size={32} />
      <ResourceGlyph visual="res:checkout" fallback="arrow-up" marked size={32} />
    </Stack>
  </VisualSourceProvider>
);

/** What a page does with the object, on a plate: in the accent, or in the error colour for what removes it. */
export const MarkedWithPlate = () => (
  <VisualSourceProvider source={source}>
    <Stack direction="row" gap={16}>
      {([20, 24, 32] as const).map((size) => (
        <Stack key={size} direction="row" gap={16}>
          <ResourceGlyph visual="res:checkout" fallback="arrow-up" marked="accent" size={size} />
          <ResourceGlyph visual="res:checkout" fallback="trash" marked="danger" size={size} />
        </Stack>
      ))}
    </Stack>
  </VisualSourceProvider>
);
