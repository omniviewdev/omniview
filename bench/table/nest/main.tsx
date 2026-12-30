// The page of the nest measurement (`../nest.mjs`): one `DataTable` of 50,000 jobs, flat or nested with every row open. `kit` is whichever
// build of the kit the page was built against, so the flat table of two builds can be set side by side.
import {
  DataTable,
  ThemeProvider,
  type DataTableColumn,
  type DataTableSort,
} from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import { Profiler, useLayoutEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';

type Line = {
  readonly key: string;
  readonly name: string;
  readonly seconds?: number;
  readonly steps?: readonly Line[];
};

const nested: readonly Line[] = Array.from({ length: 50 }, (_, repo) => {
  const name = `repository-${String(repo).padStart(2, '0')}`;
  return {
    key: name,
    name,
    steps: Array.from({ length: 10 }, (_, flow) => ({
      key: `${name}/workflow-${flow}`,
      name: `workflow-${flow}`,
      steps: Array.from({ length: 100 }, (_, job) => ({
        key: `${name}/workflow-${flow}/job-${job}`,
        name: `job-${String(job).padStart(2, '0')}`,
        seconds: 20 + ((job * 37) % 240),
      })),
    })),
  };
});
const lines = (rows: readonly Line[]): Line[] =>
  rows.flatMap((row) => [row, ...lines(row.steps ?? [])]);

const counts = { cells: 0, commits: 0 };
const columns: ReadonlyArray<DataTableColumn<Line>> = [
  {
    id: 'name',
    header: 'Name',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => row.name,
    cell: (row) => {
      counts.cells += 1;
      return row.name;
    },
  },
  {
    id: 'seconds',
    header: 'Seconds',
    fit: 'fixed',
    width: 86,
    align: 'end',
    sortKey: (row) => row.seconds,
    sortKind: 'number',
    cell: (row) => row.seconds ?? null,
  },
  {
    id: 'key',
    header: 'Path',
    fit: 'flex',
    sortKey: (row) => row.key,
    text: (row) => row.key,
    cell: (row) => row.key,
  },
];
const getRowKey = (row: Line) => row.key;
const children = (row: Line) => row.steps;

const nest = new URLSearchParams(location.search).get('mode') === 'nest';
const initial: readonly Line[] = nest ? nested : lines(nested);

/** One job a second older, with new objects and arrays on the way to it and nowhere else. */
function tick(rows: readonly Line[], count: number): readonly Line[] {
  const at = (count * 7919) % 50_000;
  const repo = Math.floor(at / 1000);
  const flow = Math.floor(at / 100) % 10;
  const older = (row: Line) => ({ ...row, seconds: (row.seconds ?? 0) + 1 });
  if (!nest) {
    const next = rows.slice();
    const index = repo * 1011 + 1 + flow * 101 + 1 + (at % 100);
    next[index] = older(next[index]!);
    return next;
  }

  return rows.map((row, a) =>
    a !== repo
      ? row
      : {
          ...row,
          steps: row.steps!.map((entry, b) =>
            b !== flow
              ? entry
              : {
                  ...entry,
                  steps: entry.steps!.map((leaf, c) => (c !== at % 100 ? leaf : older(leaf))),
                },
          ),
        },
  );
}

/** What the runner asks of the mounted page; set after each commit. */
const actions = { update: (_count: number) => 0, open: (_key: string, _open: boolean) => 0 };

function Page() {
  const [rows, setRows] = useState(initial);
  const [open, setOpen] = useState(
    () =>
      new Set(
        nested.flatMap((row) => [row.key, ...row.steps!.map(getRowKey)]),
      ) as ReadonlySet<string>,
  );
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  // What React and layout take for one change, on the main thread, in ms.
  const timed = (change: () => void) => {
    const start = performance.now();
    flushSync(change);
    void document.body.offsetHeight;
    return performance.now() - start;
  };

  useLayoutEffect(() => {
    actions.update = (count) => {
      const next = tick(rows, count);
      return timed(() => {
        setRows(next);
      });
    };
    actions.open = (key, on) => {
      const next = new Set(open);
      if (on) {
        next.add(key);
      } else {
        next.delete(key);
      }

      return timed(() => {
        setOpen(next);
      });
    };
  });

  return (
    <div style={{ height: 800, width: 1100 }}>
      <Profiler
        id="table"
        onRender={() => {
          counts.commits += 1;
        }}
      >
        <DataTable
          label="Jobs"
          rows={rows}
          getRowKey={getRowKey}
          columns={columns}
          sort={sort}
          onSortChange={setSort}
          rowsAreImmutable
          {...(nest ? { nest: { children, open, onOpenChange: setOpen } } : {})}
        />
      </Profiler>
    </div>
  );
}

const frame = () => {
  const { promise, resolve } = Promise.withResolvers<number>();
  requestAnimationFrame(resolve);
  return promise;
};
/** After the frame's callbacks, style, layout and the main thread's part of paint. */
const painted = () => {
  const { promise, resolve } = Promise.withResolvers<void>();
  const channel = new MessageChannel();
  channel.port1.onmessage = () => {
    resolve();
  };
  channel.port2.postMessage(0);
  return promise;
};

Object.assign(window, {
  bench: {
    counts,
    async scroll(frames: number, step: number) {
      const region = document.querySelector('[role="region"]')!;
      const intervals: number[] = [];
      const work: number[] = [];
      let blank = 0;
      let last = await frame();
      const before = { ...counts };
      for (let index = 0; index < frames; index++) {
        const now = await frame();
        const start = performance.now();
        intervals.push(now - last);
        last = now;
        // Does the window cover what was asked for in the frame before?
        const box = region.getBoundingClientRect();
        const at = document.elementFromPoint(box.left + 40, box.top + box.height - 6);
        blank += at?.closest('tr[data-ov-index]') ? 0 : 1;
        region.scrollTop += step;
        await painted();
        work.push(performance.now() - start);
      }

      return {
        intervals,
        work,
        blank,
        cells: counts.cells - before.cells,
        commits: counts.commits - before.commits,
      };
    },
    update: (count: number) => actions.update(count),
    open: (key: string, on: boolean) => actions.open(key, on),
  },
});

createRoot(document.getElementById('root')!).render(
  <ThemeProvider>
    <Page />
  </ThemeProvider>,
);
