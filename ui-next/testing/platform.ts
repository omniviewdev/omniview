/**
 * A function of the platform as a browser makes it: called as itself (`this` is nobody's) or on the page's global object it works, called on any other object it is refused ("Illegal invocation"), as `queueMicrotask`, `setTimeout` and every other member of `window` are.
 * Node's own are not refused, so a test over them proves nothing about a function that is stored as a member of an object and called through it.
 */
export function platform<Arguments extends unknown[], Result>(
  name: string,
  real: (...args: Arguments) => Result,
): (...args: Arguments) => Result {
  return function (this: unknown, ...args: Arguments): Result {
    if (this !== undefined && this !== null && this !== globalThis) {
      throw new TypeError(
        `Illegal invocation: ${name} was called on ${Object.prototype.toString.call(this)}`,
      );
    }

    return real(...args);
  };
}

/** `performance` as a browser has it: `now` works when it is called on that object and on none other. */
export function platformClock(now: () => number): { readonly now: () => number } {
  const clock = {
    now(this: unknown): number {
      if (this !== clock) {
        throw new TypeError(
          `Illegal invocation: performance.now was called on ${Object.prototype.toString.call(this)}`,
        );
      }

      return now();
    },
  };
  return clock;
}
