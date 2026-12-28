// The heights of the rows of a wrapped log list, and the two questions a list of rows that are not one height asks all the time: how far down is row `i`, and which
// row is at `offset` px (LOGS-MS D11, MNR-L1). A list of one height answers both with a multiplication; here each is a prefix sum, and a prefix sum that is kept up to
// date at the rate of a stream cannot be an array that is summed (100,000 rows, a frame every 16 ms).
//
// A Fenwick tree (a binary indexed tree) over a ring of slots. The rows are the slots from `head`, oldest first, going round at the end: a row is added at the tail and the
// oldest is taken from the head, each in O(log n) with no row moved, the way the ring of the buffer (`LineBuffer`) holds its entries, and the index mirrors that ring one
// row for one entry. `offsetOf` and `rowAt` are O(log n) too. A row that is hidden by a filter has a height of 0: it takes no room, and an offset is never in it. The index is
// built again from the heights in one pass (`rebuild`), O(n), which is what a change of width or of filter does.
//
// Heights are numbers of px, kept as doubles: whole pixels sum exactly, and a density that is not a whole pixel sums to the double's own precision (a build of the index
// again, which every change of width and of filter makes, starts from nothing).

/** The slots of a ring that holds `capacity` rows: the least power of two that is at least `capacity` (1 or more). */
export function slotsFor(capacity: number): number {
  return capacity <= 1 ? 1 : 2 ** (32 - Math.clz32(capacity - 1));
}

export class HeightIndex {
  private cap: number;
  /** The slots: a power of two at least as large as the capacity, so that `& mask` is the modulo of the ring and the tree's top node is the sum of every slot. */
  private size = 0;
  private mask = 0;
  /** The height of the row in each slot; 0 for a slot that holds no row. */
  private leaves = new Float64Array(0);
  /** The Fenwick tree over the slots, from index 1: node `i` is the sum of the `i & -i` slots that end at slot `i`. */
  private tree = new Float64Array(0);
  /** The slot of the oldest row. */
  private head = 0;
  private count = 0;
  /** The row a build that is told its rows one at a time (`begin`) takes the next height for. */
  private cursor = 0;

  constructor(capacity: number) {
    if (!Number.isInteger(capacity) || capacity < 1) {
      throw new RangeError('capacity must be a positive integer');
    }

    this.cap = capacity;
    this.allocate(slotsFor(capacity));
  }

  /** Rows held. */
  get length(): number {
    return this.count;
  }

  /** How high all the rows are together, in px. */
  get total(): number {
    return this.tree[this.size] ?? 0;
  }

  /** Adds a row at the tail. The index holds no more rows than its capacity: the caller takes the oldest first, as the buffer overwrites it. */
  push(height: number): void {
    if (this.count >= this.cap) {
      throw new RangeError(`the index holds ${String(this.cap)} rows at most`);
    }

    const slot = (this.head + this.count) & this.mask;
    this.count += 1;
    this.leaves[slot] = height;
    this.add(slot, height);
  }

  /** Takes `count` rows from the head (fewer when it holds fewer) and says how high they were together, in px. */
  shift(count = 1): number {
    const taken = Math.min(count, this.count);
    let removed = 0;
    for (let row = 0; row < taken; row += 1) {
      const height = this.leaves[this.head] ?? 0;
      if (height !== 0) {
        this.add(this.head, -height);
        this.leaves[this.head] = 0;
        removed += height;
      }

      this.head = (this.head + 1) & this.mask;
    }

    this.count -= taken;
    return removed;
  }

  /** Gives row `index` (from the oldest, 0) another height. */
  set(index: number, height: number): void {
    const slot = (this.head + index) & this.mask;
    const delta = height - (this.leaves[slot] ?? 0);
    if (delta !== 0) {
      this.leaves[slot] = height;
      this.add(slot, delta);
    }
  }

  /** The height of row `index`, in px: O(1). */
  heightAt(index: number): number {
    return this.leaves[(this.head + index) & this.mask] ?? 0;
  }

  /** How far down the top of row `index` is, in px: the heights of the rows before it. `index` is from 0 to the number of rows, which is the height of all of them. */
  offsetOf(index: number): number {
    const from = this.head;
    const to = from + index;
    if (to <= this.size) {
      return this.prefix(to) - this.prefix(from);
    }

    return this.total - this.prefix(from) + this.prefix(to - this.size);
  }

  /**
   * The row that is at `offset` px: the one whose span, from its offset for its height, holds it. An offset before the first row is in the first, and one past the last row is in the
   * last. A row of no height holds no offset, so the answer is always a row that shows (the first row of the index when none does).
   */
  rowAt(offset: number): number {
    const total = this.total;
    if (this.count === 0 || !(total > 0)) {
      return 0;
    }

    // The rows are the slots from the head to the end of the ring, and then, when they have gone round, the slots from 0: an offset is in the first stretch or the second.
    const before = this.prefix(this.head);
    const first = total - before;
    let slot: number;
    if (offset >= total) {
      // The last row that shows: the one in which the sum of the rows reaches the total.
      slot =
        before === 0
          ? this.slotWhereSumReaches(total, true)
          : this.slotWhereSumReaches(before, true);
    } else {
      const inside = Math.max(offset, 0);
      slot =
        inside < first
          ? this.slotWhereSumReaches(before + inside, false)
          : this.slotWhereSumReaches(inside - first, false);
    }

    return slot >= this.head ? slot - this.head : slot + this.size - this.head;
  }

  /** Builds the index again, in one pass: `length` rows, the height of each from `heightOf`, which is asked once for each row, in order. */
  rebuild(length: number, heightOf: (index: number) => number): void {
    this.begin(length);
    for (let index = 0; index < length; index += 1) {
      this.next(heightOf(index));
    }

    this.end();
  }

  /**
   * Starts a build again for a caller that is told its rows one at a time (a pass over the buffer that does other work for each entry): `length` rows follow, their heights given to `next` in order, and `end` makes the sums. Nothing of what the index held
   * is left. `rebuild` is the three.
   */
  begin(length: number): void {
    if (length > this.cap) {
      throw new RangeError(`the index holds ${String(this.cap)} rows at most`);
    }

    this.leaves.fill(0);
    this.head = 0;
    this.count = length;
    this.cursor = 0;
  }

  /** The height of the next row of a build that `begin` started. */
  next(height: number): void {
    this.leaves[this.cursor] = height;
    this.cursor += 1;
  }

  /** Ends a build that `begin` started: the sums are made from the heights given, in O(size). */
  end(): void {
    this.build();
  }

  /** Forgets every row. */
  clear(): void {
    this.leaves.fill(0);
    this.tree.fill(0);
    this.head = 0;
    this.count = 0;
  }

  /** Makes room for `capacity` rows (a smaller number changes nothing). The rows held stay as they are. */
  grow(capacity: number): void {
    if (capacity <= this.cap) {
      return;
    }

    const size = slotsFor(capacity);
    this.cap = capacity;
    if (size === this.size) {
      return;
    }

    const rows = Array.from({ length: this.count }, (_, index) => this.heightAt(index));
    this.allocate(size);
    this.count = rows.length;
    rows.forEach((height, index) => {
      this.leaves[index] = height;
    });
    this.build();
  }

  private allocate(size: number): void {
    this.size = size;
    this.mask = size - 1;
    this.leaves = new Float64Array(size);
    this.tree = new Float64Array(size + 1);
    this.head = 0;
    this.count = 0;
  }

  /** Builds the tree from the leaves in O(size): each node hands its sum to the node above it. */
  private build(): void {
    const { tree, leaves, size } = this;
    for (let node = 1; node <= size; node += 1) {
      tree[node] = leaves[node - 1] ?? 0;
    }

    for (let node = 1; node <= size; node += 1) {
      const parent = node + (node & -node);
      if (parent <= size) {
        tree[parent] = (tree[parent] ?? 0) + (tree[node] ?? 0);
      }
    }
  }

  /** Adds `delta` to the slot. */
  private add(slot: number, delta: number): void {
    const tree = this.tree;
    for (let node = slot + 1; node <= this.size; node += node & -node) {
      tree[node] = (tree[node] ?? 0) + delta;
    }
  }

  /** The heights of the slots before `end`, in slot order. */
  private prefix(end: number): number {
    const tree = this.tree;
    let sum = 0;
    for (let node = end; node > 0; node -= node & -node) {
      sum += tree[node] ?? 0;
    }

    return sum;
  }

  /**
   * The first slot at which the sum of the slots, from slot 0, is more than `target` (with `inclusive`, at least `target`); a descent of the tree, O(log n). It is the number of slots that the
   * target leaves behind, so the ring's size when no slot reaches it.
   */
  private slotWhereSumReaches(target: number, inclusive: boolean): number {
    const tree = this.tree;
    let position = 0;
    let left = target;
    for (let step = this.size; step > 0; step >>>= 1) {
      const next = position + step;
      if (next <= this.size) {
        const node = tree[next] ?? 0;
        if (inclusive ? node < left : node <= left) {
          position = next;
          left -= node;
        }
      }
    }

    return position;
  }
}
