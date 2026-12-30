import { Icon, tip, type IconName } from '@omniviewdev/kit';
import { useRef, type ReactNode, type RefObject } from 'react';
import { LIMITS, type PaletteState, type Run, type RunTone } from '../core/palette';
import styles from './Palette.module.css';

// The status band (ch16 S72): a reserved 24 px for a settled source that did not answer, answered in part or was limited, with a named Retry where retry helps. More than three
// runs fold into a `+N` that shows the Sources list in place of the results.
// No Ready, no collapsed details. Kit part it should become: a link that is a button (the kit's `Link` is an anchor that opens a route).

const GLYPHS: Readonly<Record<RunTone, IconName>> = {
  error: 'status-error',
  warning: 'status-warning',
  info: 'status-info',
};

type FrameKey = Pick<PaletteState, 'frameRevision' | 'frameCurrent'>;

type LinkButtonProps = {
  readonly children: string;
  readonly frame: FrameKey;
  readonly label?: string | undefined;
  readonly disabled?: boolean | undefined;
  readonly onPress: () => void;
};

/** A button drawn as a link, 16 px high with the 24 px of the band as its hit area (A20). A Tab stop, as every control is (decision A14). */
function LinkButton({ children, frame, label, disabled = false, onPress }: LinkButtonProps) {
  const pointer = useRef<FrameKey | undefined>(undefined);
  const space = useRef<FrameKey | undefined>(undefined);
  const release = (press: RefObject<FrameKey | undefined>): boolean => {
    const began = press.current;
    press.current = undefined;
    return (
      began?.frameRevision === frame.frameRevision && began.frameCurrent === frame.frameCurrent
    );
  };

  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.linkButton}
      aria-label={label}
      aria-disabled={disabled ? true : undefined}
      onPointerDown={(event) => {
        pointer.current = event.button === 0 ? frame : undefined;
      }}
      onPointerCancel={() => {
        pointer.current = undefined;
      }}
      onKeyDown={(event) => {
        if (event.key === ' ' && !event.repeat) {
          space.current = frame;
        }
      }}
      onKeyUp={(event) => {
        // Space clicks on keyup, after the query or its result may have changed.
        if (event.key === ' ' && !release(space)) {
          event.preventDefault();
        }
      }}
      onBlur={() => {
        space.current = undefined;
      }}
      onClick={(event) => {
        // Keyboard and assistive clicks have no pointer press to match.
        if (event.detail !== 0 && !release(pointer)) {
          return;
        }

        if (!disabled) {
          onPress();
        }
      }}
    >
      {children}
    </button>
  );
}

/** A state, as the band draws it: the glyph of its meaning and its words, 12/16. */
function Mark({ glyph, children }: { readonly glyph: IconName; readonly children: ReactNode }) {
  return (
    <span className={styles.mark}>
      <Icon name={glyph} />
      <span className={styles.markLabel}>{children}</span>
    </span>
  );
}

type BandProps = {
  readonly state: PaletteState;
  readonly onRetry: (source: string) => void;
  readonly onSources: () => void;
  readonly onResults: () => void;
};

export function Band({ state, onRetry, onSources, onResults }: BandProps) {
  const { runs, folded, frameCurrent, frameRevision, view, waiting } = state;
  const frame = { frameRevision, frameCurrent };
  return (
    <div className={styles.band} data-palette-part="band">
      {view === 'sources' ? (
        <LinkButton frame={frame} onPress={onResults}>
          Back to results
        </LinkButton>
      ) : (
        <>
          {runs.slice(0, LIMITS.runs).map((run) => (
            <RunView key={run.id} run={run} frame={frame} onRetry={onRetry} />
          ))}
          {folded > 0 ? (
            <LinkButton
              frame={frame}
              label={`+${String(folded)} more, show all ${String(runs.length)} sources`}
              onPress={onSources}
            >
              {`+${String(folded)}`}
            </LinkButton>
          ) : null}
          {/* Last, so that nothing moves when it goes. */}
          {waiting === '' ? null : (
            <span className={styles.waiting} data-palette-part="waiting">
              {waiting}
            </span>
          )}
        </>
      )}
    </div>
  );
}

function RunView({
  run,
  frame,
  onRetry,
}: {
  readonly run: Run;
  readonly frame: FrameKey;
  readonly onRetry: (source: string) => void;
}) {
  return (
    <span className={styles.run} data-palette-part="run" {...tip(run.message)}>
      <Mark glyph={GLYPHS[run.tone]}>{run.label}</Mark>
      {run.retry ? (
        <LinkButton
          frame={frame}
          label={`Retry ${run.name}`}
          disabled={!frame.frameCurrent}
          onPress={() => {
            onRetry(run.id);
          }}
        >
          Retry
        </LinkButton>
      ) : null}
    </span>
  );
}
