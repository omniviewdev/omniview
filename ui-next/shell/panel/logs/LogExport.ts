import type { LogTimestamps, LogViewControls } from '@omniviewdev/kit';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  EXPORT_FORMATS,
  estimateChars,
  exportFailedNote,
  exportFileName,
  exportedNote,
  exportingNote,
  writeRows,
  type ExportFormat,
} from './export';
import { browserSave, type SaveRoute } from './save';
import { makeTurns } from './turn';

// The Logs session's Export (LOGS-MS 4.5, D12): the press that writes the log to a file through the route the host has, and what the status strip says of it. The rows come from the view (`LogViewControls.rows()`: the rows Copy would
// write, the held lines let go first) and are fixed when the press is made, so the file is one log whatever the view does while it is written. One export at a time in a session: a press while one runs is refused (the button says why:
// toolbar.ts), and the press that finds nothing to write says so.

/** How long the strip keeps the word that a file is whole or could not be saved, in ms. */
export const EXPORT_NOTE_MS = 8000;

/** The strip's progress moves in steps of this many percent: a polite region is read out at each change, and a file of 100,000 lines is a hundred chunks. */
const STEP_PERCENT = 10;

const NOTHING = 'There are no lines to export';

type Input = {
  readonly controls: LogViewControls;
  /** The clock the rows show: the one a text file carries. */
  readonly timestamps: LogTimestamps;
  /** The session's title: the name of the file. */
  readonly title: string;
  /** Where files go. Default: the browser's download. */
  readonly save?: SaveRoute | undefined;
  /**
   * Aborted when the registry lets the session go (`LogStreams.releasedOf`): the export is given up at its next chunk, nothing is saved after that, and the strip says nothing of it (the session is gone). It is not what this component's effects
   * are released by: a body that is hidden by the panel (React's `Activity`) runs no effect, and goes on exporting. Absent: the export ends when it ends (a body made over a bare feed).
   */
  readonly released?: AbortSignal | undefined;
};

export type LogExport = {
  /** An export is running: the next press is refused. */
  readonly running: boolean;
  /** What the strip says of the export: how far it is, that the file is whole or that it could not be saved; undefined when it says nothing. */
  readonly note: string | undefined;
  /** Writes the log to a file in this format. Nothing while one runs. */
  readonly start: (format: ExportFormat) => void;
};

export function useLogExport({
  controls,
  timestamps,
  title,
  save = browserSave,
  released,
}: Input): LogExport {
  const [state, setState] = useState<
    { readonly running: boolean; readonly text: string } | undefined
  >(undefined);
  // The guard of the press itself: React draws the busy button after the press, and a second press in the same turn must find it taken.
  const busy = useRef(false);
  const latest = useRef({ timestamps, title, save });
  useLayoutEffect(() => {
    latest.current = { timestamps, title, save };
  }, [timestamps, title, save]);

  // The word that the file is whole, or could not be saved, is said for a while.
  useEffect(() => {
    if (state === undefined || state.running) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setState(undefined);
    }, EXPORT_NOTE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [state]);

  const start = (format: ExportFormat): void => {
    if (busy.current) {
      return;
    }

    const rows = controls.rows();
    if (rows === undefined) {
      setState({ running: false, text: exportFailedNote(NOTHING) });
      return;
    }

    busy.current = true;
    const { timestamps: clock, title: name, save: route } = latest.current;
    const file = exportFileName(name, new Date(), format);
    let said = 0;
    setState({ running: true, text: exportingNote(rows.lines, format, 0) });
    const turns = makeTurns();
    void (async () => {
      try {
        const sink = await route(file, EXPORT_FORMATS[format].type, () =>
          estimateChars(rows, format),
        );
        if (released?.aborted === true) {
          // The session went while the dialog was open: nothing is written, whatever the person chose.
          sink?.abort();
          setState(undefined);
          return;
        }

        if (sink === undefined) {
          // The person closed the dialog: there is nothing to say of it.
          setState(undefined);
          return;
        }

        const saved = await writeRows({
          rows,
          format,
          timestamps: clock,
          sink,
          signal: released,
          yieldTurn: turns.turn,
          onProgress: (done, total) => {
            const percent = Math.floor((done * 100) / total);
            if (percent < 100 && percent - said >= STEP_PERCENT) {
              said = percent;
              setState({ running: true, text: exportingNote(rows.lines, format, percent) });
            }
          },
        });
        // A sink that answers no name did not save the file (the person turned it down at the end): that is no export to report.
        setState(
          saved === undefined
            ? undefined
            : { running: false, text: exportedNote(rows.lines, saved) },
        );
      } catch (error) {
        // An export that was given up has nobody to be told.
        setState(
          released?.aborted === true
            ? undefined
            : {
                running: false,
                text: exportFailedNote(error instanceof Error ? error.message : ''),
              },
        );
      } finally {
        turns.close();
        busy.current = false;
      }
    })();
  };

  return { running: state?.running === true, note: state?.text, start };
}
