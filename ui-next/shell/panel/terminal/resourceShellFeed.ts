import { ErrorTypes, parseAppError } from '@omniviewdev/runtime/ui/v2';
import { line } from '../../core/notices/text';
import { LIMITS } from '../../core/notices/types';
import type { TerminalFeedCause, TerminalFeedHandle, TerminalFeedSnapshot } from './feed';
import { createHeldOutput } from './heldOutput';

/** A window-authenticated read waits for bytes or a terminal state. No stdout, error or attachment is broadcast. */
export type ResourceShellFrame = {
  readonly data: string;
  readonly state: 'running' | 'ended' | 'failed' | 'detached';
  readonly reason?: ResourceShellReason | null | undefined;
  /** The provider's report of the shell it started, once, on the first read after it came (a running frame that has it may have no bytes). */
  readonly shell?: ResourceShellIdentity | null | undefined;
};
/** Why the provider ended a shell that never wrote anything, in its own words (a failed final frame only). The host has cleaned and bounded them; the page reads them as untrusted all the same. */
export type ResourceShellReason = {
  readonly title?: string | undefined;
  readonly detail?: string | undefined;
};
/**
 * What the provider's command reported of the shell it started inside the resource (`exec.ResourceShellIdentity`): the shell as it was tried, its path, the file the path resolves to when it is another one, and the shells
 * tried before it that the resource does not have. The host took it from the start of the output and checked its characters; the page reads it as untrusted all the same.
 */
export type ResourceShellIdentity = {
  readonly name?: string;
  readonly path?: string;
  readonly target?: string;
  readonly missing?: readonly string[] | null;
};
export type ResourceShellTransport = {
  readonly create: (
    owner: string,
    encoded: string,
  ) => PromiseLike<{
    readonly id: string;
    readonly attachment: string;
    readonly replay: string;
    readonly shell?: ResourceShellIdentity | null | undefined;
  }>;
  readonly read: (
    id: string,
    attachment: string,
    signal: AbortSignal,
  ) => PromiseLike<ResourceShellFrame>;
  readonly check: (
    id: string,
    attachment: string,
    encodedRoot: string,
    signal: AbortSignal,
  ) => PromiseLike<boolean>;
  readonly write: (id: string, attachment: string, data: string) => PromiseLike<void>;
  readonly resize: (
    id: string,
    attachment: string,
    rows: number,
    cols: number,
  ) => PromiseLike<void>;
  readonly close: (id: string, attachment: string) => PromiseLike<void>;
};
export type ResourceShellLaunch = {
  readonly feed: TerminalFeedHandle;
  readonly ready: Promise<void>;
  readonly verify: (signal?: AbortSignal, encodedRoot?: string) => Promise<boolean>;
};
const LIMIT = 2 * 1024 * 1024;
const HIGH_WATER = 128 * 1024;
const MAX_OUTPUT_FRAMES = 1024;
const WRITE_CHUNK = 32 * 1024;
const MAX_INPUT_FRAMES = 8192;
const EMPTY = { chunks: [], bytes: 0 } as const;
function decoded(data: string): Uint8Array {
  if (typeof data !== 'string' || data.length > Math.ceil(LIMIT / 3) * 4) {
    throw new Error('Invalid shell output');
  }

  const str = atob(data);
  const bytes = new Uint8Array(str.length);
  for (let i = 0; i < bytes.length; i++) {
    bytes[i] = str.charCodeAt(i);
  }

  return bytes;
}

function encoded(data: Uint8Array): string {
  let text = '';
  for (let i = 0; i < data.length; i += 8192) {
    text += String.fromCharCode(...data.subarray(i, i + 8192));
  }

  return btoa(text);
}

/**
 * What the provider said of a shell it ended before it started (its title and its detail), as the one sentence the failure's words carry. Its texts are the provider's, so each goes through the host's text gate (`line`: no escape,
 * control or format character, one line) and is cut at a notice's bounds (a title at 80, a sentence at 120): never markup, never unbounded. Only a string is text. Nothing when neither is usable.
 */
function reasonWords(title: unknown, detail: unknown): string {
  const sentences: string[] = [];
  for (const [value, max] of [
    [title, LIMITS.title],
    [detail, LIMITS.detail],
  ] as const) {
    const text = typeof value === 'string' ? line(value, max) : '';
    if (text !== '') {
      sentences.push(/[.!?…]$/.test(text) ? text : `${text}.`);
    }
  }

  return sentences.join(' ');
}

const MAX_SHELL_WORD = 64;
const MAX_MISSING = 8;

/** The program and the shell choice a report says, each word through the host's text gate; nothing when the report names no shell. */
function shellWords(
  shell: ResourceShellIdentity | null | undefined,
): Pick<TerminalFeedSnapshot, 'program' | 'shellChoice'> {
  const word = (value: unknown) => (typeof value === 'string' ? line(value, MAX_SHELL_WORD) : '');
  const program = word(shell?.name);
  if (program === '') {
    return {};
  }

  // The name of the program behind the shell's path: taken from the end of the path before the text gate cuts it, so a long path still names it.
  const target = word(
    typeof shell?.target === 'string' ? shell.target.split('/').at(-1) : undefined,
  );
  const missing = (Array.isArray(shell?.missing) ? shell.missing : [])
    .slice(0, MAX_MISSING)
    .map(word)
    .filter((name) => name !== '');
  return { program, shellChoice: { ...(target === '' ? {} : { target }), missing } };
}

/** Why a launch failed: the provider's reason when the host says the provider ended the process (`omniview:session/failed`), and else the generic sentence. */
function launchFailureWords(error: unknown): string {
  const read = parseAppError(error);
  return (
    (read.type === ErrorTypes.SESSION_FAILED ? reasonWords(read.title, read.detail) : '') ||
    'The resource shell could not start.'
  );
}

/** The attachment never leaves this closure. A menu can ask if it is live, not use its I/O methods. */
export function openResourceShellFeed(
  native: ResourceShellTransport,
  owner: string,
  id: string,
  request: string,
): ResourceShellLaunch {
  const listeners = new Set<() => void>();
  const output = createHeldOutput(),
    input = createHeldOutput();
  const lifetime = new AbortController();
  let attachment: string | undefined,
    closing = false;
  let size: { cols: number; rows: number } | undefined;
  let reading = false,
    sending = false,
    resizing = false,
    inputFrames = 0,
    outputFrames = 0;
  let encoder: TextEncoder | undefined;
  let snapshot: TerminalFeedSnapshot = { state: 'starting' };
  // What the provider reported of its shell: every later status keeps it, so an ended session still says which shell it ran.
  let shell: Pick<TerminalFeedSnapshot, 'program' | 'shellChoice'> = {};
  const tell = () => {
    for (const listener of listeners) {
      listener();
    }
  };

  const identify = (report: ResourceShellIdentity | null | undefined) => {
    const words = shellWords(report);
    if (words.program !== undefined) {
      shell = words;
      snapshot = { ...snapshot, ...shell };
    }

    return words.program !== undefined;
  };

  function finish(next: TerminalFeedSnapshot, close: boolean) {
    if (lifetime.signal.aborted) {
      return;
    }

    closing = close;
    lifetime.abort();
    snapshot = { ...next, ...shell };
    input.clear();
    size = undefined;
    const lease = attachment;
    attachment = undefined;
    tell(); // The reader can still drain the bounded output of a held or ended session.
    if (lease && close) {
      return native.close(id, lease);
    }
  }

  function fail(stage: TerminalFeedCause['stage'], message: string) {
    void Promise.resolve(finish({ state: 'failed', cause: { stage, message } }, true)).catch(
      () => undefined,
    );
  }

  /**
   * What the window sends a shell (its input and its size; it takes no signal) is refused once the shell has ended, which is no failure of the terminal: the pending read says how it ended, with its last output, and a failure here
   * would close it and drop that output. Any other refusal is a failure.
   */
  function refused(error: unknown, stage: TerminalFeedCause['stage'], message: string) {
    if (parseAppError(error).type !== ErrorTypes.SESSION_NOT_FOUND) {
      fail(stage, message);
    }
  }

  async function receive() {
    if (!attachment || reading) {
      return;
    }

    reading = true;
    try {
      while (attachment && output.bytes() < HIGH_WATER && outputFrames < MAX_OUTPUT_FRAMES) {
        const frame = await native.read(id, attachment, lifetime.signal);
        if (lifetime.signal.aborted) {
          return;
        }

        const bytes = decoded(frame.data);
        if (output.bytes() + bytes.length > LIMIT) {
          throw new Error('Shell output exceeded the buffer limit');
        }

        const identified = identify(frame.shell);
        if (bytes.length) {
          const wake = output.bytes() === 0;
          output.push(bytes);
          outputFrames++;
          if (wake || identified) {
            tell();
          }
        } else if (identified) {
          tell();
        }

        switch (frame.state) {
          case 'ended':
            finish({ state: 'ended' }, false);
            return;
          // The host no longer holds the shell: its plugin stopped or started again, its last output waited unread for too long, or its provider answered with another process. The frame does not say which.
          // No other tab can take a resource shell, so it was not taken over.
          case 'detached':
            finish({ state: 'ended', exit: { closedBy: 'released' } }, false);
            return;
          case 'failed': {
            // The host forgot the shell when it sent this final frame: a close now is only answered "Session not found".
            // A reason is the provider's own account of why it ended a shell that never wrote anything: that is a start that failed. Without one, or with nothing usable, the failure is the generic one.
            const why = reasonWords(frame.reason?.title, frame.reason?.detail);
            finish(
              {
                state: 'failed',
                cause:
                  why === ''
                    ? {
                        stage: 'session',
                        message: 'The resource shell failed. Its output may be incomplete.',
                      }
                    : { stage: 'start', message: why },
              },
              false,
            );
            return;
          }

          case 'running':
            if (!bytes.length && !identified) {
              throw new Error('Empty live shell frame');
            }

            continue;
        }

        // Native frames can violate the transport type at runtime.
        throw new Error('Invalid shell frame');
      }
    } catch {
      if (!lifetime.signal.aborted) {
        fail('session', 'The connection to the resource shell was lost.');
      }
    } finally {
      reading = false;
    }
  }

  async function flush() {
    if (!attachment || sending) {
      return;
    }

    sending = true;
    try {
      while (attachment && input.bytes()) {
        const { chunks } = input.take(WRITE_CHUNK);
        inputFrames -= chunks.length;
        for (const bytes of chunks) {
          for (let i = 0; i < bytes.length; i += WRITE_CHUNK) {
            if (!attachment) {
              return;
            }

            await native.write(id, attachment, encoded(bytes.subarray(i, i + WRITE_CHUNK)));
          }
        }
      }
    } catch (error) {
      refused(error, 'input', 'Input could not reach this resource shell.');
    } finally {
      sending = false;
    }
  }

  function write(bytes: Uint8Array) {
    if (lifetime.signal.aborted || !bytes.length) {
      return;
    }

    if (input.bytes() + bytes.length > LIMIT || ++inputFrames > MAX_INPUT_FRAMES) {
      fail('input', 'The resource shell could not receive this input.');
      return;
    }

    input.push(bytes);
    void flush();
  }

  async function fit() {
    if (!attachment || resizing) {
      return;
    }

    resizing = true;
    try {
      while (attachment && size) {
        const { cols, rows } = size;
        size = undefined;
        await native.resize(id, attachment, rows, cols);
      }
    } catch (error) {
      refused(error, 'session', 'The resource shell could not resize.');
    } finally {
      resizing = false;
    }
  }

  const feed: TerminalFeedHandle = {
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    read(max) {
      if (!output.bytes()) {
        return EMPTY;
      }

      const taken = output.take(max);
      outputFrames -= taken.chunks.length;
      void receive();
      return taken;
    },
    ack() {
      /* Plugin exec has no byte-credit protocol; bounded reads resume when the renderer takes output. */
    },
    write(text) {
      if (!lifetime.signal.aborted && text) {
        if (text.length > LIMIT) {
          fail('input', 'The resource shell could not receive this input.');
        } else {
          write((encoder ??= new TextEncoder()).encode(text));
        }
      }
    },
    writeBinary(bytes) {
      if (!lifetime.signal.aborted) {
        if (bytes.length > LIMIT) {
          fail('input', 'The resource shell could not receive this input.');
        } else {
          write(bytes.slice());
        }
      }
    },
    resize(cols, rows) {
      if (
        !lifetime.signal.aborted &&
        Number.isInteger(cols) &&
        Number.isInteger(rows) &&
        cols > 0 &&
        rows > 0 &&
        cols <= 65535 &&
        rows <= 65535
      ) {
        size = { cols, rows };
        void fit();
      }
    },
    async close() {
      await finish({ state: 'ended' }, true);
    },
  };
  const ready = (async () => {
    try {
      const reply = await native.create(owner, request);
      if (
        reply.id !== id ||
        typeof reply.attachment !== 'string' ||
        !reply.attachment ||
        reply.attachment.length > 256
      ) {
        throw new Error('Invalid attachment');
      }

      if (lifetime.signal.aborted) {
        if (closing) {
          await native.close(id, reply.attachment);
        }

        return;
      }

      attachment = reply.attachment;
      const replay = decoded(reply.replay);
      if (replay.length > LIMIT) {
        throw new Error('Invalid replay');
      }

      if (replay.length) {
        output.push(replay);
        outputFrames++;
      }

      snapshot = { state: 'running' };
      identify(reply.shell);
      tell();
      void receive();
      void flush();
      void fit();
    } catch (error) {
      fail('start', launchFailureWords(error));
    }
  })();
  const verify = async (signal = lifetime.signal, encodedRoot = '') => {
    const captured = attachment;
    if (!captured || signal.aborted) {
      return false;
    }

    try {
      return (
        (await native.check(id, captured, encodedRoot, signal)) &&
        !signal.aborted &&
        attachment === captured
      );
    } catch {
      return false;
    }
  };

  return { feed, ready, verify };
}
