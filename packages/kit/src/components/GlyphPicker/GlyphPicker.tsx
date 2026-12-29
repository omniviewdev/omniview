import { useId, useState, type KeyboardEvent, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useFieldControl } from '../FormControl/useFieldControl';
import { Icon, type IconName } from '../Icon';
import { GLYPHS } from '../Icon/glyphs';
import { KindTile, type KindTileTone, type TileVisual } from '../KindTile';
import { SearchField } from '../SearchField';
import { tip } from '../TooltipHost';
import styles from './GlyphPicker.module.css';

/** A choice that is not a glyph of the registry: a pack's picture, the person's own image. */
export type GlyphChoice = {
  /** The value the picker reports for it. It must not be a glyph's name. */
  readonly id: string;
  /** Its accessible name and tooltip ("Pack image"). */
  readonly label: string;
  /** What its cell shows: a picture (`src`) or a glyph (`icon`). */
  readonly visual: TileVisual;
  /** Why it cannot be chosen. It stays in the grid, reachable, `aria-disabled`, with this as its tooltip and description; choosing it does nothing. */
  readonly disabledReason?: string | undefined;
};

export type GlyphPickerProps = {
  /** The accessible name of the group when no `Field` names it. Inside a `Field` the Field's label names it. */
  readonly label?: string | undefined;
  /** The chosen glyph's name or choice's id; `null` checks nothing. The caller owns it. */
  readonly value: string | null;
  /** Called by the pointer, Enter or Space. Choosing what is already chosen does not call it. */
  readonly onValueChange: (value: string) => void;
  /** The glyphs offered, in this order. Absent: the whole registry. */
  readonly glyphs?: readonly IconName[] | undefined;
  /** Choices before the glyphs. */
  readonly choices?: readonly GlyphChoice[] | undefined;
  /** Choices after the glyphs. */
  readonly trailing?: readonly GlyphChoice[] | undefined;
  /** The colour the glyphs are drawn in: the tone chosen for the visual. Absent: the icon colour. */
  readonly tone?: KindTileTone | undefined;
  /** The name and hint of a search field above the grid. Absent: no search. */
  readonly search?: string | undefined;
  /** Commands beside the search field ("Add SVG…"). */
  readonly actions?: ReactNode;
  /** Why nothing of it can be chosen. It stays reachable, `aria-disabled`, with this as its description. */
  readonly disabledReason?: string | undefined;
} & DataAttributes;

type Cell = {
  readonly id: string;
  readonly label: string;
  /** What a search reads: the label in lower case. */
  readonly text: string;
  readonly visual?: TileVisual | undefined;
  readonly disabledReason?: string | undefined;
};

const choiceCell = ({ id, label, visual, disabledReason }: GlyphChoice): Cell => ({
  id,
  label,
  text: label.toLowerCase(),
  visual,
  disabledReason: disabledReason?.trim() === '' ? undefined : disabledReason,
});

const glyphCell = (name: IconName): Cell => {
  const label = name.replaceAll('-', ' ');
  return { id: name, label, text: label };
};

let registry: readonly Cell[] | undefined;
const allGlyphs = () => (registry ??= (Object.keys(GLYPHS) as IconName[]).map(glyphCell));

/** The cells on the first line of the grid: how far Up and Down go. Read at the key, never at render. */
function columnsOf(cells: readonly HTMLElement[]): number {
  const top = cells[0]?.offsetTop;
  const next = cells.findIndex((cell) => cell.offsetTop !== top);
  return next < 0 ? cells.length : next;
}

/**
 * A choice of one glyph out of the registry, with any pictures the caller adds, as a grid: a radiogroup that is one Tab stop. The arrows,
 * Home and End move the focus, and Enter, Space or a click chooses. With `search` it has a field that keeps the glyphs whose names hold
 * every word typed. Inside a `Field` it is named, described and locked by the Field. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Pickers
 * @icon layout-grid
 */
export function GlyphPicker({
  label,
  value,
  onValueChange,
  glyphs,
  choices,
  trailing,
  tone,
  search,
  actions,
  disabledReason,
  ...rest
}: GlyphPickerProps) {
  const control = useFieldControl({
    label,
    invalid: undefined,
    readOnly: undefined,
    disabledReason,
  });
  const base = useId();
  const [query, setQuery] = useState('');
  const [focused, setFocused] = useState<string | null>(null);

  const all = [
    ...(choices?.map(choiceCell) ?? []),
    ...(glyphs === undefined ? allGlyphs() : glyphs.map(glyphCell)),
    ...(trailing?.map(choiceCell) ?? []),
  ];
  const words = query.toLowerCase().split(/\s+/u).filter(Boolean);
  const cells =
    words.length === 0
      ? all
      : all.filter((cell) => words.every((word) => cell.text.includes(word)));
  const stop =
    cells.find((cell) => cell.id === focused)?.id ??
    cells.find((cell) => cell.id === value)?.id ??
    cells[0]?.id;

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }

    const radios = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]')];
    const at = radios.indexOf(event.target as HTMLElement);
    if (at < 0) {
      return;
    }

    const { key } = event;
    const to =
      key === 'ArrowLeft'
        ? at - 1
        : key === 'ArrowRight'
          ? at + 1
          : key === 'ArrowUp'
            ? at - columnsOf(radios)
            : key === 'ArrowDown'
              ? at + columnsOf(radios)
              : key === 'Home'
                ? 0
                : key === 'End'
                  ? radios.length - 1
                  : undefined;
    if (to === undefined) {
      return;
    }

    event.preventDefault();
    radios[to]?.focus();
  };

  return (
    <div {...dataAttributes(rest)} className={styles.root}>
      {search === undefined && actions === undefined ? null : (
        <div className={styles.bar}>
          {search === undefined ? null : (
            <div className={styles.search}>
              <SearchField label={search} value={query} onValueChange={setQuery} />
            </div>
          )}
          {actions}
        </div>
      )}
      <div
        className={styles.grid}
        role="radiogroup"
        aria-label={control.ariaLabel}
        aria-labelledby={control.labelId}
        aria-describedby={control.describedBy}
        aria-invalid={control.invalid ? 'true' : undefined}
        aria-required={control.required ? 'true' : undefined}
        aria-readonly={control.readOnly ? 'true' : undefined}
        data-ov-tone={tone}
        data-ov-scroll-region=""
        onKeyDown={onKeyDown}
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) {
            setFocused(null);
          }
        }}
      >
        {cells.map((cell, index) => {
          const reason = cell.disabledReason ?? control.reason;
          const reasonId = `${base}-${index}`;
          return (
            <button
              key={cell.id}
              {...dataAttributes(tip(reason ?? cell.label))}
              type="button"
              role="radio"
              className={styles.cell}
              aria-checked={cell.id === value}
              aria-label={cell.label}
              aria-disabled={reason === undefined ? undefined : 'true'}
              aria-describedby={reason === undefined ? undefined : reasonId}
              tabIndex={cell.id === stop ? 0 : -1}
              onFocus={() => {
                setFocused(cell.id);
              }}
              onClick={() => {
                if (reason === undefined && !control.readOnly && cell.id !== value) {
                  onValueChange(cell.id);
                }
              }}
            >
              {cell.visual === undefined ? (
                <Icon name={cell.id as IconName} />
              ) : (
                <KindTile icon="image" size={20} visual={cell.visual} />
              )}
              {reason === undefined ? null : (
                <span id={reasonId} hidden>
                  {reason}
                </span>
              )}
            </button>
          );
        })}
        {control.reasonId === undefined ? null : (
          <span id={control.reasonId} hidden>
            {control.reason}
          </span>
        )}
      </div>
      <span className={styles.none} role="status">
        {cells.length === 0 ? 'No matches' : null}
      </span>
    </div>
  );
}
