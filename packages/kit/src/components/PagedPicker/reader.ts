// The reader of a paged catalog: the one place a picker decides which answer it still wants. It is a store (`subscribe` and `getSnapshot`, the two functions `useSyncExternalStore` takes) with no React in it,
// so the rules of the list are tested on their own.
//
// A request is asked for under a VERSION. A new query and a re-read each begin a new version and abort the request of the one before, whose answer, whenever it comes, is not heard: a stale answer is dropped,
// and its signal tells the caller's loader to stop the work. A page after the first is asked for under the version it was needed in, so a page of a query that was left is dropped too. Rows are kept by id: a row
// that comes twice is shown once, and a re-read keeps the row object that did not change, so a list that is drawn from it draws nothing again for it.
//
// The list holds at most `cap` rows. A page that goes over the cap is cut, and the catalog is said to have more (`capped`): nothing asks for a page after that.

/** What a request for one page gives: the items in order, the cursor of the next page (absent on the last) and what the catalog says of itself, which comes with the first page. */
export type ReaderPage<T, M> = {
  readonly items: readonly T[];
  readonly next: string | undefined;
  readonly meta?: M | undefined;
};

export type ReaderSnapshot<T, M> = {
  /** The items loaded, in order, with none twice. The same array until something changed. */
  readonly items: readonly T[];
  /** `loading`: the first page of the query has not come, and there is nothing to show for it; `failed`: it did not come. */
  readonly phase: 'loading' | 'ready' | 'failed';
  /** A page after the first is on its way. */
  readonly loadingMore: boolean;
  /** Why the last page did not come. */
  readonly failure: string | undefined;
  /** There is a page to ask for. */
  readonly hasMore: boolean;
  /** The list is at its cap and the catalog has more. */
  readonly capped: boolean;
  /** What the catalog said of itself with the first page (a re-read of the first page says it again). Gone when a new query starts. */
  readonly meta: M | undefined;
  /** How many queries have had their first page. A reader of it speaks once for each. */
  readonly settled: number;
  /** How many re-reads (`refresh`) were applied. The rows that follow a change of it are the answer of one, not a page that came on its own. */
  readonly refreshed: number;
};

export type ReaderOptions<T, Q, M> = {
  /** Asks for one page. The signal is aborted when the answer is no longer wanted. */
  readonly load: (
    query: Q,
    cursor: string | undefined,
    signal: AbortSignal,
  ) => Promise<ReaderPage<T, M>>;
  readonly id: (item: T) => string;
  /** Whether an item that was read again is the one it was: then the item that was held is kept. */
  readonly same: (a: T, b: T) => boolean;
  /** The most items held. */
  readonly cap: number;
};

/** Where a page began among the items, and the cursor it was asked for with. */
type Start = { readonly index: number; readonly cursor: string | undefined };

type Read<T, M> = { readonly page: ReaderPage<T, M> } | { readonly failure: string } | undefined;

/** A page that was read again, with the cursor it was asked for with. */
type Fetched<T, M> = { readonly cursor: string | undefined; readonly page: ReaderPage<T, M> };

/** What a re-read gives: every page it asked for, or why it failed; nothing when it was superseded. */
type Reread<T, M> =
  | { readonly pages: ReadonlyArray<Fetched<T, M>> }
  | { readonly failure: string }
  | undefined;

function say(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

export class PagedReader<T, Q, M> {
  private readonly listeners = new Set<() => void>();
  private readonly idOf: (item: T) => string;
  private readonly same: (a: T, b: T) => boolean;
  private readonly cap: number;
  private load: ReaderOptions<T, Q, M>['load'];
  private items: readonly T[] = [];
  private starts: Start[] = [];
  private next: string | undefined;
  private meta: M | undefined;
  private current: Q | undefined;
  private phase: 'loading' | 'ready' | 'failed' = 'loading';
  private failure: string | undefined;
  private failedAt: 'first' | 'more' | undefined;
  private paging = false;
  /** The list is being read again: a page is not asked for until the re-read has landed, or it would run beside it, from a cursor the re-read is about to replace. */
  private refreshing = false;
  /** A page was asked for while the list was being read again: it is asked for when the re-read has landed. */
  private moreWanted = false;
  /** The catalog changed while the first page of the query was on its way: the page that comes may not have seen the change, so it is read again when it lands. */
  private refreshWanted = false;
  private settled = 0;
  private refreshed = 0;
  private version = 0;
  private controller: AbortController | undefined;
  private snapshot: ReaderSnapshot<T, M>;

  constructor(options: ReaderOptions<T, Q, M>) {
    this.load = options.load;
    this.idOf = options.id;
    this.same = options.same;
    this.cap = options.cap;
    this.snapshot = this.build();
  }

  /** The function the next request is made with: a caller whose loader is a new function on every render keeps the reader's pace, and the requests in flight are not touched. */
  setLoad(load: ReaderOptions<T, Q, M>['load']): void {
    this.load = load;
  }

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  readonly getSnapshot = (): ReaderSnapshot<T, M> => this.snapshot;

  /** Starts a new query: what was loaded is forgotten, and the request of the query before it is aborted and its answer is not heard. */
  query(next: Q): void {
    const version = this.supersede();
    this.current = next;
    this.items = [];
    this.starts = [];
    this.next = undefined;
    this.meta = undefined;
    this.phase = 'loading';
    this.failure = undefined;
    this.failedAt = undefined;
    this.commit();
    void this.read(undefined, version).then((result) => {
      if (result === undefined) {
        return;
      }

      const again = this.refreshWanted;
      if ('failure' in result) {
        this.phase = 'failed';
        this.failure = result.failure;
        this.failedAt = 'first';
      } else {
        this.items = this.fresh(result.page.items, []).slice(0, this.cap);
        this.starts = [{ index: 0, cursor: undefined }];
        this.next = result.page.next;
        this.meta = result.page.meta;
        this.phase = 'ready';
        this.settled += 1;
      }

      this.commit();
      if (again) {
        this.refresh(0);
      }
    });
  }

  /** Asks for the next page, when there is one and none is on its way, and the list is not at its cap. */
  more(): void {
    if (this.phase !== 'ready') {
      return;
    }

    if (this.refreshing) {
      this.moreWanted = true;
      return;
    }

    if (this.paging || this.next === undefined || this.items.length >= this.cap) {
      return;
    }

    const version = this.version;
    const cursor = this.next;
    this.paging = true;
    this.failure = undefined;
    this.failedAt = undefined;
    this.commit();
    void this.read(cursor, version).then((result) => {
      if (result === undefined) {
        return;
      }

      this.paging = false;
      if ('failure' in result) {
        this.failure = result.failure;
        this.failedAt = 'more';
      } else {
        this.starts.push({ index: this.items.length, cursor });
        this.items = [...this.items, ...this.fresh(result.page.items, this.items)].slice(
          0,
          this.cap,
        );
        this.next = result.page.next;
        this.meta = result.page.meta ?? this.meta;
      }

      this.commit();
    });
  }

  /**
   * Reads again the pages that the rows in view are in, from the page that holds the row at `first` to the page that holds the row at `last`: the pages before are kept as they are (they are not in view), and the pages
   * after are dropped, to be asked for again when the list scrolls to them. The pages are read one after the other, each with the cursor the one before gave, and the answer is shown when it is whole: the rows in view
   * never go while it is on its way. A row that did not change stays the very object it was. A read that fails leaves the rows as they were. While the first page of the query is on its way there is nothing to read
   * again, but its answer may not have seen the change: the first page is read again when it lands.
   */
  refresh(first: number, last: number = first): void {
    if (this.phase === 'loading') {
      this.refreshWanted = true;
      return;
    }

    if (this.phase !== 'ready') {
      return;
    }

    const pageOf = (place: number): number => {
      let page = 0;
      this.starts.forEach((start, index) => {
        if (start.index <= place) {
          page = index;
        }
      });
      return page;
    };

    const from = pageOf(first);
    const start = this.starts[from];
    if (start === undefined) {
      return;
    }

    const count = Math.max(from, pageOf(last)) - from + 1;
    // A page that was asked for and is on its way, or was asked for while an earlier re-read was, is superseded by this one and is still wanted: it is asked for again when this has landed, from the cursor it leaves.
    const wanted = this.moreWanted || this.paging;
    const version = this.supersede();
    this.refreshing = true;
    this.moreWanted = wanted;
    this.commit();
    void this.reread(start.cursor, count, version).then((result) => {
      if (result === undefined) {
        return;
      }

      this.refreshing = false;
      if ('pages' in result) {
        const before = new Map(
          this.items.slice(start.index).map((item) => [this.idOf(item), item]),
        );
        const held = this.items.slice(0, start.index);
        const starts = this.starts.slice(0, from);
        for (const { cursor, page } of result.pages) {
          starts.push({ index: held.length, cursor });
          for (const item of this.fresh(page.items, held)) {
            const old = before.get(this.idOf(item));
            held.push(old !== undefined && this.same(old, item) ? old : item);
          }

          this.meta = page.meta ?? this.meta;
        }

        this.items = held.slice(0, this.cap);
        this.starts = starts;
        this.next = result.pages.at(-1)?.page.next;
        this.refreshed += 1;
        this.commit();
      }

      this.asked();
    });
  }

  /** Asks again for the page that failed. */
  retry(): void {
    if (this.failedAt === 'first' && this.current !== undefined) {
      this.query(this.current);
    } else if (this.failedAt === 'more') {
      this.more();
    }
  }

  /** Aborts what is on its way and drops its answer. The reader can start a new query afterwards. */
  dispose(): void {
    this.version += 1;
    this.controller?.abort();
    this.paging = false;
    this.refreshing = false;
    this.moreWanted = false;
    this.refreshWanted = false;
  }

  /** Begins a new version: the request of the one before is aborted, and whatever it answers is not heard. */
  private supersede(): number {
    this.version += 1;
    this.controller?.abort();
    this.controller = new AbortController();
    this.paging = false;
    this.refreshing = false;
    this.moreWanted = false;
    this.refreshWanted = false;
    return this.version;
  }

  /** The page that was wanted while the list was being read again is asked for now, from the cursor the re-read left. */
  private asked(): void {
    if (this.moreWanted) {
      this.moreWanted = false;
      this.more();
    }
  }

  /** `count` pages from `cursor`, asked for one after the other with the cursor the page before gave: the answer is whole, or it is none. A page that ends the catalog is the last, however many were wanted. */
  private async reread(
    cursor: string | undefined,
    count: number,
    version: number,
  ): Promise<Reread<T, M>> {
    const pages: Array<Fetched<T, M>> = [];
    let at = cursor;
    for (let read = 0; read < count; read += 1) {
      if (version !== this.version) {
        return undefined;
      }

      const result = await this.read(at, version);
      if (result === undefined || 'failure' in result) {
        return result;
      }

      pages.push({ cursor: at, page: result.page });
      at = result.page.next;
      if (at === undefined) {
        break;
      }
    }

    return { pages };
  }

  /** One request, under a version. Nothing comes back for a request whose version is not the current one: it was superseded, and an abort it was given is not a failure. */
  private async read(cursor: string | undefined, version: number): Promise<Read<T, M>> {
    const { current } = this;
    const signal = (this.controller ??= new AbortController()).signal;
    if (current === undefined) {
      return undefined;
    }

    try {
      const page = await this.load(current, cursor, signal);
      return version === this.version ? { page } : undefined;
    } catch (error) {
      return version === this.version ? { failure: say(error) } : undefined;
    }
  }

  /** The items of a page that the list does not hold yet, each once. */
  private fresh(items: readonly T[], held: readonly T[]): T[] {
    const seen = new Set(held.map((item) => this.idOf(item)));
    const fresh: T[] = [];
    for (const item of items) {
      const id = this.idOf(item);
      if (!seen.has(id)) {
        seen.add(id);
        fresh.push(item);
      }
    }

    return fresh;
  }

  private build(): ReaderSnapshot<T, M> {
    const full = this.items.length >= this.cap;
    return {
      items: this.items,
      phase: this.phase,
      loadingMore: this.paging,
      failure: this.failure,
      hasMore: this.phase === 'ready' && this.next !== undefined && !full,
      capped: this.phase === 'ready' && this.next !== undefined && full,
      meta: this.meta,
      settled: this.settled,
      refreshed: this.refreshed,
    };
  }

  private commit(): void {
    this.snapshot = this.build();
    for (const listener of [...this.listeners]) {
      listener();
    }
  }
}
