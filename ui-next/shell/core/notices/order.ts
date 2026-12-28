/** What the order of a list goes by. `rank`: whose it is, the lowest first. */
export type Needs = {
  readonly asks: boolean;
  readonly unread: boolean;
  readonly rank: number;
  readonly time: number;
};

/** The one order of what may need a person, in the bell and in the Operations tool: the open questions in the host's order, then what is unread by whose it is and then by time, then what was read by time alone. The newest first. */
export const byNeed = (a: Needs, b: Needs): number =>
  Number(b.asks) - Number(a.asks) ||
  Number(b.unread) - Number(a.unread) ||
  (a.unread || a.asks ? a.rank - b.rank : 0) ||
  b.time - a.time;
