import {
  Fragment,
  cloneElement,
  useContext,
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactElement,
} from 'react';
import { flushSync } from 'react-dom';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf } from '../../shared/visualRef';
import type { LogFeedDimension, LogFeedSource } from '../../log/types';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';
import type { PagedPicker, PagedPickerProps } from '../PagedPicker';
import { ResourceGlyph } from '../ResourceGlyph';
import { RovingGroup } from '../RovingGroup';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import { chipWidth, nextMode, rowWidth, type Mode } from './fit';
import { markOf } from './marks';
import { canvasContext, measureText } from './measure';
import { SourceTagsContext, tagsOf } from './tags';
import styles from './SourceChips.module.css';

/** How long after the last press the strip reports what the reader turned on and off, in ms. */
const DEBOUNCE = 300;
const NO_PRESSES: ReadonlyMap<string, boolean> = new Map();

/**
 * What the reader turned on and what the reader turned off, by the id of the source: the sources whose state is not what the caller said it was. A report that is the "Show only this" or the "Show all" of a chip's menu says
 * so in `action`, which a caller that turns the reports into a choice needs: one source on and every other off is not always "only this" (it may be the net of presses that left one source on, and the sources that join
 * later are another matter), and every source on is not always "all". A press, or a burst of presses, says nothing.
 */
export type SourceChipsChange = {
  readonly on: readonly string[];
  readonly off: readonly string[];
  readonly action?: 'only' | 'all' | undefined;
};

export type SourceChipsProps = {
  /** What the group of chips is called ("Sources"): its accessible name. */
  readonly label: string;
  /** The sources the strip shows, as the feed lists them: the name, the values of the dimensions, the state and the producer's last word about it (why it waits, why it failed). */
  readonly sources: readonly LogFeedSource[];
  /** The keys the sources vary by, in order, as the feed declares them. */
  readonly dimensions?: readonly LogFeedDimension[] | undefined;
  /** The ids of the sources that are on: their chips are pressed. The caller owns it. */
  readonly shown: ReadonlySet<string>;
  /**
   * The reader turned sources on or off. A press is on the screen at once and is reported 300 ms after the last press, as the net change of the burst (a source pressed twice is as it was and is not reported); "Show
   * only this" and "Show all" report at once, and take back the presses that were waiting. The caller answers by changing `shown`, and MUST update it at once, in the same call (the chips drop what they showed
   * of the reader's presses when they report): a caller that waits for the round trip to a producer shows the chips flipping back until the answer comes. Until `shown` changes, the chips show what the reader asked.
   */
  readonly onShownChange: (change: SourceChipsChange) => void;
  /**
   * The picker that the summary button opens when the chips do not fit, and says what that is ("20 of 340 sources"): a `PagedPicker`, whose `trigger` is the summary's text. While it is open the strip does not
   * go back to the chips.
   */
  readonly picker: ReactElement<PagedPickerProps, typeof PagedPicker>;
  /** What a chip's menu has after "Show only this" and "Show all": the entries for this source (retry it, open what it is of). */
  readonly menuItems?: ((source: LogFeedSource) => readonly MenuItem[]) | undefined;
  /**
   * How many sources the producer has in all, when the listing may hold only some of them: a catalog of more than 50 sources lists only the ones that are selected, so the listing is part of the catalog. The chips are
   * the whole catalog, and show only when the listing is all of it (`total` absent, or no more than the sources listed); a listing that is part of the catalog is the summary, whatever room there is, because the picker
   * is the way to the rest. A catalog of one source has no strip.
   */
  readonly total?: number | undefined;
  /**
   * The listing is only part of the catalog, and the producer does not say how many sources it has in all (a catalog that is paged by its provider may not know): the strip is the summary button whatever room there is,
   * and is drawn for one source or none, since the picker is the way to the rest. It is the `total` that is bigger than the listing, for a producer that has no total to say. It wins over `total`.
   */
  readonly partial?: boolean | undefined;
} & DataAttributes;

/** What a source is called when the view has no words for it: its name, else its id. */
const nameOf = (source: LogFeedSource): string =>
  source.label === undefined || source.label === '' ? source.id : source.label;

/**
 * The strip of sources of a log, for the `sources` slot of its filter row: one chip for each source while they all fit the box they are in, and one summary button that opens a picker when they do not, or when the
 * listing is only part of the catalog (`total`, `partial`).
 *
 * The box never sizes from its content (`flex: 1 1 0; min-width: 0; overflow: hidden`): the row's other controls never move for a chip. One ResizeObserver watches it while the chips can be drawn, and its report is the
 * only way the strip learns the box's width: nothing of the page is read in a commit (a read there makes the engine lay the page out in the middle of it). The width of each chip is its text, measured once from a canvas in the
 * font the chips are drawn in, plus what the chip draws round it, and at most 240 px. The chips show while they fit and the summary when they do not, and come back only when they fit with 24 px to spare; the focus stays on
 * the strip across the switch. The chips are one roving group (one Tab stop, the arrows, Home and End) of toggle buttons (`aria-pressed`); each has the hue and the words its source has in the
 * Source column of the log (the view's own registry, so a chip and a row agree), a glyph for a state worth one with the words in its tooltip and its description (never colour alone), and a menu (a right press, or Shift+F10).
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Filters
 * @icon network
 */
export function SourceChips({
  label,
  sources,
  dimensions,
  shown,
  total,
  partial,
  onShownChange,
  picker,
  menuItems,
  ...rest
}: SourceChipsProps) {
  const box = useRef<HTMLDivElement>(null);
  const probe = useRef<HTMLSpanElement>(null);
  const id = useId();
  const viewTags = useContext(SourceTagsContext);
  const { tags, words } = viewTags ?? tagsOf(sources, dimensions);
  const [canvas] = useState(() => canvasContext(document));

  const [mode, setMode] = useState<Mode>('chips');
  /** The mode the focus was handed to: the strip had the focus when it changed to it, and the control that is drawn now takes it. */
  const [handedTo, setHandedTo] = useState<Mode>();
  /** What was read of the page: the box's width, and the font the chips are drawn in (the probe has the chips' text rules). Nothing is read in a render, or in a commit: only the observer's report reads it. */
  const [look, setLook] = useState({ width: 0, font: '' });
  const [pickerOpen, setPickerOpen] = useState(false);
  const [pending, setPending] = useState<ReadonlyMap<string, boolean>>(NO_PRESSES);
  /** What the strip needs of the latest render when a timer or a menu asks: the sources shown, who to tell, and what the reader pressed since the last report. */
  const latest = useRef({ shown, onShownChange, sources, pending: NO_PRESSES });
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);

  // The strip is for a catalog of more than one source, and its listing is all of the catalog unless the producer says the catalog is bigger (or says it is part of one it cannot count).
  const whole = partial !== true && (total === undefined || total <= sources.length);
  const present = partial === true || Math.max(total ?? 0, sources.length) > 1;
  const texts = useMemo(
    () =>
      sources.map((source) => tags.get(source.id)?.text ?? words.get(source.id) ?? nameOf(source)),
    [sources, tags, words],
  );

  // How wide the chips need to be: each text measured once from a canvas in the font they are drawn in, and what a chip draws round it. A box that has not been measured has no width, and nothing is decided for it; a listing that
  // is part of the catalog is never the chips, so nothing is measured for it.
  const needed =
    look.width === 0 || !whole
      ? 0
      : rowWidth(
          sources.map((source, index) =>
            chipWidth(
              measureText(canvas, look.font, texts[index] ?? ''),
              markOf(source.state) !== undefined,
              source.visual !== undefined,
            ),
          ),
        );

  // The chips while they fit, the summary when they do not (and when the listing is part of the catalog), and the chips back with 24 px to spare. A picker that is open stays: it is the summary's. The focus is told before
  // the change, and handed on after it.
  const next = pickerOpen ? mode : whole ? nextMode(mode, needed, look.width) : 'summary';
  if (next !== mode) {
    setMode(next);
    setHandedTo(
      document.activeElement?.closest(`[data-ov-chips="${id}"]`) == null ? undefined : next,
    );
  }

  const read = useEffectEvent(() => {
    const element = box.current;
    const sample = probe.current;
    const view = element?.ownerDocument.defaultView;
    if (element === null || sample === null || view === null || view === undefined) {
      return;
    }

    const face = view.getComputedStyle(sample);
    const font = `${face.fontWeight} ${face.fontSize} ${face.fontFamily}`;
    const width = element.clientWidth;
    setLook((previous) =>
      previous.width === width && previous.font === font ? previous : { width, font },
    );
  });

  // What the page says (the box's width, the font the chips are drawn in) is read when the one observer reports the box: an engine does that after it laid the page out and before it paints, when it starts to watch a box
  // that has a size and again for every change of it, and a read there asks it for nothing. A read in the commit that draws the strip (a layout effect) makes the engine lay the page out in the middle of the commit, which is a
  // layout more than the frame needs when anything else changes the page before the frame's own layout: the second source of a log is listed in one commit and read by the view in the next, in one frame, and the strip is
  // drawn in the first. The report is drawn before the engine paints (`flushSync`), so the first frame has the mode the box calls for. The chips need the width only while they can be drawn: a listing that is part of the
  // catalog is the summary whatever room there is, and nothing is watched for it. A change of the width is the one thing that moves the line between the chips and the summary that no render tells.
  useEffect(() => {
    const element = box.current;
    if (!present || !whole || element === null || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(() => {
      flushSync(() => {
        read();
      });
    });
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [present, whole]);

  useLayoutEffect(() => {
    const element = box.current;
    if (handedTo !== mode || element === null) {
      return;
    }

    const control =
      mode === 'summary'
        ? element.querySelector<HTMLElement>('button[aria-haspopup="dialog"]')
        : (element.querySelector<HTMLElement>('[data-ov-roving] [tabindex="0"]') ??
          element.querySelector<HTMLElement>('[data-ov-roving] button'));
    control?.focus({ preventScroll: true });
  }, [mode, handedTo]);

  useLayoutEffect(() => {
    latest.current.shown = shown;
    latest.current.onShownChange = onShownChange;
    latest.current.sources = sources;
  });

  const settle = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
    latest.current.pending = NO_PRESSES;
    setPending(NO_PRESSES);
  };

  const report = (change: SourceChipsChange) => {
    if (change.on.length > 0 || change.off.length > 0) {
      latest.current.onShownChange(change);
    }
  };

  const flush = () => {
    const { shown: base, pending: pressed } = latest.current;
    const on: string[] = [];
    const off: string[] = [];
    for (const [id, want] of pressed) {
      if (want && !base.has(id)) {
        on.push(id);
      } else if (!want && base.has(id)) {
        off.push(id);
      }
    }

    settle();
    report({ on, off });
  };

  // A view that is hidden (React's `Activity`) releases its effects, and the timer of the burst with them, while the presses it had not reported stay in the state: the chips still show them, so they are reported, after a
  // new pause, when the effects come back. A strip that is taken away for good reports nothing.
  const resume = useEffectEvent(() => {
    if (latest.current.pending.size > 0) {
      timer.current = setTimeout(flush, DEBOUNCE);
    }
  });
  useEffect(() => {
    resume();
    return () => {
      clearTimeout(timer.current);
    };
  }, []);

  const press = (id: string) => {
    const was = latest.current.pending.get(id) ?? latest.current.shown.has(id);
    const next = new Map(latest.current.pending).set(id, !was);
    latest.current.pending = next;
    setPending(next);
    clearTimeout(timer.current);
    timer.current = setTimeout(flush, DEBOUNCE);
  };

  const showOnly = (id: string) => {
    const { shown: base } = latest.current;
    settle();
    report({
      on: base.has(id) ? [] : [id],
      off: [...base].filter((other) => other !== id),
      action: 'only',
    });
  };

  const showAll = () => {
    const { shown: base, sources: listed } = latest.current;
    settle();
    report({
      on: listed
        .filter((source) => source.state !== 'removed' && !base.has(source.id))
        .map((source) => source.id),
      off: [],
      action: 'all',
    });
  };

  const menu = useMenu((key) => {
    const found = sources.find((source) => source.id === key);
    if (found === undefined) {
      return null;
    }

    const only = shown.size === 1 && shown.has(found.id);
    const all = sources.every((source) => source.state === 'removed' || shown.has(source.id));
    const own: readonly MenuItem[] = [
      {
        kind: 'action',
        id: 'only',
        label: 'Show only this',
        disabled: only ? 'It is the only source shown' : undefined,
        onSelect: () => {
          showOnly(found.id);
        },
      },
      {
        kind: 'action',
        id: 'all',
        label: 'Show all',
        disabled: all ? 'Every source is shown' : undefined,
        onSelect: showAll,
      },
    ];
    const more = menuItems?.(found) ?? [];
    return more.length === 0 ? own : [...own, { kind: 'separator', id: 'more' }, ...more];
  });

  if (!present) {
    return null;
  }

  return (
    <div
      {...dataAttributes(rest)}
      ref={box}
      className={styles.box}
      data-ov-part="source-chips"
      data-ov-chips={id}
      data-ov-mode={mode}
    >
      {mode === 'chips' ? (
        <RovingGroup label={label} kind="row" gap={4} align="center">
          {sources.map((source, index) => {
            const mark = markOf(source.state);
            const said =
              mark === undefined
                ? undefined
                : source.message === undefined || source.message === ''
                  ? mark.word
                  : `${mark.word}: ${source.message}`;
            const name = nameOf(source);
            const describedBy = `${id}-${String(index)}`;
            return (
              <Fragment key={source.id}>
                <button
                  {...menuTrigger(menu, source.id, 'context')}
                  {...dataAttributes(tip(said === undefined ? name : `${name}\n${said}`))}
                  type="button"
                  tabIndex={0}
                  className={styles.chip}
                  data-ov-hue={tags.get(source.id)?.hue}
                  data-ov-state={source.state}
                  aria-pressed={pending.get(source.id) ?? shown.has(source.id)}
                  aria-describedby={said === undefined ? undefined : describedBy}
                  onClick={() => {
                    press(source.id);
                  }}
                >
                  {source.visual === undefined ? null : (
                    <span className={styles.glyph} aria-hidden="true">
                      <ResourceGlyph
                        visual={source.visual.visual}
                        type={source.visual.type}
                        fallback={fallbackOf(source.visual)}
                        marked={source.visual.marked}
                        size={16}
                      />
                    </span>
                  )}
                  <span className={styles.text}>{texts[index]}</span>
                  {mark === undefined ? null : (
                    <span
                      className={statusPaintClass(styles.mark, mark.role)}
                      data-ov-role={mark.role}
                      aria-hidden="true"
                    >
                      <StatusGlyph role={mark.role} queued={mark.queued} />
                    </span>
                  )}
                </button>
                {said === undefined ? null : (
                  <span id={describedBy} hidden>
                    {said}
                  </span>
                )}
              </Fragment>
            );
          })}
        </RovingGroup>
      ) : (
        cloneElement(picker, {
          onOpenChange: (open: boolean) => {
            setPickerOpen(open);
            picker.props.onOpenChange?.(open);
          },
        })
      )}
      <span ref={probe} className={styles.probe} aria-hidden="true" />
    </div>
  );
}
