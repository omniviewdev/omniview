import {
  ChoiceCards,
  EmptyState,
  PluginIcon,
  SearchField,
  Stack,
  Text,
  type ChoiceCardGroup,
} from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './ChoiceCards.examples.module.css';

// A gallery written the way a consumer writes it: the caller owns the chosen value and the list of cards, so it owns the search too.
const KINDS: readonly ChoiceCardGroup[] = [
  {
    id: 'cloud',
    title: 'Cloud',
    meta: '2',
    visual: { icon: 'cloud', tone: 'orange' },
    options: [
      {
        value: 'access-keys',
        title: 'Access keys',
        description: 'A long-lived key pair.',
        visual: { icon: 'cloud', tone: 'orange' },
      },
      {
        value: 'temporary',
        title: 'Temporary credentials',
        description:
          'A key pair with a session token. It expires, and is replaced when it does: for a role you assumed, or a sign-in that lasts a few hours.',
        visual: { icon: 'cloud', tone: 'orange' },
      },
    ],
  },
  {
    id: 'databases',
    title: 'Databases',
    meta: '2',
    visual: { icon: 'database', tone: 'teal' },
    options: [
      {
        value: 'database-login',
        title: 'Database login',
        description: 'A user name and password for a database server.',
        visual: { icon: 'database', tone: 'teal' },
      },
      {
        value: 'connection-string',
        title: 'Connection string',
        description: 'One address that holds the user name, the password and the server.',
        visual: { icon: 'database', tone: 'teal' },
      },
    ],
  },
  {
    id: 'source',
    title: 'Source control',
    meta: '1',
    visual: { icon: 'git-branch', tone: 'pink' },
    options: [
      {
        value: 'access-token',
        title: 'Personal access token',
        description: 'A token for a code host.',
        visual: { icon: 'git-branch', tone: 'pink' },
      },
    ],
  },
];

const titleOf = (value: string): string =>
  KINDS.flatMap((group) => group.options).find((option) => option.value === value)?.title ?? 'none';

function Picked({
  groups = KINDS,
  initial = '',
  layout,
  label = 'Kind of credential',
}: {
  readonly groups?: readonly ChoiceCardGroup[];
  readonly initial?: string;
  readonly layout?: 'gallery' | 'form';
  readonly label?: string;
}) {
  const [value, setValue] = useState(initial);
  const [opened, setOpened] = useState('');
  return (
    <Stack gap={8}>
      <ChoiceCards
        label={label}
        layout={layout}
        groups={groups}
        value={value}
        onValueChange={setValue}
        onActivate={setOpened}
      />
      <Text as="p" variant="caption" tone="muted">
        <span role="status">{`Chosen: ${titleOf(value)}. Opened: ${titleOf(opened)}.`}</span>
      </Text>
    </Stack>
  );
}

/** Nothing is chosen: the first card is the Tab stop. Arrows move to the next card in the order of the page, across the groups, and choose it; Space or a click chooses; Enter or a double click chooses and goes on. */
export const NoneChosen = () => <Picked />;

/** The chosen card has a 2 px ring and a check mark, so the choice is never a colour alone. It is the Tab stop. */
export const OneChosen = () => <Picked initial="database-login" />;

/** A card that cannot be chosen stays in its group, reachable by the arrows, and says why in place of its description and in its tooltip. */
export const OneUnavailable = () => (
  <Picked
    initial="access-keys"
    groups={KINDS.map((group) => ({
      ...group,
      options: group.options.map((option) =>
        option.value === 'connection-string'
          ? { ...option, disabledReason: 'No running plugin takes this.' }
          : option,
      ),
    }))}
  />
);

/** A card's tile may be a mark the caller draws (a brand mark, a plugin's icon) in its 24 px place. */
export const CallerMark = () => (
  <Picked
    initial=""
    groups={[
      {
        id: 'plugins',
        title: 'From plugins',
        options: [
          {
            value: 'access-keys',
            title: 'Access keys',
            description: 'A key pair for the plugin.',
            lead: <PluginIcon fallback="plug" tone="blue" size={24} tint />,
          },
          {
            value: 'database-login',
            title: 'Database login',
            description: 'A user name and password.',
            lead: <PluginIcon fallback="package" tone="green" size={24} tint />,
          },
        ],
      },
    ]}
  />
);

/** A search is the caller's: the groups it gives are the ones that match, and it says so when none does. */
export const Searchable = () => {
  const [query, setQuery] = useState('database');
  const [value, setValue] = useState('');
  const needle = query.trim().toLowerCase();
  const groups = KINDS.map((group) => ({
    ...group,
    options: group.options.filter((option) =>
      `${option.title} ${option.description ?? ''}`.toLowerCase().includes(needle),
    ),
  }));
  return (
    <Stack gap={12}>
      <Stack direction="row">
        <SearchField
          label="Search kinds"
          placeholder="Search kinds"
          value={query}
          onValueChange={setQuery}
        />
      </Stack>
      {groups.every((group) => group.options.length === 0) ? (
        <EmptyState compact icon="search-x" title="No kind matches" hint="Try another word." />
      ) : (
        <ChoiceCards
          label="Kind of credential"
          groups={groups}
          value={value}
          onValueChange={setValue}
        />
      )}
    </Stack>
  );
};

/** In a box narrower than two cards the cards are one column; a long title is cut and its tip is the whole text. */
export const NarrowContainer = () => (
  <div className={styles.narrow}>
    <Picked groups={[KINDS[0] ?? { id: 'none', title: 'None', options: [] }]} />
  </div>
);

/** A field of a form: one group without a heading, cards of 160 px at the least with a plain glyph, and the chosen card filled. */
export const InForm = () => (
  <div className={styles.form}>
    <Picked
      label="Routing policy"
      layout="form"
      initial="weighted"
      groups={[
        {
          id: 'policies',
          options: [
            {
              value: 'simple',
              title: 'Simple',
              description: 'One answer',
              visual: { icon: 'dot' },
            },
            {
              value: 'weighted',
              title: 'Weighted',
              description: 'Split by %',
              visual: { icon: 'scale' },
            },
            {
              value: 'nearest',
              title: 'Nearest',
              description: 'By latency',
              visual: { icon: 'timer' },
            },
            {
              value: 'standby',
              title: 'Failover',
              description: 'Active and standby',
              visual: { icon: 'arrow-left-right' },
              disabledReason: 'Needs a health check.',
            },
          ],
        },
      ]}
    />
  </div>
);
