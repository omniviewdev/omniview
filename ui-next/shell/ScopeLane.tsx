import { Icon, ScopePicker, StatusMark, Text, tip, useScopePicker } from '@omniviewdev/kit';
import { useEffect, useId, useRef } from 'react';
import type { ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';
import type { ShellLaneFace, ShellScopePicker } from './registration';
import { restoreFocus } from './palette/focus';
import styles from './ScopeLane.module.css';

type ScopeLaneProps = {
  readonly label: string;
  readonly faces: readonly ShellLaneFace[] | undefined;
};

/** What a face says, drawn: its glyph, and what it is (read, never drawn) with its value. */
function Inside({ face }: { readonly face: ShellScopeFace }) {
  return (
    <>
      <span className={styles.glyph}>
        <Icon name={face.icon} />
      </span>
      <span className={styles.value}>
        <span className={styles.what}>{`${face.label}: `}</span>
        <Text>{face.text}</Text>
      </span>
    </>
  );
}

/** Navigation can replace the entire lane. Find the replacement face before falling back to the page. */
function focusAfterPicker(anchor: HTMLElement): void {
  const label = anchor.dataset.scopeFace;
  if (!anchor.isConnected && label !== undefined) {
    for (const face of anchor.ownerDocument.querySelectorAll<HTMLElement>('[data-shell-part="scopeFace"][aria-haspopup="listbox"]')) {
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
function PickerFace({ face, picker, cue, cueId }: { readonly face: ShellLaneFace; readonly picker: ShellScopePicker; readonly cue: string; readonly cueId: string | undefined }) {
  const { triggerProps, popupProps, show } = useScopePicker(picker, picker.onOpen);
  const trigger = useRef<HTMLButtonElement>(null);
  const { asked } = picker;
  useEffect(() => asked?.(() => {
    if (trigger.current) {
      show(trigger.current);
    }
  }), [asked, show]);

  // The state of the choice the face says, when it is not a good one: a connection that does not answer is said where the person looks, not only in the list behind the chevron. A good state says nothing, as a tab with nothing to report does.
  const shown = picker.options.find((option) => option.id === picker.current && option.state.role !== 'healthy' && option.state.role !== 'info' && option.state.role !== 'running');
  const state = shown?.state;

  return (
    <>
      <button
        ref={trigger}
        type="button"
        tabIndex={0}
        className={styles.control}
        aria-label={state === undefined ? `${face.label}: ${face.text}` : `${face.label}: ${face.text}, ${state.word}`}
        {...triggerProps}
        aria-describedby={cueId}
        data-shell-part="scopeFace"
        data-scope-face={face.label}
        {...tip(withCue(shown === undefined ? face.text : `${face.text}: ${state?.word ?? ''}${shown.reason === undefined || shown.reason === '' ? '' : `. ${shown.reason}`}`, cue))}
      >
        <Inside face={face} />
        {/* Mounted before the state changes, so that a change is announced: a region that appears with its text is not reliably read. */}
        <span className={styles.what} aria-live="polite" data-shell-part="scopeFaceLive">
          {state === undefined ? '' : `${face.text}: ${state.word}`}
        </span>
        {state === undefined ? null : <StatusMark role={state.role} data-shell-part="scopeFaceState" data-scope-state={state.word} />}
        <span className={styles.chevron}>
          <Icon name="chevron-down" size={12} />
        </span>
      </button>
      {popupProps === null ? null : <ScopePicker {...popupProps} onFocusLost={focusAfterPicker} />}
    </>
  );
}

/** One muted line after a face, in the plugin's words: what the choice does not do on this page. It is drawn whole or not at all (ScopeLane.module.css, `.cue`): the tip of its face says it. A face that is text is read with it, in the markup's order; a button that takes the focus is described by it (`aria-describedby`), so it is read with the face. */
function Cue({ id, text }: { readonly id: string; readonly text: string }) {
  return (
    <span id={id} className={styles.cue} data-shell-part="scopeCue">
      {text}
    </span>
  );
}

/** A face, and its cue after it. */
function LaneFace({ face }: { readonly face: ShellLaneFace }) {
  const cueId = useId();
  const { picker, cue = '' } = face;
  const cued = cue !== '';
  return (
    <>
      {picker === undefined ? (
        <span className={styles.face} data-shell-part="scopeFace" {...tip(withCue(face.text, cue))}>
          <Inside face={face} />
        </span>
      ) : (
        <PickerFace face={face} picker={picker} cue={cue} cueId={cued ? cueId : undefined} />
      )}
      {cued ? <Cue id={cueId} text={cue} /> : null}
    </>
  );
}

/**
 * The scope the page is read in: each face is a glyph, what it is (read, not drawn) and its value. A face is text, unless the host made it a control and gave it a picker (HM1): then it is a button that opens the list of what it
 * can say instead, with a chevron. Kit part it should become: ScopeLane.
 */
export function ScopeLane({ label, faces }: ScopeLaneProps) {
  if (faces === undefined || faces.length === 0) {
    return null;
  }

  // One track for each face and each cue, in the order they are drawn (ScopeLane.module.css, `.lane`).
  const columns = faces.map(({ cue }) => (cue !== undefined && cue !== '' ? 'var(--_face) var(--_cue)' : 'var(--_face)')).join(' ');
  return (
    <div className={styles.lane} style={{ '--_columns': columns }} role="group" aria-label={label} data-shell-part="lane">
      {faces.map((face) => (
        <LaneFace key={face.label} face={face} />
      ))}
    </div>
  );
}
