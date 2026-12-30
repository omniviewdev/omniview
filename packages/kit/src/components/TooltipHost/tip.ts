/** The attribute a trigger carries for the host: the plain text of its tip. */
export const TIP_ATTRIBUTE = 'data-ov-tip';
/*
 * A focusable tooltip target: text or a mark that is no control, made a Tab stop so that a keyboard reads its tip, carries `data-ov-tip-target` beside
 * `tabIndex={0}` and its tip, and draws the focus ring as a control does. The layout lint accepts no other Tab stop of this kind.
 */
/** `"0"` on a trigger that opens at once, with no delay (the mock's `data-tooltip-delay`). */
export const TIP_DELAY_ATTRIBUTE = 'data-ov-tip-delay';
/** The chord of a trigger whose tip has a shortcut line, as displayed (`⌘↵`): the tip's second and last line. The tooltip draws it as a key, and it is the one second line a tip may have. */
export const TIP_SHORTCUT_ATTRIBUTE = 'data-ov-tip-shortcut';
/** On an element whose text may be cut: a marker. The tip is its full text, shown only while the text is cut (see `data-ov-full`). */
export const CLIP_ATTRIBUTE = 'data-ov-clip';
/**
 * On a row that a link covers: the pointer reaches the link and never the parts under it, so the row's tip also says each part of it that is cut, however short its text.
 */
export const COVERS_ATTRIBUTE = 'data-ov-tip-covers';
/** The full text of a clipping element, when the element does not hold it as its own text. */
export const FULL_ATTRIBUTE = 'data-ov-full';

/** The marker of a part that holds a value the page keeps only while it is asked for (`SensitiveValue`): the tooltip says nothing from the text of an element that holds the part or is inside it. */
export const SENSITIVE_ATTRIBUTE = 'data-ov-sensitive';

/**
 * The side the host should put the tip on, when it has room there. Set it on a trigger, or once on a group that holds the triggers
 * (a rail, a column of tools): the group's triggers all inherit it. A column of controls wants its tips beside it, never below: the
 * pointer travels the column, and a tip below stands in its path. A vertical toolbar gets that by itself; name a side for what that
 * rule cannot see.
 */
export const TIP_SIDE_ATTRIBUTE = 'data-ov-tip-side';

/** One of the four sides the host places a tip on. */
export type TipSide = 'bottom' | 'top' | 'right' | 'left';

export type TipOptions = {
  /** `0`: open at once instead of after 500 ms, for a control whose name is all it has (a rail tool). The one delay a trigger may ask for. */
  readonly delay?: 0;
  /** The chord that does what the trigger does, as the platform writes it (`⌘↵`): the second line of the tip, drawn as a key. A tip is a name; this is the one thing a second line may be. */
  readonly shortcut?: string;
  /** Put the tip on this side when it has room there, before the default order (below, above, right, left). */
  readonly side?: TipSide;
};

/** The data attributes of a tip: spread them on a trigger, or on a part, whose only pass-through is `data-*`. */
export type TipAttributes = {
  readonly 'data-ov-tip'?: string;
  readonly 'data-ov-tip-delay'?: '0';
  readonly 'data-ov-tip-side'?: TipSide;
  readonly 'data-ov-tip-shortcut'?: string;
};

/**
 * The tooltip of a trigger, as attributes for the one `TooltipHost` of the window to read: `<IconButton {...tip('Refresh list')} />`.
 * Plain text, newlines kept (they are lines in the tooltip); a blank text has no tip. No `title` is ever set: the host is the single
 * owner of a trigger's tooltip (design 12 section 4, 14 P1, 15 L4). A tip is a name of a few words; its one second line is a `shortcut`.
 *
 * A tip repeats what the trigger already says elsewhere and never alone carries a fact: an icon button's tip is its name, a reason is also
 * printed beside the control, an absolute time is also in the inspector (design 13 R2, 14 I2, P2).
 */
export function tip(text: string | undefined, options: TipOptions = {}): TipAttributes {
  if (typeof text !== 'string' || text.trim() === '') {
    return {};
  }

  const chord = options.shortcut?.trim() ?? '';
  return {
    [TIP_ATTRIBUTE]: chord === '' ? text : `${text}\n${chord}`,
    ...(options.delay === 0 ? { [TIP_DELAY_ATTRIBUTE]: '0' as const } : {}),
    ...(chord === '' ? {} : { [TIP_SHORTCUT_ATTRIBUTE]: chord }),
    ...(options.side === undefined ? {} : { [TIP_SIDE_ATTRIBUTE]: options.side }),
  };
}
