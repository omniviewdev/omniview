import { MOST_DRAWN_AT_ONCE, MOST_ELEMENTS, MOST_READ_AT_ONCE } from './limits';

/**
 * What all the documents of a page do together. A page can show many of one author, and each within its limits would still be too much. A
 * step is what is done before the browser has its turn again.
 */
class Page {
  /** What the documents that are read in this step had parsed, and the blocks that are drawn in it. */
  #read = 0;
  #drawn = 0;
  #step: ReturnType<typeof setTimeout> | undefined;
  readonly #turns = new Set<() => void>();
  readonly #elements = new Map<unknown, number>();

  /** Whether one more document is read in this step. The first one always is. */
  hasRoomToRead(size: number): boolean {
    return this.#read === 0 || this.#read + size <= MOST_READ_AT_ONCE;
  }

  /** Whether nothing has been drawn in this step, so that what does not fit now never will. */
  get isFresh(): boolean {
    return this.#drawn === 0;
  }

  read(size: number) {
    this.#read += size;
    this.#wait();
  }

  /** Takes room for a block that is drawn, if there is any. */
  draws(size: number): boolean {
    if (this.#drawn + size > MOST_DRAWN_AT_ONCE) {
      return false;
    }

    this.#drawn += size;
    this.#wait();
    return true;
  }

  /** Calls back in a step of its own, one after the other. The answer takes it back. */
  next(turn: () => void): () => void {
    this.#turns.add(turn);
    this.#wait();
    return () => {
      this.#turns.delete(turn);
    };
  }

  /** Says how many elements a part has. The answer: all parts together have more than a page is to hold. */
  mounts(part: unknown, elements: number): boolean {
    this.#elements.set(part, elements);
    let sum = 0;
    for (const some of this.#elements.values()) {
      sum += some;
    }

    return sum > MOST_ELEMENTS;
  }

  leaves(part: unknown) {
    this.#elements.delete(part);
  }

  #wait() {
    this.#step ??= setTimeout(() => {
      this.#step = undefined;
      this.#read = 0;
      this.#drawn = 0;
      const [turn] = this.#turns;
      if (turn !== undefined) {
        this.#turns.delete(turn);
        if (this.#turns.size > 0) {
          this.#wait();
        }

        turn();
      }
    });
  }
}

export const page = new Page();
