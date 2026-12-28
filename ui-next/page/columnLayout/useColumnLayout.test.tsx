import type { DataTableLayout } from '@omniviewdev/kit';
import { act, cleanup, render } from '@testing-library/react';
import { Profiler } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FIRST_READ_MS, SAVE_DELAY_MS, createColumnLayoutStore } from './store';
import { fakeBackend } from './testing';
import {
  layoutScope,
  useColumnLayout,
  useColumnLayoutWait,
  type ColumnLayoutBinding,
  type ColumnLayoutState,
} from './useColumnLayout';

const DOC = {
  version: 1,
  lists: {
    a: { columns: [{ id: 'name' }, { id: 'age', hidden: true }] },
    b: { columns: [{ id: 'x' }, { id: 'y', width: 90 }] },
  },
};

function setup(stored: unknown = DOC) {
  const backend = fakeBackend(stored);
  const store = createColumnLayoutStore({
    backend,
    lifecycle: { onHide: () => () => undefined },
    report: vi.fn(),
  });
  return { backend, store };
}

/** A list that reads its layout, and says what it read each time it is drawn. */
function List({
  binding,
  seen,
}: {
  readonly binding: ColumnLayoutBinding | undefined;
  readonly seen: ColumnLayoutState[];
}) {
  const state = useColumnLayout(binding);
  seen.push(state);
  return (
    <span data-testid={binding?.scope ?? 'none'}>
      {state.layout?.order?.join(',') ?? 'defaults'}
    </span>
  );
}

function Waiting({ binding }: { readonly binding: ColumnLayoutBinding | undefined }) {
  return <span>{useColumnLayoutWait(binding) ? 'waiting' : 'done'}</span>;
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('useColumnLayout', () => {
  it('reads nothing and offers no way to change it for a list with no owner to keep its choices', () => {
    const seen: ColumnLayoutState[] = [];
    const { getByTestId } = render(<List binding={undefined} seen={seen} />);
    expect(getByTestId('none').textContent).toBe('defaults');
    expect(seen.at(-1)).toEqual({ layout: undefined, onLayoutChange: undefined });
  });

  it("draws the defaults with no way to change them until the host has answered, then the person's layout, writable", () => {
    const { backend, store } = setup();
    store.activate();
    const seen: ColumnLayoutState[] = [];
    const { getByTestId } = render(<List binding={{ store, scope: 'a' }} seen={seen} />);
    expect(getByTestId('a').textContent).toBe('defaults');
    expect(seen.at(-1)?.onLayoutChange).toBeUndefined();
    act(() => {
      backend.answer();
    });
    expect(getByTestId('a').textContent).toBe('name,age');
    expect(seen.at(-1)?.layout).toEqual({ order: ['name', 'age'], hidden: ['age'] });
    expect(seen.at(-1)?.onLayoutChange).toBeTypeOf('function');
  });

  it("draws a list again only when its own scope changes: not for another list's change, and not for an echo of the same content", () => {
    const { backend, store } = setup();
    store.activate();
    backend.answer();
    const first: ColumnLayoutState[] = [];
    const second: ColumnLayoutState[] = [];
    render(
      <>
        <List binding={{ store, scope: 'a' }} seen={first} />
        <List binding={{ store, scope: 'b' }} seen={second} />
      </>,
    );
    const mounted = [first.length, second.length];
    const otherList = {
      ...DOC,
      lists: { ...DOC.lists, b: { columns: [{ id: 'y' }, { id: 'x' }] } },
    };
    act(() => {
      backend.remote(otherList);
    });
    expect([first.length, second.length]).toEqual([mounted[0], (mounted[1] ?? 0) + 1]);
    act(() => {
      backend.remote(JSON.parse(JSON.stringify(otherList)));
    });
    expect([first.length, second.length]).toEqual([mounted[0], (mounted[1] ?? 0) + 1]);
    act(() => {
      backend.remote({
        ...otherList,
        lists: { ...otherList.lists, a: { columns: [{ id: 'age' }, { id: 'name' }] } },
      });
    });
    expect([first.length, second.length]).toEqual([(mounted[0] ?? 0) + 1, (mounted[1] ?? 0) + 1]);
  });

  it('draws a list once for each change it makes, with the choice in that very pass, and again for nothing when the host echoes it', async () => {
    const { backend, store } = setup();
    store.activate();
    backend.answer();
    const seen: ColumnLayoutState[] = [];
    const commits: string[] = [];
    const { getByTestId } = render(
      <Profiler id="a" onRender={(_id, phase) => commits.push(phase)}>
        <List binding={{ store, scope: 'a' }} seen={seen} />
      </Profiler>,
    );
    const mine: DataTableLayout = {
      order: ['age', 'name'],
      hidden: ['age'],
      widths: { name: 210 },
    };
    commits.length = 0;
    act(() => {
      seen.at(-1)?.onLayoutChange?.(mine);
    });
    expect(commits).toEqual(['update']);
    expect(getByTestId('a').textContent).toBe('age,name');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    });
    expect(backend.swaps).toHaveLength(1);
    expect(commits).toEqual(['update']);
  });

  it("gives the table the same function and the same layout for as long as the scope's content is the same", () => {
    const { backend, store } = setup();
    store.activate();
    backend.answer();
    const seen: ColumnLayoutState[] = [];
    const { rerender } = render(<List binding={{ store, scope: 'a' }} seen={seen} />);
    rerender(<List binding={{ store, scope: 'a' }} seen={seen} />);
    act(() => {
      backend.remote(JSON.parse(JSON.stringify(DOC)));
    });
    expect(seen.length).toBeGreaterThanOrEqual(2);
    expect(new Set(seen.map((state) => state.layout)).size).toBe(1);
    expect(new Set(seen.map((state) => state.onLayoutChange)).size).toBe(1);
  });

  it("takes the way to change the layout away again when the host's document is another build's", () => {
    const { backend, store } = setup();
    store.activate();
    backend.answer();
    const seen: ColumnLayoutState[] = [];
    render(<List binding={{ store, scope: 'a' }} seen={seen} />);
    expect(seen.at(-1)?.onLayoutChange).toBeTypeOf('function');
    act(() => {
      backend.remote({ version: 2, lists: {} });
    });
    expect(seen.at(-1)).toEqual({ layout: undefined, onLayoutChange: undefined });
  });
});

describe('useColumnLayoutWait', () => {
  it("is true while the owner's first read is out and within its time, and false after: when it answers, and when the time runs out", async () => {
    const { backend, store } = setup();
    const { getByText, unmount } = render(<Waiting binding={{ store, scope: 'a' }} />);
    expect(getByText('done')).toBeTruthy();
    act(() => {
      store.activate();
    });
    expect(getByText('waiting')).toBeTruthy();
    act(() => {
      backend.answer();
    });
    expect(getByText('done')).toBeTruthy();
    unmount();

    const other = setup();
    const screen = render(<Waiting binding={{ store: other.store, scope: 'a' }} />);
    act(() => {
      other.store.activate();
    });
    expect(screen.getByText('waiting')).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FIRST_READ_MS);
    });
    expect(screen.getByText('done')).toBeTruthy();
  });

  it('is false for a list with no owner', () => {
    const { getByText } = render(<Waiting binding={undefined} />);
    expect(getByText('done')).toBeTruthy();
  });
});

describe('layoutScope', () => {
  it('files a list under the exact type of resource it lists, else under its page', () => {
    expect(layoutScope('type:acme/res:/widgets', 'widgets')).toBe('type:acme/res:/widgets');
    expect(layoutScope(undefined, 'widgets')).toBe('page:widgets');
  });
});
