import { graphHints } from './graph';
import { resourceVisualKey, type VisualKey } from './keys';
import type { HostRecordVisuals, VisualSnapshot, VisualStyle } from './types';

// The window's copy of the visuals the host resolved (the host owns every rule, pack and inheritance; nothing here evaluates one). It is fed three
// ways: the records of the window's views and reads carry their own non-default visuals (`HostRecord.visuals`, applied before the view tells its
// readers, so a row's first paint already has its visual), the host's `Types()` snapshot holds the defaults of types, connections and folders, and
// the window's topic carries every later change.
//
// A resource's values are kept while something holds them: a view that lists its record (`hold`, `release`), a watch of its key, or, for a record only
// a finite read returned, a place among the last LOOSE_LIMIT of those. What nothing holds is dropped, and so is a style no key holds: the store is as
// large as what the window shows.
//
// Reading is a Map lookup. Each key has its own listeners, a change marks only the keys somebody reads, and they are told at most once per frame.
// The store is the kit's `VisualSource` as it is (`get`, `subscribe`), so `ResourceGlyph` reads it through the kit's provider.

type Listener = () => void;

/** What the store asks of the host. The answers are the wire's: the store keeps only what has the shape it reads. */
export type VisualHost = {
  readonly types: () => Promise<VisualSnapshot>;
  /**
   * Asks the host to tell this window about the keys (a resource's covers its parts). Answers `{bindings, skipped?}`: `bindings` the current visual of each key it follows, as `[key, style]`
   * pairs (a default's style `null`), with one pair per current part of a resource it holds; `skipped` the keys it did not follow, to ask for again later.
   */
  readonly watch: (keys: readonly VisualKey[]) => Promise<unknown>;
  readonly unwatch: (keys: readonly VisualKey[]) => Promise<unknown>;
  /** Listens to the window's topic (each change a `VisualDelta`); answers how to stop. */
  readonly listen: (receive: (delta: unknown) => void) => () => void;
  /** Calls the listener each time the window's events connection opens again: what was told while it was down is lost. */
  readonly onReconnect: (listener: () => void) => () => void;
  /** Runs `flush` before the next paint. Default: the next animation frame. */
  readonly frame?: ((flush: () => void) => void) | undefined;
};

/** A resource the window's records told of: its key, its parts' keys by `<category>/<name>`, what its last record said, and how many views list it. */
type Entity = {
  readonly key: VisualKey;
  parts: Map<string, VisualKey> | undefined;
  visuals: HostRecordVisuals | undefined;
  views: number;
};

/** Watches and unwatches wait this long, so a tab that remounts asks nothing. */
const WATCH_DELAY_MS = 50;

/** The most keys of one Watch or Unwatch call, and the longest key in UTF-8 bytes: the host refuses a call past either. */
const WATCH_BATCH = 1024;
const KEY_BYTES = 4096;

/** How many resources that only finite reads told of are kept: the oldest goes first. */
const LOOSE_LIMIT = 1024;

/** How many described things (`like:`) stay watched after the last reader let go: what scrolls out of a list and back is drawn at once. The oldest goes first. */
const RESTING_LIMIT = 256;

const encoder = new TextEncoder();

/** Whether a key is of one thing, a resource or a described one: its visual is held only while something in the window holds the key. */
const ofOneThing = (key: VisualKey): boolean => key.startsWith('res:') || key.startsWith('like:');

/** A key the host takes (a UTF-16 unit is at most three bytes of UTF-8). */
const fitsHost = (key: VisualKey): boolean =>
  key.length * 3 <= KEY_BYTES || encoder.encode(key).byteLength <= KEY_BYTES;

function noop() {}

function isStyle(value: unknown): value is VisualStyle {
  return (
    typeof value === 'object' && value !== null && 'id' in value && typeof value.id === 'number'
  );
}

const sameStyle = (a: VisualStyle, b: VisualStyle): boolean =>
  a.icon === b.icon &&
  a.src === b.src &&
  a.mode === b.mode &&
  a.tone === b.tone &&
  a.identity === b.identity &&
  a.letters === b.letters &&
  a.auto === b.auto;

/** A `[key, style]` pair of the wire: its key and style, or nothing. A style that is `null` is the default: the key is cleared. */
function pairOf(value: unknown): readonly [VisualKey, VisualStyle | undefined] | undefined {
  if (!Array.isArray(value) || typeof value[0] !== 'string') {
    return undefined;
  }

  const style: unknown = value[1];
  return [value[0], isStyle(style) ? style : undefined];
}

function batches(keys: readonly VisualKey[]): VisualKey[][] {
  const out: VisualKey[][] = [];
  for (let at = 0; at < keys.length; at += WATCH_BATCH) {
    out.push(keys.slice(at, at + WATCH_BATCH));
  }

  return out;
}

function nextFrame(flush: () => void): void {
  if (typeof requestAnimationFrame === 'function') {
    requestAnimationFrame(flush);
  } else {
    setTimeout(flush, 0);
  }
}

export class VisualStore {
  readonly #host: VisualHost;
  /** The style object of each id while a key holds it: a style the host sends again is the same object. */
  readonly #byId = new Map<number, VisualStyle>();
  /** How many keys hold each style, and each image source. */
  readonly #refs = new Map<VisualStyle, number>();
  readonly #sources = new Map<string, number>();
  /** Resources and their parts (`res:`), and described things (`like:`). */
  readonly #resources = new Map<VisualKey, VisualStyle>();
  /** The defaults of types, connections and folders. */
  readonly #types = new Map<VisualKey, VisualStyle>();
  /** By address key: the resources the window's records told of, while something holds them. */
  readonly #entities = new Map<string, Entity>();
  /** The address key of each key of an entity: its own and its parts'. */
  readonly #owners = new Map<VisualKey, string>();
  /** The entities no view lists (a finite read told of them), oldest first. */
  readonly #loose = new Set<string>();
  readonly #listeners = new Map<VisualKey, Set<Listener>>();
  #dirty = new Set<VisualKey>();
  #spare = new Set<VisualKey>();
  #flushing = false;
  /** How many readers watch each key outside the window's views. */
  readonly #watched = new Map<VisualKey, number>();
  /** The described things that stay watched with no reader, the oldest first. */
  readonly #resting = new Set<VisualKey>();
  /** The part keys the host told of under a watched resource's key, which no record of the window names. */
  readonly #covered = new Map<VisualKey, Set<VisualKey>>();
  /** The keys the host was asked to watch. */
  readonly #sent = new Set<VisualKey>();
  #watchTimer: ReturnType<typeof setTimeout> | undefined;
  /** An Unwatch is not answered yet: nothing else is sent, so that no Watch finds its places still taken. */
  #unwatching = false;
  #epoch: string | undefined;
  /** The host's snapshot was read once: watches can be sent. */
  #ready = false;
  #started = false;
  #loading = false;
  #reload = false;
  /** Defaults changed on the topic after the current snapshot was requested, including clears of absent keys. */
  #changedDuringLoad: Set<VisualKey> | undefined;

  constructor(host: VisualHost) {
    this.#host = host;
  }

  /** The visual held for a key: a resource's, or the default of a type, connection or folder. */
  get(key: VisualKey): VisualStyle | undefined {
    return (ofOneThing(key) ? this.#resources : this.#types).get(key);
  }

  /**
   * Calls the listener, at most once per frame, after the key's visual changed. A described thing (`like:`) is told of by nothing but a watch,
   * so reading one watches it: no reader has to.
   */
  subscribe(key: VisualKey, listener: Listener): () => void {
    let listeners = this.#listeners.get(key);
    if (listeners === undefined) {
      listeners = new Set();
      this.#listeners.set(key, listeners);
    }

    listeners.add(listener);
    this.#start();
    const held = listeners;
    const unwatch = key.startsWith('like:') ? this.watch(key) : undefined;
    return () => {
      unwatch?.();
      held.delete(listener);
      if (held.size === 0 && this.#listeners.get(key) === held) {
        this.#listeners.delete(key);
        this.#dirty.delete(key);
      }
    };
  }

  /**
   * Keeps the host telling this window about a key that no open view covers (a tab's resource; a resource's key covers its parts). Answers the release, after which
   * what only the watch held is dropped. A key longer than the host takes is not sent: its readers read what the window's records say of it.
   */
  watch(key: VisualKey): () => void {
    if (!fitsHost(key)) {
      return noop;
    }

    const count = this.#watched.get(key);
    this.#watched.set(key, (count ?? 0) + 1);
    this.#resting.delete(key);
    if (count === undefined) {
      this.#start();
      this.#scheduleWatch();
    }

    let released = false;
    return () => {
      if (released) {
        return;
      }

      released = true;
      const left = (this.#watched.get(key) ?? 1) - 1;
      if (left > 0) {
        this.#watched.set(key, left);
        return;
      }

      if (!key.startsWith('like:')) {
        this.#unwatch(key);
        return;
      }

      this.#watched.set(key, 0);
      this.#resting.add(key);
      const [oldest] = this.#resting;
      if (this.#resting.size > RESTING_LIMIT && oldest !== undefined) {
        this.#resting.delete(oldest);
        this.#unwatch(oldest);
      }
    };
  }

  /** The described things that nobody reads give up their places, for keys the host had no room for. */
  #giveWay(): void {
    for (const key of this.#resting) {
      this.#unwatch(key);
    }

    this.#resting.clear();
  }

  #unwatch(key: VisualKey): void {
    this.#watched.delete(key);
    this.#scheduleWatch();
    // The host tells of a key it was asked for until the unwatch is sent. Its visual stays until then: a watch that comes back sooner is not sent again, so nobody would answer it.
    if (!this.#sent.has(key)) {
      this.#dropWatched(key);
    }
  }

  /** The host no longer follows the key. What it told goes, unless it is watched and so asked for again. */
  #unsent(key: VisualKey): void {
    this.#sent.delete(key);
    if (!this.#watched.has(key)) {
      this.#dropWatched(key);
    }
  }

  /** Clears what only the watch of the key held. */
  #dropWatched(key: VisualKey): void {
    const covered = this.#covered.get(key);
    this.#covered.delete(key);
    for (const held of [key, ...(covered ?? [])]) {
      this.#letGo(held);
    }
  }

  /** One holder of the key less: its visual goes with the last one. A part that only a watch of its resource still holds goes with that watch. */
  #letGo(key: VisualKey): void {
    if (this.#owners.has(key)) {
      return;
    }

    const watcher = this.#watcherOf(key);
    if (watcher === undefined) {
      this.#clear(key);
    } else if (watcher !== key) {
      this.#cover(watcher, key);
    }
  }

  #cover(watcher: VisualKey, key: VisualKey): void {
    let covered = this.#covered.get(watcher);
    if (covered === undefined) {
      covered = new Set();
      this.#covered.set(watcher, covered);
    }

    covered.add(key);
  }

  /** A view lists the record: its visuals stay until each view that holds it releases it. */
  hold(addressKey: string): void {
    this.#entity(addressKey).views++;
    this.#loose.delete(addressKey);
  }

  /** A view no longer lists the record. Once no view does, its visuals go, but for what a watch holds. */
  release(addressKey: string): void {
    const entity = this.#entities.get(addressKey);
    if (entity !== undefined && --entity.views === 0) {
      this.#drop(addressKey, entity);
    }
  }

  /** A record's visuals as the host published them with it. Absent: the record and its parts have the defaults. A record no view holds is kept among the last LOOSE_LIMIT. */
  admit(addressKey: string, visuals: HostRecordVisuals | undefined): void {
    const told = visuals?.self !== undefined || visuals?.parts !== undefined;
    const held = this.#entities.get(addressKey);
    // A record with the defaults asks nothing of the host: it clears what an earlier record of it said, and a read's is not kept.
    if (!told) {
      if (held !== undefined && held.views === 0) {
        this.#drop(addressKey, held);
      } else if (held?.visuals !== undefined) {
        held.visuals = undefined;
        this.#apply(addressKey, held);
      }

      return;
    }

    this.#start();
    const entity = held ?? this.#entity(addressKey);
    entity.visuals = visuals;
    this.#apply(addressKey, entity);
    if (entity.views === 0) {
      this.#loose.delete(addressKey);
      this.#loose.add(addressKey);
      for (const oldest of this.#loose) {
        if (this.#loose.size <= LOOSE_LIMIT) {
          break;
        }

        const dropped = this.#entities.get(oldest);
        if (dropped === undefined) {
          this.#loose.delete(oldest);
        } else {
          this.#drop(oldest, dropped);
        }
      }
    }
  }

  #entity(addressKey: string): Entity {
    let entity = this.#entities.get(addressKey);
    if (entity === undefined) {
      entity = {
        key: resourceVisualKey(addressKey),
        parts: undefined,
        visuals: undefined,
        views: 0,
      };
      this.#entities.set(addressKey, entity);
      this.#owners.set(entity.key, addressKey);
    }

    return entity;
  }

  #drop(addressKey: string, entity: Entity): void {
    this.#entities.delete(addressKey);
    this.#loose.delete(addressKey);
    for (const key of [entity.key, ...(entity.parts?.values() ?? [])]) {
      this.#owners.delete(key);
      this.#letGo(key);
    }
  }

  /** Sets what the entity's last record said: its own visual and its parts'. A part the record no longer names has the default. */
  #apply(addressKey: string, entity: Entity): void {
    const self = entity.visuals?.self;
    const parts = entity.visuals?.parts;
    if (isStyle(self)) {
      this.#set(entity.key, self);
    } else {
      this.#clear(entity.key);
    }

    // The keys of the parts are made once per part, and the map of them only when the set of parts changes.
    const previous = entity.parts;
    let same = previous !== undefined && parts !== undefined;
    let count = 0;
    for (const name in parts) {
      count++;
      same &&= previous?.has(name) === true;
    }

    if (!same || count !== previous?.size) {
      let next: Map<string, VisualKey> | undefined;
      for (const name in parts) {
        const key = previous?.get(name) ?? `${entity.key}#${name}`;
        (next ??= new Map()).set(name, key);
        this.#owners.set(key, addressKey);
      }

      for (const [name, key] of previous ?? []) {
        if (next?.has(name) !== true) {
          this.#owners.delete(key);
          this.#clear(key);
        }
      }

      entity.parts = next;
    }

    for (const [name, key] of entity.parts ?? []) {
      const style = parts?.[name];
      if (isStyle(style)) {
        this.#set(key, style);
      } else {
        this.#clear(key);
      }
    }
  }

  /** The key the host tells of (watched, or its unwatch not sent yet) that covers a key: the key itself, or the resource's key a part's key starts with. */
  #watcherOf(key: VisualKey): VisualKey | undefined {
    if (this.#watched.has(key) || this.#sent.has(key)) {
      return key;
    }

    for (let at = key.lastIndexOf('#'); at > 0; at = key.lastIndexOf('#', at - 1)) {
      const resource = key.slice(0, at);
      if (this.#watched.has(resource) || this.#sent.has(resource)) {
        return resource;
      }
    }

    return undefined;
  }

  /** What the host said of a key: kept for a type, a connection or a folder, and for a resource's key only while something holds it. */
  #told(key: VisualKey, style: VisualStyle | undefined): void {
    if (style === undefined) {
      this.#clear(key);
      return;
    }

    if (ofOneThing(key) && !this.#owners.has(key)) {
      const watcher = this.#watcherOf(key);
      if (watcher === undefined) {
        return;
      }

      if (watcher !== key) {
        this.#cover(watcher, key);
      }
    }

    this.#set(key, style);
  }

  /** The parts of a resource's key the window knows of: its record's, and what the host told under a watch of it. */
  #partsOf(key: VisualKey): VisualKey[] {
    const addressKey = this.#owners.get(key);
    const entity = addressKey === undefined ? undefined : this.#entities.get(addressKey);
    return [
      ...(entity?.key === key ? (entity.parts?.values() ?? []) : []),
      ...(this.#covered.get(key) ?? []),
    ];
  }

  #set(key: VisualKey, wire: VisualStyle): void {
    const values = ofOneThing(key) ? this.#resources : this.#types;
    const held = values.get(key);
    const style = this.#intern(key, wire);
    if (held === style) {
      return;
    }

    values.set(key, style);
    this.#count(style, 1);
    if (held !== undefined) {
      this.#count(held, -1);
    }

    this.#touch(key);
  }

  #clear(key: VisualKey): void {
    const values = ofOneThing(key) ? this.#resources : this.#types;
    const held = values.get(key);
    if (held !== undefined) {
      values.delete(key);
      this.#count(held, -1);
      this.#touch(key);
    }
  }

  #intern(key: VisualKey, wire: VisualStyle): VisualStyle {
    const held = this.#byId.get(wire.id);
    const graph =
      wire.graph !== undefined && key.startsWith('type:')
        ? graphHints(wire.graph, held?.graph)
        : undefined;
    if (held !== undefined && held.graph === graph && sameStyle(held, wire)) {
      return held;
    }

    let style = wire;
    if (wire.graph !== undefined) {
      const resolved = { ...wire };
      if (graph === undefined) {
        delete resolved.graph;
      } else {
        resolved.graph = graph;
      }
      style = resolved;
    }
    Object.freeze(style);
    this.#byId.set(style.id, style);
    return style;
  }

  /** Counts the keys that hold a style: one that none holds is let go, and its image with it once no other style draws that image. */
  #count(style: VisualStyle, step: 1 | -1): void {
    const count = (this.#refs.get(style) ?? 0) + step;
    if (count > 0) {
      this.#refs.set(style, count);
      if (count === 1 && step === 1) {
        this.#source(style, 1);
      }

      return;
    }

    this.#refs.delete(style);
    if (this.#byId.get(style.id) === style) {
      this.#byId.delete(style.id);
    }

    this.#source(style, -1);
  }

  #source({ src, mode }: VisualStyle, step: 1 | -1): void {
    if (src === undefined) {
      return;
    }

    const count = (this.#sources.get(src) ?? 0) + step;
    if (count <= 0) {
      this.#sources.delete(src);
      return;
    }

    this.#sources.set(src, count);
    if (count === 1 && step === 1 && typeof Image === 'function') {
      // Fetched once while a style draws it, before the rows that draw it mount.
      const image = new Image();
      image.decoding = 'async';
      if (mode === 'mask') {
        // As the mask will ask (the kit's `KindTile`): WebKit drops a copy asked for in another mode and loads the picture again.
        image.crossOrigin = 'anonymous';
      }

      image.src = src;
    }
  }

  #touch(key: VisualKey): void {
    if (!this.#listeners.has(key)) {
      return;
    }

    this.#dirty.add(key);
    if (!this.#flushing) {
      this.#flushing = true;
      (this.#host.frame ?? nextFrame)(this.#flush);
    }
  }

  readonly #flush = (): void => {
    this.#flushing = false;
    const dirty = this.#dirty;
    this.#dirty = this.#spare;
    this.#spare = dirty;
    for (const key of dirty) {
      for (const listener of this.#listeners.get(key) ?? []) {
        listener();
      }
    }

    dirty.clear();
  };

  #start(): void {
    if (this.#started) {
      return;
    }

    this.#started = true;
    // One store per window, for the window's life: neither subscription is ever stopped. The topic is heard before the snapshot is asked for,
    // so no change falls between them.
    this.#host.listen(this.#receive);
    this.#host.onReconnect(() => {
      void this.#load();
    });
    void this.#load();
  }

  async #load(): Promise<void> {
    if (this.#loading) {
      this.#reload = true;
      return;
    }

    this.#loading = true;
    try {
      do {
        this.#reload = false;
        try {
          const snapshot = await this.#host.types();
          // The first delta can establish an epoch while the very first Types call is still in flight.
          if (this.#changedDuringLoad && snapshot.epoch !== this.#epoch) {
            this.#reload = true;
          }
          if (!this.#reload) {
            this.#accept(snapshot);
          }
        } catch {
          // The defaults stay as they are; the next reconnect reads them again.
        } finally {
          this.#changedDuringLoad = undefined;
        }
      } while (this.#reload);
    } finally {
      this.#loading = false;
    }
  }

  #accept({ epoch, types }: VisualSnapshot): void {
    if (this.#epoch !== undefined && epoch !== this.#epoch) {
      this.#reset();
    }

    this.#epoch = epoch;
    // A default the snapshot no longer holds, or holds as no style, is gone.
    for (const key of this.#types.keys()) {
      if (!this.#changedDuringLoad?.has(key) && !isStyle(types[key])) {
        this.#clear(key);
      }
    }

    for (const key in types) {
      const style = types[key];
      if (!this.#changedDuringLoad?.has(key) && isStyle(style)) {
        this.#set(key, style);
      }
    }

    // Watches made before the first snapshot, and every watch after a reconnect (the host may have lost them), are sent again.
    this.#ready = true;
    this.#unwatching = false;
    for (const key of [...this.#sent]) {
      this.#unsent(key);
    }
    this.#syncWatches();
  }

  readonly #receive = (delta: unknown): void => {
    if (
      typeof delta !== 'object' ||
      delta === null ||
      !('epoch' in delta) ||
      typeof delta.epoch !== 'string'
    ) {
      return;
    }

    if (this.#epoch === undefined) {
      this.#epoch = delta.epoch;
    } else if (delta.epoch !== this.#epoch) {
      // The host started over: everything it told belongs to the old epoch.
      this.#reset();
      this.#epoch = delta.epoch;
      void this.#load();
    }

    const changed = this.#loading ? (this.#changedDuringLoad ??= new Set()) : undefined;
    if ('set' in delta && Array.isArray(delta.set)) {
      for (const entry of delta.set) {
        const pair = pairOf(entry);
        if (pair !== undefined) {
          if (changed && !ofOneThing(pair[0])) {
            changed.add(pair[0]);
          }
          this.#told(pair[0], pair[1]);
        }
      }
    }

    if ('clear' in delta && Array.isArray(delta.clear)) {
      for (const key of delta.clear) {
        if (typeof key === 'string') {
          if (changed && !ofOneThing(key)) {
            changed.add(key);
          }
          this.#clear(key);
        }
      }
    }
  };

  /**
   * Drops what the host told of its old epoch: the defaults, and what the topic and the watches said (the snapshot and the watches are asked for again). What the
   * window's records said is set again: a view sends a record again only when it changes.
   */
  #reset(): void {
    for (const values of [this.#resources, this.#types]) {
      for (const key of values.keys()) {
        this.#touch(key);
      }

      values.clear();
    }

    this.#byId.clear();
    this.#refs.clear();
    this.#sources.clear();
    this.#covered.clear();
    this.#sent.clear();
    for (const [addressKey, entity] of this.#entities) {
      this.#apply(addressKey, entity);
    }
  }

  #scheduleWatch(): void {
    if (this.#watchTimer === undefined) {
      this.#watchTimer = setTimeout(() => {
        this.#watchTimer = undefined;
        this.#syncWatches();
      }, WATCH_DELAY_MS);
    }
  }

  #syncWatches(): void {
    if (!this.#ready || this.#unwatching) {
      return;
    }

    const remove: VisualKey[] = [];
    for (const key of this.#sent) {
      if (!this.#watched.has(key)) {
        this.#unsent(key);
        remove.push(key);
      }
    }

    if (remove.length > 0) {
      this.#unwatching = true;
      // What is added follows the answer, whatever it is, and goes before what has left since: keys that keep leaving hold up no new one.
      void Promise.all(batches(remove).map((batch) => this.#host.unwatch(batch).catch(noop))).then(
        () => {
          this.#unwatching = false;
          if (this.#ready) {
            this.#sendWatches();
          }
          this.#syncWatches();
        },
      );
      return;
    }

    this.#sendWatches();
  }

  #sendWatches(): void {
    const add: VisualKey[] = [];
    for (const key of this.#watched.keys()) {
      if (!this.#sent.has(key)) {
        this.#sent.add(key);
        add.push(key);
      }
    }

    for (const batch of batches(add)) {
      const epoch = this.#epoch;
      this.#host.watch(batch).then(
        (answer) => {
          if (this.#epoch !== epoch) {
            return;
          }

          const read = typeof answer === 'object' && answer !== null ? answer : {};
          const skipped = new Set<unknown>(
            'skipped' in read && Array.isArray(read.skipped) ? read.skipped : [],
          );
          // A key the host did not follow is asked for again with the next change or reconnect.
          for (const key of batch) {
            if (skipped.has(key)) {
              this.#unsent(key);
            }
          }

          if (skipped.size > 0) {
            this.#giveWay();
          }

          const answered = new Set<VisualKey>();
          for (const entry of 'bindings' in read && Array.isArray(read.bindings)
            ? read.bindings
            : []) {
            const pair = pairOf(entry);
            if (pair !== undefined) {
              answered.add(pair[0]);
              this.#told(pair[0], pair[1]);
            }
          }

          // A resource's key the answer leaves out has the default, and so has each part of it the window knows of that the answer leaves out.
          for (const key of batch) {
            if (ofOneThing(key) && !skipped.has(key)) {
              for (const part of [key, ...this.#partsOf(key)]) {
                if (!answered.has(part)) {
                  this.#clear(part);
                }
              }
            }
          }
        },
        () => {
          // Only this batch is lost: it is asked for again with the next change or reconnect.
          for (const key of batch) {
            this.#unsent(key);
          }
        },
      );
    }
  }
}
