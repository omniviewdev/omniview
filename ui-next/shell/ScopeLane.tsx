import {
  Avatar,
  Icon,
  ScopePicker,
  StatusMark,
  tip,
  useMenu,
  useScopePicker,
} from '@omniviewdev/kit';
import { useEffect, useId, useRef } from 'react';
import type { ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';
import { CutName } from './CutName';
import type { ShellLaneFace, ShellScopePicker } from './registration';
import { restoreFocus } from './palette/focus';
import styles from './ScopeLane.module.css';

type ScopeLaneProps = {
  readonly label: string;
  readonly faces: readonly ShellLaneFace[] | undefined;
};

/** What a face says, drawn: its glyph, and what it is (read, never drawn) with its value. */
function Inside({
  face,
  text = face.text,
}: {
  readonly face: ShellScopeFace;
  readonly text?: string;
}) {
  return (
    <>
      <span className={styles.glyph}>
        {face.identity === undefined ? (
          <Icon name={face.icon} />
        ) : (
          <Avatar identity={face.identity} size={16} />
        )}
      </span>
      <span className={styles.value}>
        <span className={styles.what}>{`${face.label}: `}</span>
        <CutName text={text} />
      </span>
    </>
  );
}

/** Navigation can replace the entire lane. Find the replacement face before falling back to the page. */
function focusAfterPicker(anchor: HTMLElement): void {
  const label = anchor.dataset.scopeFace;
  if (!anchor.isConnected && label !== undefined) {
    for (const face of anchor.ownerDocument.querySelectorAll<HTMLElement>(
      '[data-shell-part="scopeFace"][aria-haspopup="listbox"]',
    )) {
      if (face.dataset.scopeFace === label) {
        restoreFocus({ element: face });
        return;
      }
    }
  }

  restoreFocus({ element: null });
}

/** The tip of a face says its cue too, on a line of its own: the lane may have no room to draw it. */
const withCue = (said: string, cue: string): string => (cue === '' ? said : `${said}\n${cue}`);

/** A native button with the scope value and the glyph of its status, opening the shared picker. The word of the status is in the button's name, its tip and the live region, and is never drawn: the lane has no room for it. */
function PickerFace({
  face,
  picker,
  cue,
  cueId,
}: {
  readonly face: ShellLaneFace;
  readonly picker: ShellScopePicker;
  readonly cue: string;
  readonly cueId: string | undefined;
}) {
  const { triggerProps, popupProps, show } = useScopePicker(picker, picker.onOpen);
  const trigger = useRef<HTMLButtonElement>(null);
  const { asked, itemsOf } = picker;
  const close = popupProps?.onClose;
  /** Does what an item of the picker does, by its menu or by a line of the list. What that opens, in this commit or later, gives the focus back to what has it then: not to a field that goes with the picker. */
  const leaving = (act: () => void): void => {
    trigger.current?.focus({ preventScroll: true });
    close?.();
    act();
  };
  const menu = useMenu((id) =>
    id === undefined
      ? undefined
      : itemsOf?.(id).map((item) =>
          item.kind === 'action'
            ? {
                ...item,
                onSelect: () => {
                  leaving(item.onSelect);
                },
              }
            : item,
        ),
  );
  useEffect(
    () =>
      asked?.(() => {
        if (trigger.current) {
          show(trigger.current);
        }
      }),
    [asked, show],
  );

  // The state of the choice the face says, when it is not a good one: a connection that does not answer is said where the person looks, not only in the list behind the chevron. A good state says nothing, as a tab with nothing to report does.
  const shown = picker.options.find(
    (option) =>
      option.id === picker.current &&
      option.state.role !== 'healthy' &&
      option.state.role !== 'info' &&
      option.state.role !== 'running',
  );
  // A choice the page waits for is said before the state: the page is still where it was, and is about to change.
  const { pending, current, onChoose } = picker;
  const waits = pending === undefined ? undefined : `Connecting to ${pending.label}`;
  const next = picker.options.find((option) => option.id === pending?.id);
  const state =
    pending === undefined
      ? shown?.state
      : { role: 'progress' as const, word: `connecting to ${pending.label}` };
  // Its row is the one marked, so the one the page is in is a choice again: it takes the other back.
  const marked =
    pending === undefined || picker.many !== undefined
      ? picker
      : {
          ...picker,
          current: pending.id,
          onChoose: (id: string) => {
            onChoose?.(id);
            if (id === current) {
              popupProps?.onClose();
            }
          },
        };
  const list =
    marked.actions === undefined
      ? marked
      : {
          ...marked,
          actions: marked.actions.map((action) => ({
            ...action,
            onSelect: () => {
              leaving(action.onSelect);
            },
          })),
        };
  const reason = pending === undefined && shown?.reason ? `. ${shown.reason}` : '';

  return (
    <>
      <button
        ref={trigger}
        type="button"
        tabIndex={0}
        className={styles.control}
        aria-label={
          state === undefined
            ? `${face.label}: ${face.text}`
            : `${face.label}: ${face.text}, ${state.word}`
        }
        {...triggerProps}
        aria-describedby={cueId}
        data-shell-part="scopeFace"
        data-scope-face={face.label}
        data-role={face.role}
        {...tip(
          withCue(state === undefined ? face.text : `${face.text}: ${state.word}${reason}`, cue),
        )}
      >
        <Inside
          face={pending === undefined ? face : { ...face, identity: next?.identity }}
          text={waits}
        />
        {/* Mounted before the state changes, so that a change is announced: a region that appears with its text is not reliably read. */}
        <span className={styles.what} aria-live="polite" data-shell-part="scopeFaceLive">
          {waits ?? (state === undefined ? '' : `${face.text}: ${state.word}`)}
        </span>
        {state === undefined ? null : (
          <StatusMark
            role={state.role}
            data-shell-part="scopeFaceState"
            data-scope-state={state.word}
          />
        )}
        <span className={styles.chevron}>
          <Icon name="chevron-down" size={12} />
        </span>
      </button>
      {popupProps === null ? null : (
        <ScopePicker
          {...popupProps}
          picker={list}
          menu={itemsOf === undefined ? undefined : menu}
          onFocusLost={focusAfterPicker}
        />
      )}
    </>
  );
}

/** One muted line after the faces, in the plugin's words: what the choice does not do on this page. It is drawn whole or not at all (ScopeLane.module.css, `.cue`): the tip of its face says it. A face that is text is read with it, in the markup's order; a button that takes the focus is described by it (`aria-describedby`), so it is read with the face. */
function Cue({ id, text }: { readonly id: string; readonly text: string }) {
  return (
    <span id={id} className={styles.cue} data-shell-part="scopeCue">
      {text}
    </span>
  );
}

/** A face, text or a control. `cueId` is the element of its cue, where it has one. */
function LaneFace({ face, cueId }: { readonly face: ShellLaneFace; readonly cueId: string }) {
  const { picker, cue = '' } = face;
  return picker === undefined ? (
    <span
      className={styles.face}
      data-shell-part="scopeFace"
      data-role={face.role}
      {...tip(withCue(face.text, cue))}
    >
      <Inside face={face} />
    </span>
  ) : (
    <PickerFace face={face} picker={picker} cue={cue} cueId={cue === '' ? undefined : cueId} />
  );
}

/**
 * The scope the page is read in: each face is a glyph, what it is (read, not drawn) and its value. A face is text, unless the host made it a control and gave it a picker (HM1): then it is a button that opens the list of what it
 * can say instead, with a chevron. The cues of the faces follow them all. Kit part it should become: ScopeLane.
 */
export function ScopeLane({ label, faces }: ScopeLaneProps) {
  const id = useId();
  if (faces === undefined || faces.length === 0) {
    return null;
  }

  return (
    <div className={styles.lane} role="group" aria-label={label} data-shell-part="lane">
      <div className={styles.faces}>
        {faces.map((face, index) => (
          <LaneFace key={face.label} face={face} cueId={`${id}${String(index)}`} />
        ))}
      </div>
      {faces.map(({ label: of, cue = '' }, index) =>
        cue === '' ? null : <Cue key={of} id={`${id}${String(index)}`} text={cue} />,
      )}
    </div>
  );
}
