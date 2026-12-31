import { useContext } from 'react';
import {
  Icon,
  MiddleEllipsis,
  PluginIcon,
  Text,
  hoverCard,
  hoverCardAnchor,
  isIconName,
  menuTrigger,
  tip,
} from '@omniviewdev/kit';
import { platformOf } from '../core/chords';
import { pressRepeats } from '../doublePress';
import { kindOf, splitName, splitTitle } from '../core/title';
import { CutParts } from '../CutName';
import type { TabId, TabMark, VisualSubject } from '../core/tabs';
import { useTabLabels } from '../labels';
import { SubjectGlyph } from '../SubjectGlyph';
import { TabCutsContext, useTabs } from './context';
import { useStripItem } from './hooks';
import { NEW_FRAME } from '../newFrame';
import styles from './TabStrip.module.css';
import { tabCardKey, tabDomId, tabName } from './words';

type TabProps = {
  readonly id: TabId;
  /** The strip's one tab stop (a roving tabindex): the tab the focus is on, else the tab on screen. */
  readonly stop: boolean;
  /** The tab on screen. */
  readonly active: boolean;
  /** The shell's id prefix for the tabs' DOM ids, and the id of the one page region, which the tab on screen controls. */
  readonly prefix: string;
  readonly panelId: string;
  /** The id of the strip's one menu, which the face is a context trigger of. */
  readonly menu: string;
};

/** A plugin's glyph name is data from outside: a name the kit does not have draws the generic one rather than throwing in the strip. */
const FALLBACK_GLYPH = 'box';

/** The glyph of a tab's face, its card and its row in the list of all tabs: the mark of the plugin that added the view, else what the tab is about, else its page's. */
export function TabGlyph({
  item,
}: {
  readonly item: {
    readonly icon: string;
    readonly subject?: VisualSubject | undefined;
    readonly mark?: TabMark | undefined;
  };
}) {
  const glyph = isIconName(item.icon) ? item.icon : FALLBACK_GLYPH;
  if (item.mark !== undefined) {
    return (
      <PluginIcon
        src={item.mark.image}
        brand={item.mark.brand}
        fallback={glyph}
        tone="inherit"
        size={16}
      />
    );
  }

  return item.subject === undefined ? (
    <Icon name={glyph} />
  ) : (
    <SubjectGlyph icon={glyph} subject={item.subject} />
  );
}

/** A title in two parts: the head gives way with an ellipsis, and the tail keeps its end. The tail of a resource's name (`named`) is its last few characters and is never cut. */
function TitleParts({
  head,
  tail,
  named,
}: {
  readonly head: string;
  readonly tail: string;
  readonly named: boolean;
}) {
  if (named && tail !== '') {
    return <MiddleEllipsis tail={Array.from(tail).length}>{head + tail}</MiddleEllipsis>;
  }

  return (
    <>
      <span className={styles.head} data-short={head.length < 8 ? '' : undefined}>
        <Text>{head}</Text>
      </span>
      {tail === '' ? null : (
        <span className={styles.tail}>
          <span>
            <Text>{tail}</Text>
          </span>
        </span>
      )}
    </>
  );
}

/** Where a tab is, in the parts of `Identity.cut`: every other one is drawn at any width, and the ones between as far as there is room, an ellipsis standing for what is not. One of a letter or two takes no more room than that. */
function PlaceParts({ parts }: { readonly parts: readonly string[] }) {
  return parts.map((part, i) => {
    if (part === '') {
      return null;
    }

    const text = (
      <Text variant="caption" tone="muted">
        {part}
      </Text>
    );
    if (i % 2 === 0 || part.length < 3) {
      return (
        <span key={i} className={styles.kept} data-tab-place="">
          {text}
        </span>
      );
    }

    // The beginning of a name, which others share too, and which says nothing in a letter or two.
    const shared = part.length > 5 && /(?:^| · )$/u.test(parts[i - 1]);
    return (
      <span key={i} className={styles.gone} data-tab-rest="" data-shared={shared ? '' : undefined}>
        <span className={styles.rest}>{text}</span>
      </span>
    );
  });
}

/**
 * One tab of the strip: a face (32 px, equal width with its neighbours), the page's glyph, its title cut in the middle when it does not fit, the qualifier that tells it from a twin,
 * and a close control that is always there (ch16 S17, S17b). It subscribes to its own slice of the model and renders when that changes: a title changing in another tab does not
 * touch this one. The tab is one tab stop of the strip's roving tablist. The close control is the pointer's: a tablist owns tabs and nothing else (axe: aria-required-children, a button
 * among them is "not allowed"), so the control is hidden from the accessibility tree and out of the tab order, and the keyboard and assistive technology close a tab the ways the tab itself
 * offers: Delete or Backspace on the focused tab (S54), the close chord, and the tab's context menu (S55), which the whole face opens: right click, Control click on a Mac, Shift+F10 or the Menu key.
 * How much of the name the face draws is the window's setting (`useTabLabels`): the title, the name of the resource without its kind, or the glyph alone; the accessible name and the card (the kit's `TabTooltip`, opened by
 * hover and by keyboard focus, placed below the whole face) are the full ones. Kit part it should become: Tab, in TabStrip.
 */
export function Tab({ id, stop, active, prefix, panelId, menu }: TabProps) {
  const store = useTabs();
  const item = useStripItem(store, id);
  const labels = useTabLabels();
  const cuts = useContext(TabCutsContext);
  if (item === undefined) {
    return null;
  }

  const { identity } = item;
  const title = labels === 'short' ? identity.shortTitle : identity.title;
  // A title that says "{name} · {Kind}", whoever made it (the host of a resource's page, a page that publishes its own, a saved tab): the name is cut keeping its end, which tells it from its siblings, and the kind,
  // which the glyph says too, is drawn whole beside a whole name or not at all.
  const [name, kind] = kindOf(title);
  // A tab with a qualifier leaves its kind to the glyph, and a short name is then one part.
  const qualified = identity.qualifier !== '';
  const whole = qualified && splitTitle(name)[1] === '';
  // A resource's own name, which the short label is, keeps the same end.
  const named = !whole && (kind !== '' || title !== identity.title);
  const [head, tail] = whole ? [name, ''] : named ? splitName(name) : splitTitle(name);
  const cut = qualified ? undefined : cuts.get(name);
  const closeLabel = `Close ${identity.title}`;
  return (
    <div
      className={styles.item}
      data-ov-area={active ? 'content' : undefined}
      data-shell-part="tab"
      data-tab-id={id}
      data-active={active ? '' : undefined}
      data-pinned={item.pinned ? '' : undefined}
      data-labels={labels === 'full' ? undefined : labels}
      data-ov-menu-label={`Actions for ${identity.title}`}
      {...menuTrigger(menu, id, 'context')}
      {...hoverCardAnchor()}
    >
      {NEW_FRAME && active ? (
        <span
          className={styles.face}
          data-ov-area="content"
          data-ov-joins="below"
          data-slide-part="ground"
        />
      ) : null}
      <button
        type="button"
        {...pressRepeats('face')}
        role="tab"
        id={tabDomId(prefix, id)}
        className={styles.tab}
        aria-selected={active}
        // The one page region is the selected tab's alone: WebKit reports every tab whose panel holds the focus as selected.
        aria-controls={active ? panelId : undefined}
        aria-keyshortcuts="Delete"
        aria-label={tabName(item)}
        aria-description={item.note}
        tabIndex={stop ? 0 : -1}
        data-tab-id={id}
        data-slide-part="body"
        data-shell-focus={stop ? '' : undefined}
        {...hoverCard(tabCardKey(id))}
        onPointerDown={(event) => {
          // A mouse or a pen selects on the press, as a browser's tabs do; a touch selects on the click, so a swipe still scrolls the strip. Control click on a Mac is a right click: it opens the menu and selects nothing.
          if (
            event.button === 0 &&
            event.pointerType !== 'touch' &&
            !(event.ctrlKey && platformOf(navigator) === 'mac')
          ) {
            if (!active) {
              event.currentTarget.focus({ preventScroll: true });
            }

            store.activate(id);
          }
        }}
        onClick={() => {
          store.activate(id);
        }}
        onDoubleClick={() => {
          store.pin(id, true);
        }}
        onMouseDown={(event) => {
          // Pointerdown already activated the page. Do not let the subsequent mouse
          // default take its keyboard back. Middle clicks must not start autoscroll.
          if (
            event.button === 1 ||
            (event.button === 0 && document.activeElement?.closest('[data-page-layer="shown"]'))
          ) {
            event.preventDefault();
          }
        }}
        onAuxClick={(event) => {
          if (event.button === 1) {
            event.preventDefault();
            store.close(id);
          }
        }}
      >
        <span className={styles.lead}>
          <TabGlyph item={item} />
        </span>
        {item.pinned ? (
          <span className={styles.mark}>
            <Icon name="pin" />
          </span>
        ) : null}
        {labels === 'icon' ? null : (
          <span className={styles.content}>
            <span className={styles.title} data-whole={whole ? '' : undefined} dir="auto">
              {cut !== undefined ? (
                <span className={styles.head}>
                  <Text>
                    <CutParts parts={cut} />
                  </Text>
                </span>
              ) : qualified || kind === '' ? (
                <TitleParts head={head} tail={tail} named={named} />
              ) : (
                <>
                  <span className={styles.name}>
                    <TitleParts head={head} tail={tail} named={named} />
                  </span>
                  <span className={styles.kind}>
                    <Text>{kind}</Text>
                  </span>
                </>
              )}
            </span>
            {!qualified ? null : (
              <span
                className={styles.qualifier}
                data-parts={identity.qualifier.split(' · ').length}
                dir="auto"
              >
                <PlaceParts parts={identity.cut ?? [identity.qualifier]} />
              </span>
            )}
          </span>
        )}
      </button>
      <button
        type="button"
        className={styles.close}
        {...pressRepeats('tab')}
        tabIndex={-1}
        aria-hidden="true"
        data-slide-part="end"
        data-unsaved={item.unsaved ? '' : undefined}
        {...tip(closeLabel)}
        onClick={() => {
          store.close(id);
        }}
      >
        {item.unsaved ? (
          <span className={styles.dot}>
            <Icon name="dot" />
          </span>
        ) : null}
        <Icon name="close" />
      </button>
    </div>
  );
}
