import { Icon, RovingGroup, Text, isIconName, tip } from '@omniviewdev/kit';
import type { ToolId, ToolItem } from '../core/panel';
import { useTablist } from '../tablist';
import { askShownBodyFocus } from './bodyFocus';
import { hidePanel, showPanel } from './focus';
import { usePanel } from './context';
import { useActiveTool, useToolBadge, useToolCounts, useToolIds, useToolItem } from './hooks';
import styles from './Header.module.css';
import { NOT_ALL_READ, type ToolBadge } from './badge';
import { isQuiet, tabName, ToolBadgeMark } from './ToolBadge';
import { toolTabId } from './words';

/** A plugin's glyph name is data from outside: a name the kit does not have draws the generic one rather than throwing in the strip. */
const FALLBACK_GLYPH = 'box';

/** The tools whose word stays in a narrow window. Of the others the glyph and the number stay. */
const WORDS_STAY: ReadonlySet<string> = new Set(['terminal', 'logs', 'problems']);

/** A plugin's tool comes when its plugin does, which may be late: in the status bar it is its glyph, for which there is room, so that nothing after it moves. */
const isOfPlugin = (id: ToolId): boolean => id.includes(':');

const tipOf = (id: ToolId, item: ToolItem, badge: ToolBadge | undefined): string | undefined => {
  const quiet = badge !== undefined && isQuiet(badge) ? NOT_ALL_READ : undefined;
  return WORDS_STAY.has(id) ? quiet : [item.label, quiet].filter(Boolean).join('\n');
};

function ToolFace({
  id,
  item,
  badge,
  bare = false,
}: {
  readonly id: ToolId;
  readonly item: ToolItem;
  readonly badge: ToolBadge | undefined;
  /** The glyph stands for the word, which the tip and the name say. */
  readonly bare?: boolean;
}) {
  const counts = useToolCounts(id);
  return (
    <>
      <Icon name={isIconName(item.icon) ? item.icon : FALLBACK_GLYPH} />
      {bare ? null : (
        <span
          className={styles.toolLabel}
          data-yields={WORDS_STAY.has(id) ? undefined : ''}
          dir="auto"
        >
          <Text>{item.label}</Text>
        </span>
      )}
      <ToolBadgeMark badge={badge} counts={counts} />
    </>
  );
}

type ToolTabProps = {
  readonly id: ToolId;
  /** The strip's one tab stop (a roving tabindex). */
  readonly stop: boolean;
  readonly selected: boolean;
  /** The id of the region the tab switches, and the shell's id prefix for the tabs' DOM ids. */
  readonly controls: string;
  readonly prefix: string;
};

/**
 * One tool tab: a 28 px capsule with the tool's glyph and its words (ch16 S113), the selected one filled like a document tab, and the badge the host gives its tool (S114: a count or a dot). It reads its own tool's item and
 * its own badge and renders when either changes: a session changing state, or another tool's badge, does not touch it. Activation is explicit: arrows move the focus, Enter and Space (the button's own click) select the
 * tool, because switching a tool switches a body that may be heavy.
 */
function ToolTab({ id, stop, selected, controls, prefix }: ToolTabProps) {
  const { store } = usePanel();
  const item = useToolItem(id);
  const badge = useToolBadge(id);
  if (item === undefined) {
    return null;
  }

  return (
    <button
      type="button"
      role="tab"
      id={toolTabId(prefix, id)}
      className={styles.toolTab}
      aria-label={tabName(item.label, badge)}
      {...tip(tipOf(id, item, badge))}
      aria-selected={selected}
      aria-controls={selected ? controls : undefined}
      tabIndex={stop ? 0 : -1}
      data-tab-id={id}
      data-shell-focus={stop ? '' : undefined}
      onClick={(event) => {
        event.currentTarget.focus();
        if (selected) {
          // The word of what is shown puts it away. The second press of a double click is no press of its own: the first may be what brought the panel under the pointer.
          if (event.detail < 2) {
            hidePanel(store);
          }

          return;
        }

        store.activateTool(id);
        // A tool brought on screen by a press is wanting to work in it: the keyboard goes into the body of its session (./bodyFocus.ts), which takes it when it can.
        askShownBodyFocus(store);
      }}
    >
      <ToolFace id={id} item={item} badge={badge} />
    </button>
  );
}

/** The tool tabs of the panel's header, "Panel tools" (S113): one tab stop, the keyboard contract of every strip of the shell (`useTablist`). */
export function ToolTabs({
  prefix,
  controls,
}: {
  readonly prefix: string;
  readonly controls: string;
}) {
  const ids = useToolIds();
  const active = useActiveTool();
  const { ref, stop, handlers } = useTablist({ ids, selected: active });
  if (ids.length === 0) {
    return null;
  }

  return (
    <div
      ref={ref}
      className={styles.toolTabs}
      role="tablist"
      aria-label="Panel tools"
      data-shell-part="panelTools"
      {...handlers}
    >
      {ids.map((id) => (
        <ToolTab
          key={id}
          id={id}
          stop={id === stop}
          selected={id === active}
          controls={controls}
          prefix={prefix}
        />
      ))}
    </div>
  );
}

function ToolWord({
  id,
  active,
  chord,
}: {
  readonly id: ToolId;
  readonly active: boolean;
  readonly chord: string | undefined;
}) {
  const { store } = usePanel();
  const item = useToolItem(id);
  const badge = useToolBadge(id);
  if (item === undefined) {
    return null;
  }

  return (
    <button
      type="button"
      className={styles.toolTab}
      aria-label={tabName(item.label, badge)}
      aria-keyshortcuts={active ? chord : undefined}
      data-tool-id={id}
      data-shell-part={active ? 'panelToggle' : undefined}
      {...tip(tipOf(id, item, badge))}
      onClick={() => {
        showPanel(store, { tool: id });
      }}
    >
      <ToolFace id={id} item={item} badge={badge} bare={isOfPlugin(id)} />
    </button>
  );
}

/** The tools of a panel that is closed, the one it was last on in the toggle's part (`chord` opens the panel on it), in the status bar under the places they have in its header: a press opens the panel on one. One tab stop. */
export function ToolWords({ chord }: { readonly chord: string | undefined }) {
  const ids = useToolIds();
  const active = useActiveTool();
  return (
    <RovingGroup label="Panel" role="toolbar" gap={4} align="center" data-shell-part="panelWords">
      {ids.map((id) => (
        <ToolWord key={id} id={id} active={id === active} chord={chord} />
      ))}
    </RovingGroup>
  );
}
