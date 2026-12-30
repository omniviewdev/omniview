import {
  Avatar,
  Checkbox,
  Chip,
  Line,
  Stack,
  Text,
  VisualSourceProvider,
  type IdentityRef,
  type TileVisual,
  type VisualSource,
} from '@omniviewdev/kit';

// A fixed source in place of the host's store: what it holds for each connection's key.
const VISUALS: Readonly<Record<string, TileVisual>> = {
  'conn:acme/dev': { letters: 'OD', tone: 'purple' },
  'conn:acme/prod': { letters: 'OP', tone: 'pink' },
  'conn:acme/stage': { letters: 'OS', tone: 'teal' },
  'conn:acme/lab': { letters: 'LA', tone: 'blue' },
  'conn:acme/warm': { letters: 'MW', tone: 'neutral' },
  'conn:acme/shield': { letters: 'PR', icon: 'shield', tone: 'red' },
  'conn:acme/globe': { letters: 'EU', icon: 'globe', tone: 'orange' },
  'conn:acme/leaf': { letters: 'GR', icon: 'house', tone: 'green' },
};
const source: VisualSource = { get: (key) => VISUALS[key], subscribe: () => () => undefined };

/** A page takes these from the runtime (`connectionIdentity`); an example writes them out. */
const of = (key: string, name: string): IdentityRef => ({ visual: `conn:acme/${key}`, name });

const PROD = of('prod', 'orders-prod');
const ALL = [
  PROD,
  of('dev', 'orders-dev'),
  of('stage', 'orders-stage'),
  of('lab', 'lab'),
  of('warm', 'main-west'),
  of('globe', 'europe'),
  of('leaf', 'home'),
  of('shield', 'payments'),
];

/** The letters and the colour the host gave the connection. */
export const Letters = () => (
  <VisualSourceProvider source={source}>
    <Avatar identity={PROD} />
  </VisualSourceProvider>
);

/** The eight colours. The last three are only ever a person's choice. */
export const Colors = () => (
  <VisualSourceProvider source={source}>
    <Stack direction="row" gap={8} align="center">
      {ALL.map((identity) => (
        <Avatar key={identity.visual} identity={identity} />
      ))}
    </Stack>
  </VisualSourceProvider>
);

/** 14 in a small chip, 16 in a row, 20 in a list, 24 on a rail, 28 beside two lines, 40 in a page's header. */
export const Sizes = () => (
  <VisualSourceProvider source={source}>
    <Stack direction="row" gap={8} align="center">
      <Avatar identity={PROD} size={14} />
      <Avatar identity={PROD} size={16} />
      <Avatar identity={PROD} size={20} />
      <Avatar identity={PROD} size={24} />
      <Avatar identity={PROD} size={28} />
      <Avatar identity={PROD} size={40} />
    </Stack>
  </VisualSourceProvider>
);

/** A person: initials in a circle. */
export const Person = () => (
  <Stack direction="row" gap={8} align="center">
    <Avatar person="Ada Lovelace" />
    <Avatar person="Grace Hopper" size={16} />
  </Stack>
);

/** Connected, where no word beside the tile says so. */
export const Connected = () => (
  <VisualSourceProvider source={source}>
    <Stack direction="row" gap={12} align="center">
      <Avatar identity={PROD} size={16} connected />
      <Avatar identity={PROD} size={20} connected />
      <Avatar identity={PROD} size={24} connected />
      <Avatar identity={PROD} size={28} connected />
      <Avatar identity={PROD} size={40} connected />
    </Stack>
  </VisualSourceProvider>
);

/** A glyph a person chose. */
export const Glyph = () => (
  <VisualSourceProvider source={source}>
    <Avatar identity={of('shield', 'payments')} size={28} />
  </VisualSourceProvider>
);

/** A look that is not saved yet, as an editor shows it. */
export const Preview = () => (
  <Avatar identity={PROD} size={40} preview={{ letters: 'P1', tone: 'red' }} />
);

/** A connection the store does not know: the first character of its name, in the neutral colour. */
export const Unknown = () => <Avatar identity={of('gone', 'retired')} />;

/** Decoration by default: the name is beside it, so it is hidden. With a label it is an image that has a name. */
export const Labelled = () => <Avatar identity={PROD} label="orders-prod" />;

/** Beside a name, in each kind of line that a connection is named in: the two stand on one middle, and the name stays inside its box. */
export const WithName = () => (
  <VisualSourceProvider source={source}>
    <Stack gap={8}>
      <div data-tile-line="small chip">
        <Chip size="small" tone="neutral" cut="middle" identity={PROD}>
          orders-prod
        </Chip>
      </div>
      <div data-tile-line="chip">
        <Chip tone="muted" identity={PROD}>
          orders-prod
        </Chip>
      </div>
      <div data-tile-line="line">
        <Line gap={8}>
          <Avatar identity={PROD} size={16} />
          <Text>orders-prod</Text>
        </Line>
      </div>
      <div data-tile-line="words">
        <Text as="p">
          <Avatar identity={PROD} size={16} /> orders-prod
        </Text>
      </div>
      <div data-tile-line="choice">
        <Checkbox label="orders-prod" identity={PROD} checked onCheckedChange={() => undefined} />
      </div>
    </Stack>
  </VisualSourceProvider>
);
