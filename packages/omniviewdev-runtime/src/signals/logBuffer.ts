// The lines that a log session was sent and nobody has read yet (`openSignalLogs`, src/signals/logs.ts). The lines themselves are the host's to keep: it sends more when what was sent is acknowledged, which the session does not do while these are many, so nothing is dropped here.

import type { LogLine, LogSessionBatch } from './logTypes';

/** Past this many lines held unread, nothing more is asked of the host. */
const ENOUGH_LINES = 10_000;

export interface LineBuffer {
  /** Holds a line, whose number is higher than that of the last. */
  readonly push: (line: LogLine) => void;
  /** At most `max` of the oldest lines. A batch ends where numbers are missing, and the one after it says how many: the host no longer had those lines. */
  readonly read: (max: number) => LogSessionBatch;
  /** Lets go of every line. What comes next is another log: the next batch says so. */
  readonly restart: () => void;
  readonly readable: () => boolean;
  readonly hasRoom: () => boolean;
  readonly held: () => number;
  /** Lines taken, and lines that the host no longer had. */
  readonly received: () => number;
  readonly dropped: () => number;
}

export function createLineBuffer(): LineBuffer {
  let lines: LogLine[] = [];
  let head = 0;
  let fresh = false;
  // The number of the last line that came, and of the last that was read: 0 before the first, which may have any number.
  let last = 0;
  let read = 0;
  let taken = 0;
  let dropped = 0;
  const held = (): number => lines.length - head;

  return {
    push: (line) => {
      if (last > 0) {
        dropped += line.seq - last - 1;
      }

      last = line.seq;
      taken += 1;
      lines.push(line);
    },
    read: (max) => {
      const first = lines[head];
      const said = fresh ? { fresh } : {};
      if (first === undefined || !(max >= 1)) {
        fresh &&= first !== undefined;
        return { lines: [], dropped: 0, held: held(), ...(first === undefined ? said : {}) };
      }

      let end = head + 1;
      while (
        end < lines.length &&
        end - head < max &&
        lines[end]!.seq === lines[end - 1]!.seq + 1
      ) {
        end += 1;
      }

      const batch = lines.slice(head, end);
      const lost = read === 0 ? 0 : first.seq - read - 1;
      read = lines[end - 1]!.seq;
      head = end;
      fresh = false;
      // Most of what was read is let go of at once, and no read copies what is left.
      if (head * 2 >= lines.length) {
        lines = lines.slice(head);
        head = 0;
      }

      return { lines: batch, dropped: lost, held: held(), ...said };
    },
    restart: () => {
      lines = [];
      head = 0;
      last = 0;
      read = 0;
      fresh = true;
    },
    readable: () => held() > 0 || fresh,
    hasRoom: () => held() < ENOUGH_LINES,
    held,
    received: () => taken + dropped,
    dropped: () => dropped,
  };
}
