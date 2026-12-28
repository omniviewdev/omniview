// One read in flight for one part of the page: a new one ends the one before it, and the answer of one that was ended is never delivered, whether or not the host stopped it in time. A page keeps a lane for each thing it reads (the
// graph, the coverage, the changes, one resource's versions, the finder), so a person who moves the time again, or chooses another resource, is never answered with what they moved away from, and no read of a kind piles up behind another.

/** What a read gives back: a promise that can be cancelled. The runtime's `CancellablePromise` is one. */
export type Cancellable<T> = PromiseLike<T> & { readonly cancel: () => void };

export type Outcome<Answer> =
  | { readonly ok: true; readonly answer: Answer }
  | { readonly ok: false; readonly error: unknown };

export type Lane<Request, Answer> = {
  /** Starts a read for `key`, ending the one in flight. `done` is called once with its outcome, unless a later `start` or `stop` came first. */
  readonly start: (key: string, request: Request, done: (outcome: Outcome<Answer>) => void) => void;
  /** Ends the read in flight, if any, and forgets the key: nothing is delivered for it. */
  readonly stop: () => void;
  /** The key of the read last started and not stopped, whether it has answered or not. */
  readonly key: () => string | undefined;
  /** Whether a read is in flight. */
  readonly busy: () => boolean;
};

/** A read that can be cancelled: the promise itself, and the function that ends it. */
export const cancellable = <T>(promise: Promise<T>, cancel: () => void): Cancellable<T> =>
  Object.assign(promise, { cancel });

/** A read that failed before it began: a binding that threw. It is delivered as any failure is, never thrown into the caller. */
const failed = <T>(error: unknown): Cancellable<T> =>
  cancellable(
    Promise.reject(error instanceof Error ? error : new Error(String(error))),
    () => undefined,
  );

export function createLane<Request, Answer>(
  read: (request: Request) => Cancellable<Answer>,
): Lane<Request, Answer> {
  type Held = { readonly key: string; readonly call: Cancellable<Answer>; busy: boolean };
  let held: Held | undefined;

  const end = (): void => {
    if (held?.busy === true) {
      held.busy = false;
      try {
        held.call.cancel();
      } catch {
        // A read that cannot be cancelled is answered and dropped: its outcome is never delivered.
      }
    }
  };

  return {
    start: (key, request, done) => {
      end();
      let call: Cancellable<Answer>;
      try {
        call = read(request);
      } catch (error) {
        call = failed(error);
      }

      const mine: Held = { key, call, busy: true };
      held = mine;
      call.then(
        (answer) => {
          if (held === mine) {
            mine.busy = false;
            done({ ok: true, answer });
          }
        },
        (error: unknown) => {
          if (held === mine) {
            mine.busy = false;
            done({ ok: false, error });
          }
        },
      );
    },
    stop: () => {
      end();
      held = undefined;
    },
    key: () => held?.key,
    busy: () => held?.busy === true,
  };
}
