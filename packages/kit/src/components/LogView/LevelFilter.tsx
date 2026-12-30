import { LEVEL_RANK } from '../../log/level';
import { Button } from '../Button';
import { IconButton } from '../IconButton';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import { SegmentedControl } from '../SegmentedControl';
import styles from './LogView.module.css';

/**
 * The quick filter of the level: a minimum rank (`LEVEL_RANK`), each choice in the words of the user, not of a column. The mock's four choices (All, Info+, Warn+, Error) are five over the six levels: Debug+ is new, All
 * is trace and above (nothing is below it, so trace needs no choice of its own), and Error+ keeps fatal with error (fatal ends the range and has none either).
 */
const CHOICES: ReadonlyArray<{ readonly rank: number; readonly label: string }> = [
  { rank: 0, label: 'All' },
  { rank: LEVEL_RANK.debug, label: 'Debug+' },
  { rank: LEVEL_RANK.info, label: 'Info+' },
  { rank: LEVEL_RANK.warn, label: 'Warn+' },
  { rank: LEVEL_RANK.error, label: 'Error+' },
];

const OPTIONS = CHOICES.map(({ rank, label }) => ({ value: String(rank), label }));

type LevelFilterProps = { readonly rank: number; readonly onChange: (rank: number) => void };

/** The choices side by side. */
export function LevelFilter({ rank, onChange }: LevelFilterProps) {
  return (
    <SegmentedControl
      label="Minimum level"
      options={OPTIONS}
      value={String(rank)}
      onValueChange={(value) => {
        onChange(Number(value));
      }}
    />
  );
}

const choicesOf = (rank: number, onChange: (rank: number) => void): MenuItem => ({
  kind: 'radio',
  id: 'level',
  value: String(rank),
  options: CHOICES.map((choice) => ({ id: String(choice.rank), label: choice.label })),
  onChange: (value) => {
    onChange(Number(value));
  },
});

/** The word of a level that holds lines back; nothing for all of them. */
export const levelWord = (rank: number): string | undefined =>
  rank === 0 ? undefined : CHOICES.find((choice) => choice.rank === rank)?.label;

/** The same choices in the menu of the host, for a row that has no room for a control of them. */
export const levelItem = (rank: number, onChange: (rank: number) => void): MenuItem => ({
  kind: 'submenu',
  id: 'level',
  label: `Minimum level: ${CHOICES.find((choice) => choice.rank === rank)?.label ?? ''}`,
  items: [choicesOf(rank, onChange)],
});

/** The same choices as a menu, for a row that has no room for all of them side by side: the choice in force is on its face. */
export function LevelMenu({
  rank,
  onChange,
  iconOnly,
}: LevelFilterProps & { readonly iconOnly: boolean }) {
  const label = CHOICES.find((choice) => choice.rank === rank)?.label ?? '';
  const menu = useMenu(() => [choicesOf(rank, onChange)], rank);
  return (
    <span className={styles.levelMenu} data-ov-set={iconOnly && rank !== 0 ? '' : undefined}>
      {iconOnly ? (
        <IconButton
          icon="list-filter"
          label={`Minimum level: ${rank === 0 ? 'All levels' : label}`}
          variant="ghost"
          data-ov-tip={`Minimum level: ${rank === 0 ? 'All levels' : label}`}
          data-ov-menu-label="Minimum level"
          {...menuTrigger(menu)}
        />
      ) : (
        <Button size="compact" chevron data-ov-menu-label="Minimum level" {...menuTrigger(menu)}>
          {rank === 0 ? 'All levels' : label}
        </Button>
      )}
    </span>
  );
}
