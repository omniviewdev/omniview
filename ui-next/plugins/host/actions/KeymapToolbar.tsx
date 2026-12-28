import {
  Button,
  IconButton,
  SearchField,
  ShortcutRecorder,
  Toolbar,
  ToolbarSeparator,
  ToolbarToggle,
  type MatchMode,
} from '@omniviewdev/kit';
import type { Platform } from '../../../shell/core/chords';
import styles from './KeymapPage.module.css';

export type Filters = {
  readonly query: string;
  readonly modes: MatchMode;
  readonly modified: boolean;
  readonly conflicts: boolean;
  /** The chord the rows are asked for, or `undefined` while no shortcut is searched for. */
  readonly found: string | undefined;
  /** The recorder of the shortcut search is open. */
  readonly finding: boolean;
};

export const NO_FILTERS: Filters = {
  query: '',
  modes: { caseSensitive: false, wholeWord: false, regex: false },
  modified: false,
  conflicts: false,
  found: undefined,
  finding: false,
};

/** The lane above the tree: open and close the folders, the filters that show what was changed or what clashes, the search by words, and the search by shortcut. */
export function KeymapToolbar({
  filters,
  onFilters,
  conflicts,
  offers,
  platform,
  onExpand,
  onCollapse,
  onAccept,
}: {
  readonly filters: Filters;
  readonly onFilters: (change: Partial<Filters>) => void;
  readonly conflicts: number;
  /** How many suggestions of plugins could be accepted now. */
  readonly offers: number;
  readonly platform: Platform;
  readonly onExpand: () => void;
  readonly onCollapse: () => void;
  readonly onAccept: () => void;
}) {
  return (
    <>
      <Toolbar
        label="Keymap actions"
        start={
          <>
            <IconButton icon="chevron-down" label="Expand all" variant="ghost" onClick={onExpand} />
            <IconButton
              icon="chevron-up"
              label="Collapse all"
              variant="ghost"
              onClick={onCollapse}
            />
            <ToolbarSeparator />
            <ToolbarToggle
              label="Show modified"
              icon="pencil"
              pressed={filters.modified}
              onPressedChange={(modified) => {
                onFilters({ modified });
              }}
            />
            <ToolbarToggle
              label="Show conflicts"
              icon="triangle-alert"
              pressed={filters.conflicts}
              badge={conflicts}
              onPressedChange={(next) => {
                onFilters({ conflicts: next });
              }}
            />
            {offers === 0 ? null : (
              <>
                <ToolbarSeparator />
                <IconButton
                  icon="check-check"
                  label="Accept all suggestions"
                  variant="ghost"
                  onClick={onAccept}
                />
              </>
            )}
          </>
        }
        end={
          <>
            <div className={styles.search}>
              <SearchField
                label="Search shortcuts"
                value={filters.query}
                modes={filters.modes}
                onValueChange={(query) => {
                  onFilters({ query });
                }}
                onModesChange={(modes) => {
                  onFilters({ modes });
                }}
              />
            </div>
            <ToolbarToggle
              label="Find by shortcut"
              icon="zap"
              pressed={filters.finding}
              badge={filters.found === undefined ? undefined : 'dot'}
              onPressedChange={(finding) => {
                onFilters(finding ? { finding } : { finding, found: undefined });
              }}
            />
          </>
        }
      />
      {filters.finding ? (
        <div className={styles.find} data-keymap-part="find">
          <ShortcutRecorder
            mode="find"
            label="Shortcut to find"
            value={filters.found}
            platform={platform}
            onCommit={(found) => {
              onFilters({ found });
            }}
            onCancel={() => {
              onFilters({ finding: false, found: undefined });
            }}
          />
          {filters.found === undefined ? null : (
            <Button
              size="compact"
              onClick={() => {
                onFilters({ found: undefined });
              }}
            >
              Clear
            </Button>
          )}
        </div>
      ) : null}
    </>
  );
}
