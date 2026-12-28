import { publishPatch, rowCount, tailName } from './source';

type Calls = { target: number; validTarget: number; rowKey: number };
type Action = () => void;
const nextFrame = () => {
  const { promise, resolve } = Promise.withResolvers<number>();
  requestAnimationFrame(resolve);
  return promise;
};
const sleep = (ms: number) => {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, ms);
  return promise;
};

// Same post-render marker as bench/table/page/harness.ts, without geometry polling inside the timed frame.
const channel = new MessageChannel();
let endFrame: ((time: number) => void) | undefined;
channel.port1.onmessage = () => endFrame?.(performance.now());
function timedFrame(action: Action) {
  const { promise, resolve, reject } = Promise.withResolvers<{
    start: number;
    dispatched: number;
    end: number;
  }>();
  requestAnimationFrame(() => {
    const start = performance.now();
    try {
      action();
    } catch (error) {
      reject(error);
      return;
    }
    const dispatched = performance.now();
    endFrame = (end) => {
      endFrame = undefined;
      resolve({ start, dispatched, end });
    };
    channel.port2.postMessage(0);
  });
  return promise;
}

const region = () => document.querySelector<HTMLElement>('[role="region"][aria-label="Pods"]');
const table = () => region()?.querySelector<HTMLTableElement>('table');
const tail = () =>
  table()?.querySelector<HTMLTableRowElement>(`tbody tr[data-ov-index="${rowCount - 1}"]`);
const tailBox = () => tail()?.querySelector<HTMLInputElement>('input[data-ov-select]');
const header = () => table()?.querySelector<HTMLInputElement>('thead input[type="checkbox"]');
const mounted = () => table()?.querySelectorAll('tbody tr[data-ov-index]').length ?? 0;
const toolbar = () => document.querySelector('[role="group"][aria-label="Search and filter Pods"]');
const button = (label: string) =>
  [...(toolbar()?.querySelectorAll('button') ?? [])].find(
    (node) => node.textContent?.trim() === label,
  );
const selectedCount = () =>
  Number(
    toolbar()
      ?.textContent?.match(/([\d,]+) selected/)?.[1]
      ?.replaceAll(',', '') ?? 0,
  );
const selected = () => tail()?.getAttribute('data-ov-selected') === 'true';

function check(condition: unknown, error: string): asserts condition {
  if (!condition) throw new Error(error);
}

async function prepare(mount: (key: string) => void, phase: string) {
  const previous = region();
  mount(phase);
  const deadline = performance.now() + 3000;
  while (performance.now() < deadline) {
    await nextFrame();
    const scroll = region();
    if (
      !scroll ||
      scroll === previous ||
      table()?.getAttribute('aria-rowcount') !== String(rowCount + 1) ||
      mounted() === 0
    )
      continue;
    await document.fonts.ready;
    scroll.scrollTop = scroll.scrollHeight;
    await nextFrame();
    await nextFrame();
    if (tailBox()?.getAttribute('aria-label')?.includes(tailName)) {
      check(
        scroll.scrollTop > 100_000 &&
          scroll.scrollTop + scroll.clientHeight >= scroll.scrollHeight - 2,
        'Fixture did not reach the final row',
      );
      check(mounted() < rowCount / 10, 'Table did not virtualize the collection');
      check(selectedCount() === 0 && !selected(), 'Cold fixture already has selection');
      const restartsIndex = [...table()!.tHead!.rows[0]!.cells].findIndex(
        (cell) => cell.textContent?.trim() === 'Restarts',
      );
      check(restartsIndex !== -1, 'Pod columns missing Restarts');
      return {
        restartsIndex,
        domRows: mounted(),
        scrollTop: scroll.scrollTop,
        scrollHeight: scroll.scrollHeight,
        rowCount,
      };
    }
  }
  throw new Error('5,025 loaded Pods with tail checkbox did not render');
}

export async function measure(mount: (key: string) => void, calls: () => Calls) {
  const params = new URLSearchParams(location.search);
  const hasHeader = params.get('header') === '1';
  const repeats = Number(params.get('repeats') ?? 24);
  const started = performance.now();
  const prep = await prepare(mount, 'tail');
  check(Boolean(header()) === hasHeader, 'Unexpected native header checkbox availability');
  check(
    innerWidth === 1440 && innerHeight === 900 && document.visibilityState === 'visible',
    'Expected a visible 1440×900 WKWebView',
  );
  const idle: Array<{ intervalMs: number; frameWorkMs: number }> = [];
  let lastIdle = (await timedFrame(() => {})).start;
  for (let i = 0; i < 12; i += 1) {
    const { start, end } = await timedFrame(() => {});
    idle.push({ intervalMs: start - lastIdle, frameWorkMs: end - start });
    lastIdle = start;
  }

  const samples: Array<
    Calls & {
      kind: string;
      atMs: number;
      dispatchMs: number;
      frameWorkMs: number;
      wallMs: number;
      extraFrames: number;
      domRows: number;
      scrollTop: number;
      scrollHeight: number;
      clientHeight: number;
      toolbarHeight: number;
      tailVisible: boolean;
    }
  > = [];
  const patches: Array<ReturnType<typeof publishPatch> & { kind: string; atMs: number }> = [];
  let lastPatch = -Infinity;
  let scrollStart = prep.scrollTop;
  let requireBottom = true;

  async function step(kind: string, action: Action, verify: () => boolean) {
    const before = calls();
    const { start, dispatched, end } = await timedFrame(action);
    let verifiedAt = end;
    let extraFrames = 0;
    for (; !verify(); extraFrames += 1) {
      check(
        extraFrames < 5,
        `${kind}: expected DOM state did not commit (${selectedCount()} selected)`,
      );
      verifiedAt = (await timedFrame(() => {})).end;
    }
    const after = calls();
    const domRows = mounted();
    const scroll = region();
    const tailRow = tail();
    check(
      domRows > 0 && domRows < rowCount / 10 && tailRow && tailBox(),
      `${kind}: lost the virtual tail window`,
    );
    check(scroll, `${kind}: missing scroll region`);
    const { scrollTop, scrollHeight, clientHeight } = scroll;
    if (
      Math.abs(scrollTop - scrollStart) > 2 ||
      (requireBottom && scrollTop + clientHeight < scrollHeight - 2)
    ) {
      throw new Error(
        `${kind}: tail scroll position moved: ${scrollStart} → ${scrollTop}; bottom ${scrollHeight - clientHeight}`,
      );
    }
    const regionTop = scroll.getBoundingClientRect().top;
    const tailRect = tailRow.getBoundingClientRect();
    samples.push({
      kind,
      atMs: start - started,
      dispatchMs: dispatched - start,
      frameWorkMs: end - start,
      wallMs: verifiedAt - start,
      extraFrames,
      domRows,
      scrollTop,
      scrollHeight,
      clientHeight,
      toolbarHeight: toolbar()?.clientHeight ?? 0,
      tailVisible: tailRect.top < regionTop + clientHeight && tailRect.bottom > regionTop,
      target: after.target - before.target,
      validTarget: after.validTarget - before.validTarget,
      rowKey: after.rowKey - before.rowKey,
    });
  }

  const inSelection = (count: number, isSelected: boolean) =>
    selectedCount() === count && selected() === isSelected && tailBox()?.checked === isSelected;
  const clickTail = () => {
    tailBox()!.click();
  };
  const clear = () => {
    button('Clear selection')!.click();
  };
  const clickHeader = () => {
    header()!.click();
  };
  const headerOn = () =>
    inSelection(rowCount, true) && header()?.checked === true && !header()?.indeterminate;
  const headerOff = () =>
    inSelection(0, false) && header()?.checked === false && !header()?.indeterminate;

  async function live(kind: string, column: number, staysSelected: () => boolean) {
    const wait = 120 - (performance.now() - lastPatch);
    if (wait > 0) await sleep(wait);
    await step(
      kind,
      () => {
        lastPatch = performance.now();
        patches.push({ ...publishPatch(), kind, atMs: lastPatch - started });
      },
      () =>
        staysSelected() &&
        tail()?.cells[column]?.textContent?.trim() === String(patches.at(-1)?.tailRestarts),
    );
  }

  await step('tail-on-cold', clickTail, () => inSelection(1, true));
  await step('tail-off', clickTail, () => inSelection(0, false));
  for (let i = 0; i < repeats; i += 1) {
    await step('tail-on', clickTail, () => inSelection(1, true));
    if (i % 6 === 0)
      await live('patch-tail-selected', prep.restartsIndex, () => inSelection(1, true));
    if (i % 3 === 0) await step('toolbar-clear', clear, () => inSelection(0, false));
    else await step('tail-off', clickTail, () => inSelection(0, false));
  }

  // Resolve a real v2 target and present the real host confirmation, but never execute a mutation.
  await step('tail-on-before-review', clickTail, () => inSelection(1, true));
  await step(
    'open-delete-review',
    () => {
      button('Delete selected')!.click();
    },
    () => document.querySelector('dialog[open]')?.textContent?.includes(tailName) === true,
  );
  const dialog = document.querySelector<HTMLDialogElement>('dialog[open]')!;
  const cancel = [...dialog.querySelectorAll('button')].find(
    (node) => node.textContent?.trim() === 'Cancel',
  );
  check(cancel, 'Delete review did not offer Cancel');
  cancel.click();
  await nextFrame();
  check(!document.querySelector('dialog[open]'), 'Delete review did not close on Cancel');

  let headerPrep = null;
  if (hasHeader) {
    headerPrep = await prepare(mount, 'header');
    scrollStart = headerPrep.scrollTop;
    // Keep the offset fixed even when the new bulk toolbar wraps and shrinks the body.
    requireBottom = false;
    check(headerOff(), 'Cold header should be unchecked');
    await step('header-on-cold', clickHeader, headerOn);
    await step('header-off', clickHeader, headerOff);
    for (let i = 0; i < repeats; i += 1) {
      await step('header-on', clickHeader, headerOn);
      if (i % 6 === 0) await live('patch-all-selected', headerPrep.restartsIndex, headerOn);
      await step('header-off', clickHeader, headerOff);
    }
  }

  return {
    userAgent: navigator.userAgent,
    visibility: document.visibilityState,
    viewport: { width: innerWidth, height: innerHeight, dpr: devicePixelRatio },
    entryTypes: PerformanceObserver.supportedEntryTypes,
    hasHeader,
    repeats,
    prep,
    headerPrep,
    idle,
    samples,
    patches,
    totalCalls: calls(),
    elapsedMs: performance.now() - started,
  };
}
