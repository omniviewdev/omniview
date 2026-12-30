import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { PopoverPanel } from '../Popover/Popover';
import type { MatrixMark } from './Matrix';
import styles from './Matrix.module.css';

type Mode = 'hover' | 'focus' | 'content' | 'pinned';
type Props = {
  readonly mark: MatrixMark;
  readonly details: NonNullable<MatrixMark['details'] | MatrixMark['detailContent']>;
  readonly children: ReactNode;
};

/** A preview does not steal focus. A press pins it and takes focus inside for keyboard scrolling. Only an open mark mounts a panel or reads the values. */
export function MarkDetails({ mark, details, children }: Props) {
  const [mode, setMode] = useState<Mode>();
  const anchor = useRef<HTMLButtonElement>(null);
  const leaveTimer = useRef<number | undefined>(undefined);
  const panelId = useId();
  const open = mode !== undefined;
  const cancelLeave = () => {
    clearTimeout(leaveTimer.current);
  };

  const close = (restoreFocus: boolean) => {
    cancelLeave();
    if (restoreFocus) {
      anchor.current?.focus({ preventScroll: true });
    }

    setMode(undefined);
  };

  const leave = () => {
    if (mode !== 'hover') {
      return;
    }

    cancelLeave();
    // Leave time to cross the gap between the mark and the floating panel, including when the panel flips above it.
    leaveTimer.current = window.setTimeout(() => {
      setMode(undefined);
    }, 200);
  };

  useEffect(() => {
    const doc = anchor.current?.ownerDocument;
    if (!open || doc === undefined) {
      return undefined;
    }

    // Escape also dismisses a hover-only preview, when the keyboard focus is elsewhere in the window.
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) {
        return;
      }

      event.preventDefault();
      event.stopPropagation();
      if (mode === 'pinned' || mode === 'content') {
        anchor.current?.focus({ preventScroll: true });
      }

      setMode(undefined);
    };

    const onMark = (event: PointerEvent) => {
      const other =
        event.target instanceof Element && event.target.closest('button[data-ov-detail-trigger]');
      if ((mode === 'hover' || mode === 'focus') && other && other !== anchor.current) {
        setMode(undefined);
      }
    };

    doc.addEventListener('keydown', onKey, true);
    doc.addEventListener('pointerover', onMark, true);
    return () => {
      clearTimeout(leaveTimer.current);
      doc.removeEventListener('keydown', onKey, true);
      doc.removeEventListener('pointerover', onMark, true);
    };
  }, [mode, open]);

  return (
    <>
      <button
        ref={anchor}
        type="button"
        tabIndex={0}
        className={styles.mark}
        data-ov-part="mark"
        data-ov-detail-trigger=""
        data-ov-tone={mark.tone}
        aria-label={mark.label}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        onPointerEnter={(event) => {
          if (
            event.pointerType === 'touch' ||
            event.currentTarget.ownerDocument.activeElement?.closest('[data-ov-previewable]')
          ) {
            return;
          }

          cancelLeave();
          setMode((current) => current ?? 'hover');
        }}
        onPointerLeave={leave}
        onFocus={() => {
          cancelLeave();
          setMode((current) => (current === 'pinned' ? current : 'focus'));
        }}
        onClick={() => {
          cancelLeave();
          setMode((current) => (current === 'pinned' ? undefined : 'pinned'));
        }}
      >
        {children}
      </button>
      {open ? (
        <PopoverPanel
          id={panelId}
          label={details.label}
          anchor={anchor}
          width={'render' in details ? (details.width ?? 280) : 280}
          align="start"
          onClose={close}
          focus={mode === 'pinned'}
          onPointerEnter={cancelLeave}
          onPointerLeave={leave}
        >
          <div
            className={styles.details}
            data-ov-part="mark-details"
            onFocus={() => {
              cancelLeave();
              setMode((current) => (current === 'pinned' ? current : 'content'));
            }}
          >
            {'values' in details && <strong>{details.label}</strong>}
            {'render' in details ? (
              details.render()
            ) : (
              <div className={styles.detailValues} data-ov-part="detail-values">
                {details.values.join('\n')}
              </div>
            )}
          </div>
        </PopoverPanel>
      ) : null}
    </>
  );
}
