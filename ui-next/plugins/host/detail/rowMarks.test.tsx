import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { DrawnRows } from '../../../page/drawnRows';
import { followMarks, type MarksFollower } from './rowMarks';
import type { MarkedList } from './useRowMarks';

// When the lane asks the host again: of rows that are not drawn when a change is heard, of a row whose read failed, and when the window reaches its host again.

const wire = vi.hoisted(() => ({
  calls: [] as string[][],
  failing: false,
  findings: new Set<() => void>(),
  reconnected: new Set<() => void>(),
}));

vi.mock(
  '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/service',
  () => ({
    Marks: async (request: string) => {
      const { rows } = JSON.parse(request) as { rows: Array<{ key: string }> };
      if (rows.length > 0) {
        wire.calls.push(rows.map(({ key }) => key));
      }

      if (wire.failing) {
        throw new Error('refused');
      }

      return {
        why: '',
        rows: rows.map(() => ({
          worst: '',
          open: 0,
          titles: [],
          why: '',
          unjudged: 0,
          unconfirmed: 0,
          snoozed: 0,
          snoozedUntil: '',
          suppressed: 0,
          causes: null,
        })),
      };
    },
  }),
);

vi.mock('@omniviewdev/runtime/runtime', () => ({
  Events: {
    On: (name: string, handler: () => void) => {
      if (name === 'checks:findings') {
        wire.findings.add(handler);
      }

      return () => wire.findings.delete(handler);
    },
  },
  onEventsReconnect: (handler: () => void) => {
    wire.reconnected.add(handler);
    return () => wire.reconnected.delete(handler);
  },
}));

let rows: readonly string[] = [];
const moved = new Set<() => void>();
const drawn = {
  rows: () => rows,
  subscribe: (heard: () => void) => {
    moved.add(heard);
    return () => moved.delete(heard);
  },
} as unknown as DrawnRows<string>;
let follower: MarksFollower<string> | undefined;

const settle = async () =>
  new Promise((done) => {
    setTimeout(done, 20);
  });
const draw = async (next: readonly string[]) => {
  rows = next;
  for (const heard of moved) {
    heard();
  }

  await settle();
};

const hear = async (heard: ReadonlySet<() => void>) => {
  for (const one of heard) {
    one();
  }

  await settle();
};

beforeEach(async () => {
  wire.calls.length = 0;
  wire.failing = false;
  rows = [];
  const list = {
    pluginID: 'acme',
    readIn: 'north',
    resourceType: 'type:acme/res:/widgets',
    drawn,
    recordOf: (row: string) => ({
      addressKey: row,
      route: { connection: 'north' },
      record: { reference: {} },
    }),
  } as unknown as MarkedList<string>;
  follower = followMarks({ current: list }, () => undefined);
  follower.columns(true, drawn);
  await settle();
});

afterEach(() => {
  follower?.stop();
});

it('reads a row that was not drawn when a change was heard once it is drawn again', async () => {
  await draw(['a', 'b']);
  await draw(['a']);
  await hear(wire.findings);
  wire.calls.length = 0;

  await draw(['a', 'b']);

  expect(wire.calls).toEqual([['b']]);
});

it('asks again of a row whose read failed when the rows are drawn again', async () => {
  wire.failing = true;
  await draw(['a']);
  wire.failing = false;
  wire.calls.length = 0;

  await draw(['a']);

  expect(wire.calls).toEqual([['a']]);
});

it('reads again when the window reaches its host again', async () => {
  await draw(['a']);
  wire.calls.length = 0;

  await hear(wire.reconnected);

  expect(wire.calls).toEqual([['a']]);
});
