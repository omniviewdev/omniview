import { describe, expect, it } from 'vitest';
import { paramsOf, requestOf } from '../route';
import {
  answerRows,
  catalogOf,
  CONNECTION,
  info,
  joinsAnswer,
  keyOf,
  PLUGIN,
  refusal,
  REQUEST,
  settle,
  wireMeta,
  wireNode,
  world,
  type World,
} from '../testing';
import { CARRIERS_STATEMENT, JOINS_STATEMENT } from './catalogStatements';
import { createCheck } from './language/check';
import { REMEMBER_MS } from './model';
import { LIST_ROWS, STATEMENT_PAGE, STATEMENT_SIZES } from './statement';

// The Query view in the model: a statement is run over what the connection records and what came of it is told apart state by state, the catalogue beside it is read when the view is shown, and the text and the time of the statement live in the
// memory of the tab. The host is a fake that answers when the test says.

const FORBIDDEN = {
  type: 'omniview:resource/forbidden',
  title: 'Access denied',
  status: 403,
  detail: 'The operation could not be completed.',
  code: 'FORBIDDEN',
};
const INTERNAL = {
  type: 'omniview:internal',
  title: 'Internal error',
  status: 500,
  detail: 'The operation could not be completed.',
  code: 'INTERNAL',
  requestId: 'req_41',
};
const NOT_FOUND = {
  type: 'omniview:resource/not-found',
  title: 'Not found',
  status: 404,
  detail: 'No history was found for this request.',
  code: 'NOT_FOUND',
};
const CANCELLED = {
  type: 'omniview:cancelled',
  title: 'Cancelled',
  status: 499,
  detail: 'The operation was cancelled.',
  code: 'CANCELLED',
};

const QUERY = { plugin: PLUGIN, connection: CONNECTION, view: 'query' };
/** The Query view of a page with a resource centred, and Explore of it: what Explore reads is the graph around the resource, and none of what the Query view reads. (Explore with nothing centred is the first open, which reads what is recorded and how the kinds are joined, for its map.) */
const CENTRED_QUERY = paramsOf({ ...REQUEST, view: 'query' });
const CENTRED_EXPLORE = paramsOf(REQUEST);
const NAMES = answerRows([['n.name', 'string']], [[{ string: 'w1' }]]);

/** What the history answers to the statement that reads how the kinds are joined: widgets hold three relationships to sprockets, stored from the widget. */
const JOIN_COLUMNS: ReadonlyArray<readonly [string, string]> = [
  ['type', 'string'],
  ['src_kind', 'string'],
  ['dst_kind', 'string'],
  ['inverse', 'bool'],
  ['count', 'integer'],
  ['exact', 'bool'],
];
const JOINED = joinsAnswer([['owns', 'widgets', 'sprockets', false, 3]]);

/** What the history answers to the statement that reads which kinds carry which label keys: eight widgets carry `app`. */
const CARRIER_COLUMNS: ReadonlyArray<readonly [string, string]> = [
  ['kind', 'string'],
  ['label', 'string'],
  ['count', 'integer'],
];
const CARRIED = answerRows(CARRIER_COLUMNS, [
  [{ string: 'widgets' }, { string: 'app' }, { int: 8 }],
]);

/** A page on the Query view that is attached and has been answered what the connection records, and the kinds of the plugin. */
async function inQuery(
  options: Parameters<typeof world>[0] = {},
): Promise<World & { readonly detach: () => void }> {
  const made = world({ params: QUERY, ...options });
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
  await settle();
  return { ...made, detach };
}

const snapshot = (made: World) => made.model.getSnapshot().query;

describe('the view', () => {
  it('is named by the route, and read from it', () => {
    expect(requestOf({ view: 'query' }).request.view).toBe('query');
    expect(
      paramsOf({
        plugin: PLUGIN,
        connection: CONNECTION,
        resource: undefined,
        at: undefined,
        depth: undefined,
        compare: undefined,
        view: 'query',
      }),
    ).toMatchObject({ view: 'query' });
  });

  it('opens Explore for the name it had before it was called Query, which a saved tab or a copied link may still carry: the value is ignored, as any other the page does not know is, and the rest of the route is read', () => {
    const read = requestOf({
      plugin: PLUGIN,
      connection: CONNECTION,
      view: 'advanced',
      at: '1000000',
      compare: 'live',
    });

    expect(read.request).toMatchObject({ view: 'explore', at: '1000000', compare: 'live' });
    expect(read.ignored).toEqual(['view']);
    expect(requestOf({ view: 'sideways' }).ignored).toEqual(['view']);
  });

  it('is read without a comparison, which a statement has no use for, and the page says so', () => {
    const read = requestOf({ view: 'query', at: '1000000', compare: 'live' });

    expect(read.request).toMatchObject({ view: 'query', at: '1000000', compare: undefined });
    expect(read.ignored).toEqual(['compare']);
  });

  it('is entered from a comparison with the later end of it as the time, as turning the comparison off does', async () => {
    const made = await inQuery({
      params: {
        plugin: PLUGIN,
        connection: CONNECTION,
        resource: keyOf({ provider: PLUGIN, authority: 'a', type: 'widgets', scope: [], id: 'w1' }),
        at: '1000000',
        compare: '2000000',
      },
    });
    made.model.setView('query');

    expect(made.routes.at(-1)).toMatchObject({
      how: 'push',
      params: { view: 'query', at: '2000000' },
    });
    expect(made.routes.at(-1)?.params).not.toHaveProperty('compare');
  });
});

describe('running a statement', () => {
  it('sends the text with its line breaks as line feeds, for the connection of the page, as of now, bounded, and says it is running', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n)\r\nRETURN n.name LIMIT 5\rLIMIT 3');
    made.model.runStatement();

    expect(made.host.calls.statement.map((call) => call.request)).toEqual([
      {
        target: { pluginID: PLUGIN, route: { connection: CONNECTION } },
        text: 'MATCH (n)\nRETURN n.name LIMIT 5\nLIMIT 3',
        at: '',
        explain: false,
        maxRows: STATEMENT_PAGE,
      },
    ]);
    expect(snapshot(made)).toMatchObject({
      view: { kind: 'running' },
      sent: { text: 'MATCH (n)\nRETURN n.name LIMIT 5\nLIMIT 3', at: '' },
      changed: false,
    });
  });

  it('reads the answer into rows and says how long the call took, by the clock of the page', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n.name LIMIT 5');
    made.model.runStatement();
    made.advance(42);
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();

    const { view } = snapshot(made);
    expect(view.kind).toBe('ready');
    expect(view.kind === 'ready' ? view.envelope.rows : []).toEqual([
      [{ tag: 'string', text: 'w1' }],
    ]);
    expect(view.kind === 'ready' ? view.took : -1).toBe(42);
  });

  it('sends nothing for a statement that is empty or only space, and nothing when the page is not on the Query view', async () => {
    const made = await inQuery();
    made.model.setStatement('  \n\t ');
    made.model.runStatement();
    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).view).toEqual({ kind: 'idle' });

    const explore = await inQuery({ params: { plugin: PLUGIN, connection: CONNECTION } });
    explore.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    explore.model.runStatement();
    expect(explore.host.calls.statement).toHaveLength(0);
  });

  it('ends the run before it: only the answer of the last is delivered', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.model.setStatement('MATCH (n) RETURN n.name LIMIT 1');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(answerRows([['n', 'any']], []));
    await settle();

    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    expect(snapshot(made).view.kind).toBe('running');
    made.host.calls.statement[1]?.resolve(NAMES);
    await settle();
    expect(snapshot(made).view.kind).toBe('ready');
  });

  it('is cancelled when the person cancels: the host is told, the page says so, and an answer that comes after is dropped', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.model.cancelStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();

    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    expect(snapshot(made).view).toEqual({ kind: 'cancelled' });
  });

  it('is cancelled when the page goes while it runs, and says so when the page comes back', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.detach();

    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    expect(snapshot(made).view).toEqual({ kind: 'cancelled' });
  });

  it('keeps what the last run sent, and says the statement was changed after it ran, while it is not the text that ran', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    expect(snapshot(made).changed).toBe(false);

    made.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(snapshot(made)).toMatchObject({
      changed: true,
      sent: { text: 'MATCH (n) RETURN n LIMIT 1' },
    });
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    expect(snapshot(made).changed).toBe(false);
  });

  it('refuses in the page a statement over the host’s limit, in words of its own, and sends nothing', async () => {
    const made = await inQuery();
    made.model.setStatement(`MATCH (n) RETURN n // ${'é'.repeat(9_000)}`);
    made.model.runStatement();

    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).view).toMatchObject({
      kind: 'failed',
      problem: {
        title: 'Over 16 KiB',
        detail: 'A statement is at most 16 KiB. This one is 18 KiB.',
      },
    });
  });
});

describe('checking drafts while the last answer stays put', () => {
  it('checks the latest valid bindings and cancels at a parameter edit, a submission or the end of the page', async () => {
    const made = await inQuery();
    made.model.attachChecks(createCheck);
    made.model.setStatement('MATCH (w)\r\nRETURN w LIMIT $n');
    made.advance(500);
    expect(made.host.calls.statement).toHaveLength(0);

    made.model.setStatementParam('n', '3');
    made.advance(500);
    const first = made.host.calls.statement[0];
    expect(first?.request).toMatchObject({
      text: 'MATCH (w)\nRETURN w LIMIT $n',
      explain: true,
      params: { n: 3 },
    });
    made.model.setStatementParam('n', '4');
    expect(first?.cancelled()).toBe(true);
    made.advance(500);
    made.model.runStatement();
    expect(made.host.calls.statement[1]?.cancelled()).toBe(true);
    expect(made.host.calls.statement[2]?.request).toMatchObject({
      explain: false,
      params: { n: 4 },
    });
    made.model.setStatementParam('n', '5');
    made.advance(500);
    expect(made.host.calls.statement[2]?.cancelled()).toBe(false);
    made.detach();
    expect(made.host.calls.statement[3]?.cancelled()).toBe(true);
  });

  it('checks a draft restored after cancellation and invalidates both pending and published diagnostics as the time changes', async () => {
    const made = await inQuery({ params: { ...QUERY, at: '1500000' } });
    const detach = made.model.attachChecks(createCheck);
    const text = 'MATCH (w:widgets) RETURN w.nme';
    made.model.setStatement(text);
    made.model.runStatement();
    made.model.cancelStatement();
    made.model.setStatement(`${text} `);
    made.model.setStatement(text);
    made.advance(500);
    const shown = made.host.calls.statement[1];
    expect(shown?.request).toMatchObject({ text, at: '1500000', explain: true });

    made.model.setStatementAt('live');
    expect(shown?.cancelled()).toBe(true);
    shown?.resolve(refusal('Past', 1, 1));
    await settle();
    expect(snapshot(made).markers).toEqual([]);
    made.advance(500);
    const live = made.host.calls.statement[2];
    expect(live?.request).toMatchObject({ text, at: '', explain: true });
    live?.resolve(refusal('Now', 1, 2));
    await settle();
    expect(snapshot(made).checked).toMatchObject({ message: 'Now' });

    made.model.setStatementAt('shown');
    expect(snapshot(made).markers).toEqual([]);
    made.advance(500);
    made.model.setRoute({ ...QUERY, at: '2000000' });
    expect(made.host.calls.statement[3]?.cancelled()).toBe(true);
    made.advance(500);
    expect(made.host.calls.statement[4]?.request.at).toBe('2000000');
    detach();
    expect(made.host.calls.statement[4]?.cancelled()).toBe(true);
  });

  it('never publishes a check as a result or changes a budget, and never reads in a hidden editor', async () => {
    const made = await inQuery();
    made.model.attachChecks(createCheck);
    made.model.setStatement('MATCH (w) RETURN w LIMIT 3');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    const shown = snapshot(made);
    made.model.setStatement('MATCH (w) RETURN w LIMIT 4');
    made.advance(500);
    made.host.calls.statement[1]?.resolve({
      ...NAMES,
      budget: { unbounded: false, rows: 100, anchors: 1, operations: 2, rounds: 3 },
    });
    await settle();
    expect(snapshot(made).checked).toBeNull();
    expect(snapshot(made).view).toBe(shown.view);
    expect(snapshot(made).sent).toBe(shown.sent);
    expect(snapshot(made).rowLimit).toBe(shown.rowLimit);
    made.model.setStatement('MATCH (w) RETURN w LIMIT 5');
    made.model.setRoute(CENTRED_EXPLORE);
    made.advance(500);
    expect(made.host.calls.statement).toHaveLength(2);
  });
});

describe('parameters of a run and its plan', () => {
  it('never silently rounds a parameter, including a number nested in a list or map', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN $p');
    made.model.setStatementParam('p', '[{"n":9007199254740993}]');
    made.model.explainStatement();
    expect(made.host.calls.statement).toEqual([]);
    expect(snapshot(made).view).toMatchObject({
      kind: 'refused',
      parameter: 'p',
      message: 'Unsafe integer: $p',
    });
    made.model.setStatementParam('p', '9007199254740991');
    made.model.runStatement();
    expect(made.host.calls.statement[0]?.request.params).toEqual({ p: Number.MAX_SAFE_INTEGER });
  });

  it('sends a leading EXPLAIN through the plan path, skipping comments but not treating names and strings as commands', async () => {
    const made = await inQuery();
    for (const [text, explain] of [
      [' // note\n /* before */ eXpLaIn MATCH (n) RETURN n LIMIT 1', true],
      ['/* EXPLAIN */ MATCH (n) RETURN $名', false],
      ['`EXPLAIN` MATCH (n) RETURN n', false],
      ['MATCH (n) RETURN "EXPLAIN"', false],
      ['EXPLAINER MATCH (n) RETURN n', false],
    ] as const) {
      made.model.setStatement(text);
      made.model.runStatement();
      expect(made.host.calls.statement.at(-1)?.request).toMatchObject({ text, explain });
    }
  });

  it('retains the table after a cancelled or failed explanation and retries the shown inputs, never later edits', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN $name');
    made.model.setStatementParam('name', '"first"');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    made.model.setStatementParam('name', '"second"');
    made.model.showStatementResult(true);
    made.model.cancelStatement();
    expect(snapshot(made)).toMatchObject({
      paired: { result: NAMES },
      changed: true,
      view: { kind: 'cancelled' },
    });
    made.model.retryStatement();
    expect(made.host.calls.statement[2]?.request).toMatchObject({
      params: { name: 'first' },
      explain: true,
    });
    made.host.calls.statement[2]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made).view.kind).toBe('failed');
    made.model.showStatementResult(false);
    expect(snapshot(made)).toMatchObject({
      changed: true,
      params: { name: '"second"' },
      view: { result: NAMES },
      sent: { explain: false, params: { name: 'first' } },
    });
    expect(made.host.calls.statement).toHaveLength(3);
  });

  it('keeps names reserved by the tab as real parameters, never as inherited values or prototype assignments', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN $constructor, $__proto__');
    made.model.explainStatement();
    expect(snapshot(made).view).toMatchObject({ kind: 'refused', message: 'Missing $constructor' });

    made.model.setStatementParam('constructor', 'true');
    made.model.setStatementParam('__proto__', '"kept"');
    made.model.runStatement();
    expect(JSON.stringify(made.host.calls.statement[0]?.request.params)).toBe(
      '{"constructor":true,"__proto__":"kept"}',
    );
    const again = await inQuery({ memory: made.memory.read() });
    again.model.runStatement();
    expect(JSON.stringify(again.host.calls.statement[0]?.request.params)).toBe(
      '{"constructor":true,"__proto__":"kept"}',
    );
  });

  it('explains the shown rows, never the edited draft, when choosing Plan and drops that pairing on new inputs', async () => {
    const made = await inQuery();
    const text = 'MATCH (n) WHERE n.name = $name RETURN n.name';
    made.model.setStatement(text);
    made.model.setStatementParam('name', '"first"');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();

    made.model.setStatementParam('name', '"second"');
    made.model.showStatementResult(true);
    expect(made.host.calls.statement[1]?.request).toMatchObject({
      text,
      explain: true,
      params: { name: 'first' },
    });
    made.host.calls.statement[1]?.resolve(
      answerRows([['operation', 'string']], [[{ string: 'Scan' }]]),
    );
    await settle();
    expect(snapshot(made)).toMatchObject({
      changed: true,
      paired: { result: NAMES },
      sent: { explain: true },
    });
    made.model.showStatementResult(false);
    expect(snapshot(made)).toMatchObject({
      changed: true,
      sent: { explain: false },
      view: { result: NAMES },
    });
    expect(made.host.calls.statement).toHaveLength(2);

    made.model.explainStatement();
    expect(made.host.calls.statement[2]?.request).toMatchObject({
      text,
      explain: true,
      params: { name: 'second' },
    });
    made.host.calls.statement[2]?.resolve(
      answerRows([['operation', 'string']], [[{ string: 'Filter' }]]),
    );
    await settle();
    made.model.showStatementResult(false);
    expect(snapshot(made)).toMatchObject({
      paired: undefined,
      changed: false,
      sent: { explain: true },
    });
    expect(made.host.calls.statement).toHaveLength(3);
  });

  it('binds only names in the statement, once, as JSON values, and keeps drafts in this tab only', async () => {
    const made = await inQuery();
    const text =
      "MATCH (n:`$type` {name: $name}) // $other\nWHERE n.labels.tag IN $tags /* $ignore */ RETURN $name, '$key' LIMIT $n";
    made.model.setStatement(text);
    made.model.setStatementParam('name', '"east"');
    made.model.setStatementParam('tags', '["first", "second"]');
    made.model.setStatementParam('n', '4');
    made.model.explainStatement();

    expect(made.host.calls.statement.map((call) => call.request)).toEqual([
      {
        target: { pluginID: PLUGIN, route: { connection: CONNECTION } },
        text,
        at: '',
        explain: true,
        params: { name: 'east', tags: ['first', 'second'], n: 4 },
        maxRows: 500,
      },
    ]);
    const again = await inQuery({ memory: made.memory.writes.at(-1) });
    again.model.setStatement('MATCH (n) RETURN n.name LIMIT $n');
    again.model.runStatement();
    expect(again.host.calls.statement[0]?.request).toMatchObject({
      explain: false,
      params: { n: 4 },
    });
    expect(again.host.calls.statement[0]?.request.params).toEqual({ n: 4 });
    expect(snapshot(await inQuery()).params).toEqual({});
  });

  it('points at the missing value, even after a line break and a non-BMP character, and never sends an invalid value', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n)\r\nRETURN "𠀀", $name');
    made.model.runStatement();
    expect(snapshot(made).view).toMatchObject({
      kind: 'refused',
      line: 2,
      column: 13,
      message: 'Missing $name',
    });
    expect(snapshot(made).markers[0]).toMatchObject({
      startLineNumber: 2,
      startColumn: 14,
      endColumn: 19,
    });
    made.model.setStatementParam('name', '{bad');
    expect(snapshot(made).markers).toEqual([]);
    made.model.explainStatement();
    expect(snapshot(made).view).toMatchObject({ kind: 'refused', message: 'Invalid JSON: $name' });
    made.model.setStatementParam('name', '[1e999]');
    made.model.runStatement();
    expect(made.host.calls.statement).toHaveLength(0);
    made.model.setStatementParam('name', 'null');
    made.model.runStatement();
    expect(made.host.calls.statement[0]?.request.params).toEqual({ name: null });
  });

  it('applies the 16 KiB limit to the complete UTF-8 object, including quotes and keys, and cancels a superseded run', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN $p');
    const exact = 'é'.repeat((16 * 1024 - '{"p":""}'.length) / 2);
    made.model.setStatementParam('p', JSON.stringify(exact));
    made.model.runStatement();
    expect(made.host.calls.statement[0]?.request.params).toEqual({ p: exact });
    made.model.setStatementParam('p', JSON.stringify(`${exact}x`));
    made.model.explainStatement();
    expect(made.host.calls.statement).toHaveLength(1);
    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    expect(snapshot(made).view).toMatchObject({
      kind: 'refused',
      message: 'Parameters over 16 KiB',
    });
  });

  it('uses the original values and mode to page, even while the parameter has an unsent edit', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) WHERE n.name = $name RETURN n');
    made.model.setStatementParam('name', '"first"');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    made.model.setStatementParam('name', '"second"');
    expect(snapshot(made).changed).toBe(true);
    made.model.setStatementRows(100);
    expect(made.host.calls.statement[1]?.request).toMatchObject({
      params: { name: 'first' },
      maxRows: 100,
      explain: false,
    });
    made.host.calls.statement[1]?.resolve(NAMES);
    await settle();
    made.model.setStatementParam('name', '"first"');
    expect(snapshot(made).changed).toBe(false);
    made.model.explainStatement();
    made.host.calls.statement[2]?.resolve(NAMES);
    await settle();
    made.model.setStatementRows(500);
    expect(made.host.calls.statement[3]?.request).toMatchObject({
      params: { name: 'first' },
      maxRows: 500,
      explain: true,
    });
  });
});

describe('the rows a statement is asked for', () => {
  /** An answer of `count` rows that says the rows are what cut it, at `limit`. */
  const cutAt = (count: number, limit: number) =>
    answerRows(
      [['n.name', 'string']],
      Array.from({ length: count }, (_, index) => [{ string: `w${String(index)}` }]),
      { meta: { complete: false, truncated: ['rows'], maxRows: limit } },
    );
  /** The page with a statement run, and the first read answered with a cut at 500 rows. */
  const cut = async (
    options: Parameters<typeof inQuery>[0] = {},
    text = 'MATCH (n) RETURN n.name',
  ) => {
    const made = await inQuery(options);
    made.model.setStatement(text);
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(cutAt(500, 500));
    await settle();
    return made;
  };

  const rowsOf = (made: World): number => {
    const { view } = snapshot(made);
    return view.kind === 'ready' ? view.envelope.rows.length : -1;
  };

  it('is a page of 500 rows unless the person chose another size, and the steps are the ones of the ladder up to the most the host returns', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n.name');
    made.model.runStatement();

    expect(made.host.calls.statement.map((call) => call.request.maxRows)).toEqual([500]);
    expect(snapshot(made)).toMatchObject({ rows: 500, again: false, sent: { rows: 500 } });
    expect(STATEMENT_PAGE).toBe(500);
    expect(STATEMENT_SIZES).toEqual([100, 500, 1_000, 5_000, 10_000]);
  });

  it('starts both lists within the guest budget and applies a returned bound to lists, saved page sizes and Load more', async () => {
    const made = await inQuery({ memory: { statementRows: 5_000 } });
    const budget = { unbounded: false, rounds: 2, operations: 6, anchors: 50, rows: 100 };
    made.host.calls.joins[0]?.resolve({ ...JOINED, budget });
    made.host.calls.carriers[0]?.resolve(CARRIED);
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();

    made.model.retry('catalog');
    expect(made.host.calls.joins.map((call) => call.request.maxRows)).toEqual([500, 100]);
    expect(made.host.calls.carriers.map((call) => call.request.maxRows)).toEqual([500, 100]);

    made.model.setStatement('MATCH (n) RETURN n.name');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve({ ...cutAt(100, 100), budget });
    await settle();
    made.model.loadMoreRows();
    made.model.setStatementRows(1_000);

    expect(made.host.calls.statement.map((call) => call.request.maxRows)).toEqual([100]);
    expect(snapshot(made)).toMatchObject({ rows: 100, sent: { rows: 100 } });
  });

  it('uses the full list size once an answer says the caller is unbounded', async () => {
    const made = await inQuery();
    made.host.calls.carriers[0]?.resolve({
      ...CARRIED,
      budget: { unbounded: true, rounds: 0, operations: 0, anchors: 0, rows: 0 },
    });
    made.host.calls.joins[0]?.resolve(JOINED);
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();

    made.model.retry('catalog');
    expect(made.host.calls.joins[1]?.request.maxRows).toBe(LIST_ROWS);
    expect(made.host.calls.carriers[1]?.request.maxRows).toBe(LIST_ROWS);
  });

  /** An answer of the list of how the kinds are joined, or of the label keys they carry, of `count` rows that the history says the rows are what cut, at `limit`. */
  const joinsCutAt = (count: number, limit: number) =>
    joinsAnswer(
      Array.from(
        { length: count },
        (_, index) => ['owns', `k${String(index)}`, 'sprockets', false, 3] as const,
      ),
      { meta: { complete: false, truncated: ['rows'], maxRows: limit } },
    );
  const carriersCutAt = (count: number, limit: number) =>
    answerRows(
      CARRIER_COLUMNS,
      Array.from({ length: count }, (_, index) => [
        { string: `k${String(index)}` },
        { string: 'app' },
        { int: 8 },
      ]),
      { meta: { complete: false, truncated: ['rows'], maxRows: limit } },
    );
  const UNBOUNDED = { unbounded: true, rounds: 0, operations: 0, anchors: 0, rows: 0 };
  const GUEST = { unbounded: false, rounds: 2, operations: 6, anchors: 50, rows: 500 };

  it('reads a list that the first page size cut once more, for the host’s own, when the answer says the caller is unbounded, and then reads nothing again', async () => {
    const made = await inQuery();
    expect(made.host.calls.joins.map((call) => call.request.maxRows)).toEqual([STATEMENT_PAGE]);
    expect(made.host.calls.carriers.map((call) => call.request.maxRows)).toEqual([STATEMENT_PAGE]);

    made.host.calls.joins[0]?.resolve({
      ...joinsCutAt(STATEMENT_PAGE, STATEMENT_PAGE),
      budget: UNBOUNDED,
    });
    made.host.calls.carriers[0]?.resolve({
      ...carriersCutAt(STATEMENT_PAGE, STATEMENT_PAGE),
      budget: UNBOUNDED,
    });
    await settle();

    expect(made.host.calls.joins.map((call) => call.request.maxRows)).toEqual([
      STATEMENT_PAGE,
      LIST_ROWS,
    ]);
    expect(made.host.calls.carriers.map((call) => call.request.maxRows)).toEqual([
      STATEMENT_PAGE,
      LIST_ROWS,
    ]);

    made.host.calls.joins[1]?.resolve({ ...joinsCutAt(LIST_ROWS, LIST_ROWS), budget: UNBOUNDED });
    made.host.calls.carriers[1]?.resolve({
      ...carriersCutAt(LIST_ROWS, LIST_ROWS),
      budget: UNBOUNDED,
    });
    await settle();

    expect(made.host.calls.joins).toHaveLength(2);
    expect(made.host.calls.carriers).toHaveLength(2);
  });

  it('does not read a list again that the rows did not cut, or that was cut for a caller that has a budget', async () => {
    const unbounded = await inQuery();
    unbounded.host.calls.joins[0]?.resolve({ ...JOINED, budget: UNBOUNDED });
    unbounded.host.calls.carriers[0]?.resolve({
      ...carriersCutAt(STATEMENT_PAGE, STATEMENT_PAGE),
      budget: UNBOUNDED,
    });
    await settle();

    expect(unbounded.host.calls.joins).toHaveLength(1);
    expect(unbounded.host.calls.carriers).toHaveLength(2);

    const guest = await inQuery();
    guest.host.calls.joins[0]?.resolve({
      ...joinsCutAt(STATEMENT_PAGE, STATEMENT_PAGE),
      budget: GUEST,
    });
    guest.host.calls.carriers[0]?.resolve({
      ...carriersCutAt(STATEMENT_PAGE, STATEMENT_PAGE),
      budget: GUEST,
    });
    await settle();

    expect(guest.host.calls.joins).toHaveLength(1);
    expect(guest.host.calls.carriers).toHaveLength(1);
  });

  it('climbs a step for each Load more, over the statement and the time it was read with, up to the most the host returns, and then does nothing', async () => {
    const made = await cut();
    for (const [index, size] of [1_000, 5_000, 10_000].entries()) {
      made.model.loadMoreRows();
      expect(made.host.calls.statement).toHaveLength(index + 2);
      expect(made.host.calls.statement[index + 1]?.request).toMatchObject({
        text: 'MATCH (n) RETURN n.name',
        at: '',
        maxRows: size,
      });
      made.host.calls.statement[index + 1]?.resolve(cutAt(size, size));
      await settle();
      expect(rowsOf(made)).toBe(size);
    }

    expect(snapshot(made)).toMatchObject({ rows: 10_000, again: false, sent: { rows: 10_000 } });
    made.model.loadMoreRows();
    expect(made.host.calls.statement).toHaveLength(4);
  });

  it('asks for one read at a time: Load more does nothing while the read it started is in flight, and the answer stays in view until the new one comes', async () => {
    const made = await cut();
    made.model.loadMoreRows();
    made.model.loadMoreRows();
    made.model.loadMoreRows();
    made.model.cancelStatement();

    expect(made.host.calls.statement.map((call) => call.request.maxRows)).toEqual([500, 1_000]);
    expect(snapshot(made)).toMatchObject({ again: true, view: { kind: 'ready' } });
    expect(rowsOf(made)).toBe(500);

    made.host.calls.statement[1]?.resolve(cutAt(1_000, 1_000));
    await settle();
    expect(snapshot(made)).toMatchObject({ again: false, view: { kind: 'ready' } });
    expect(rowsOf(made)).toBe(1_000);
  });

  it('reads the answer that is shown again for a page size that is chosen, over the text and the time that it was read with and not over the text in the editor', async () => {
    const made = await cut({ params: { ...QUERY, at: '1500000' } });
    made.model.setStatement('MATCH (n) RETURN n.name LIMIT 2');
    made.model.setStatementRows(100);

    expect(made.host.calls.statement.map((call) => call.request)).toMatchObject([
      { maxRows: 500 },
      { text: 'MATCH (n) RETURN n.name', at: '1500000', maxRows: 100 },
    ]);
    expect(snapshot(made)).toMatchObject({
      again: true,
      rows: 100,
      text: 'MATCH (n) RETURN n.name LIMIT 2',
      changed: true,
      sent: { text: 'MATCH (n) RETURN n.name', rows: 100 },
    });
    made.host.calls.statement[1]?.resolve(cutAt(100, 100));
    await settle();

    expect(snapshot(made)).toMatchObject({ again: false, changed: true });
    expect(rowsOf(made)).toBe(100);
  });

  it('ends a read that a choice of size started, and starts the one for the size chosen after it', async () => {
    const made = await cut();
    made.model.setStatementRows(100);
    made.model.setStatementRows(5_000);

    expect(made.host.calls.statement[1]?.cancelled()).toBe(true);
    expect(made.host.calls.statement.map((call) => call.request.maxRows)).toEqual([
      500, 100, 5_000,
    ]);
    made.host.calls.statement[1]?.resolve(cutAt(100, 100));
    made.host.calls.statement[2]?.resolve(cutAt(5_000, 5_000));
    await settle();
    expect(rowsOf(made)).toBe(5_000);
  });

  it('keeps the size for the runs that follow, and in the memory of the tab, which opens with it and with 500 when it holds a size that is not a step', async () => {
    const made = await cut();
    made.model.setStatementRows(1_000);
    made.host.calls.statement[1]?.resolve(cutAt(1_000, 1_000));
    await settle();
    made.model.runStatement();

    expect(made.host.calls.statement.map((call) => call.request.maxRows)).toEqual([
      500, 1_000, 1_000,
    ]);
    expect(made.memory.writes.at(-1)).toMatchObject({ statementRows: 1_000 });
    expect(snapshot(await inQuery({ memory: { statementRows: 5_000 } })).rows).toBe(5_000);
    expect(snapshot(await inQuery({ memory: { statementRows: 250 } })).rows).toBe(500);
    expect(snapshot(await inQuery({ memory: { statementRows: '1000' } })).rows).toBe(500);
  });

  it('sends nothing for a size that is chosen before there is an answer, and asks for it in the first run; and nothing for a size that is not a step, or is the one that is chosen', async () => {
    const made = await inQuery();
    made.model.setStatementRows(100);
    made.model.setStatementRows(250);
    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).rows).toBe(100);

    made.model.setStatement('MATCH (n) RETURN n.name');
    made.model.runStatement();
    expect(made.host.calls.statement.map((call) => call.request.maxRows)).toEqual([100]);
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    made.model.setStatementRows(100);
    expect(made.host.calls.statement).toHaveLength(1);
  });

  it('does nothing for Load more before an answer, for one that is whole, and for one that something other than the rows cut, or the statement’s own LIMIT held', async () => {
    const before = await inQuery();
    before.model.setStatement('MATCH (n) RETURN n.name');
    before.model.runStatement();
    before.model.loadMoreRows();
    expect(before.host.calls.statement).toHaveLength(1);

    const answers = [
      NAMES,
      answerRows([['n.name', 'string']], [[{ string: 'w1' }]], {
        meta: { complete: false, truncated: ['scan'], maxRows: 500 },
      }),
      answerRows(
        [['n.name', 'string']],
        Array.from({ length: 500 }, (_, index) => [{ string: `w${String(index)}` }]),
        { meta: { complete: false, truncated: ['scan'], maxRows: 500 } },
      ),
      answerRows(
        [['n.name', 'string']],
        Array.from({ length: 500 }, (_, index) => [{ string: `w${String(index)}` }]),
        { meta: { complete: false, limitReached: true, maxRows: 500 } },
      ),
    ];
    for (const answer of answers) {
      const made = await inQuery();
      made.model.setStatement('MATCH (n) RETURN n.name LIMIT 500');
      made.model.runStatement();
      made.host.calls.statement[0]?.resolve(answer);
      await settle();
      made.model.loadMoreRows();
      expect(made.host.calls.statement).toHaveLength(1);
    }
  });

  it('says a read that failed as the failure it is, in place of the answer that was shown', async () => {
    const made = await cut();
    made.model.loadMoreRows();
    made.host.calls.statement[1]?.reject(INTERNAL);
    await settle();

    expect(snapshot(made)).toMatchObject({ again: false, view: { kind: 'failed' } });
  });

  it('is ended by a run of the person, which says it is running as any run does, and by the page going, which leaves the answer that was shown', async () => {
    const run = await cut();
    run.model.loadMoreRows();
    run.model.runStatement();
    expect(run.host.calls.statement[1]?.cancelled()).toBe(true);
    expect(snapshot(run)).toMatchObject({ again: false, view: { kind: 'running' } });

    const gone = await cut();
    gone.model.loadMoreRows();
    gone.detach();
    expect(gone.host.calls.statement[1]?.cancelled()).toBe(true);
    expect(snapshot(gone)).toMatchObject({ again: false, view: { kind: 'ready' } });
  });
});

describe('what came of a statement', () => {
  const run = async (
    text = 'MATCH (n) RETURN n LIMIT 1',
    options: Parameters<typeof inQuery>[0] = {},
  ) => {
    const made = await inQuery(options);
    made.model.setStatement(text);
    made.model.runStatement();
    return made;
  };

  it('is a refusal with its place when the host says where the statement is wrong, and the place is marked in the text it refused', async () => {
    const made = await run('MATCH (n)\nRETRUN n');
    made.host.calls.statement[0]?.resolve(refusal('Expected RETURN.', 2, 1));
    await settle();

    expect(snapshot(made).view).toMatchObject({
      kind: 'refused',
      message: 'Expected RETURN.',
      line: 2,
      column: 1,
    });
    expect(snapshot(made).markers).toEqual([
      {
        startLineNumber: 2,
        startColumn: 1,
        endColumn: 2,
        severity: 'error',
        message: 'Expected RETURN.',
      },
    ]);
  });

  it('has no marker for a refusal that names no place, and keeps the message', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve(refusal('The statement is not valid.', 0, 0));
    await settle();

    expect(snapshot(made).view).toMatchObject({
      kind: 'refused',
      message: 'The statement is not valid.',
    });
    expect(snapshot(made).markers).toEqual([]);
  });

  it('keeps the markers of a refusal while the text is the one it refused, and the same array, and drops them at the first edit', async () => {
    const made = await run('MATCH (n)\nRETRUN n');
    made.host.calls.statement[0]?.resolve(refusal('Expected RETURN.', 2, 1));
    await settle();
    const first = snapshot(made).markers;
    made.model.setStatementAt('live');

    expect(snapshot(made).markers).toBe(first);
    made.model.setStatement('MATCH (n)\nRETURN n');
    expect(snapshot(made).markers).toEqual([]);
    expect(snapshot(made).view.kind).toBe('refused');
  });

  it('is a denial for the refusal of the class `FORBIDDEN`, and for no other', async () => {
    const denied = await run();
    denied.host.calls.statement[0]?.reject(FORBIDDEN);
    await settle();
    expect(snapshot(denied).view.kind).toBe('denied');

    // The gateway of a remote window answers with an error of its own, which is no class of the host: it is a failure, said as one.
    const gateway = await run();
    gateway.host.calls.statement[0]?.reject(new Error('Forbidden by the audit policy'));
    await settle();
    expect(snapshot(gateway).view).toMatchObject({ kind: 'failed' });
  });

  it('is a failure in the host’s words, with the request’s id, for an internal fault: also the one the host says of an answer that breaks what its seam says, which it words as every internal fault', async () => {
    const made = await run();
    made.host.calls.statement[0]?.reject(INTERNAL);
    await settle();

    expect(snapshot(made).view).toEqual({
      kind: 'failed',
      problem: {
        kind: 'other',
        title: 'Internal error',
        detail: 'The operation could not be completed.',
        requestId: 'req_41',
      },
    });
  });

  it('is cancelled when the host says it ended the call', async () => {
    const made = await run();
    made.host.calls.statement[0]?.reject(CANCELLED);
    await settle();

    expect(snapshot(made).view).toEqual({ kind: 'cancelled' });
  });

  it('has no history to read when the time that was asked is before the history starts and the host has none for it, and is the host’s failure when it is not', async () => {
    const before = await run('MATCH (n) RETURN n LIMIT 1', { params: { ...QUERY, at: '500000' } });
    before.host.calls.statement[0]?.reject(NOT_FOUND);
    await settle();
    expect(before.host.calls.statement[0]?.request.at).toBe('500000');
    expect(snapshot(before).view).toEqual({ kind: 'before-start', start: '1000000' });

    const now = await run();
    now.host.calls.statement[0]?.reject(NOT_FOUND);
    await settle();
    expect(snapshot(now).view).toMatchObject({
      kind: 'failed',
      problem: { kind: 'not-found', detail: 'No history was found for this request.' },
    });
  });

  it('is unreadable when the answer is not what the envelope says, and is never drawn as an empty table', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve({
      envelopeVersion: 3,
      envelope: {
        version: 3,
        columns: [{ name: 'n', type: 'node' }],
        rows: [[{ node: 3 }]],
        graph: { nodes: [], edges: [] },
        meta: wireMeta(),
      },
      diagnostic: null,
      skipped: [],
    });
    await settle();

    expect(snapshot(made).view).toEqual({ kind: 'unreadable' });
  });

  it('is of a version the page does not know when the answer says so, in the answer or in the envelope', async () => {
    const answer = await run();
    answer.host.calls.statement[0]?.resolve({
      envelopeVersion: 4,
      envelope: { version: 4 },
      diagnostic: null,
      skipped: [],
    });
    await settle();
    expect(snapshot(answer).view).toEqual({ kind: 'version' });

    const inside = await run();
    inside.host.calls.statement[0]?.resolve({
      envelopeVersion: 3,
      envelope: { version: 4 },
      diagnostic: null,
      skipped: [],
    });
    await settle();
    expect(snapshot(inside).view).toEqual({ kind: 'version' });
  });

  it('is read with the nodes it names, which a link to them is made from', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve(
      answerRows([['n', 'node']], [[{ node: 0 }]], {
        graph: { nodes: [wireNode('widgets', 'w1')], edges: [] },
      }),
    );
    await settle();

    const { view } = snapshot(made);
    expect(view.kind === 'ready' ? view.envelope.rows[0]?.[0] : undefined).toMatchObject({
      tag: 'node',
      node: { resource: wireNode('widgets', 'w1').resource, unresolved: false },
    });
  });

  it('is forgotten when the page is about another connection, with the list of what is recorded, how its kinds are joined and which of them carry which label keys', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.joins[0]?.resolve(JOINED);
    made.host.calls.carriers[0]?.resolve(CARRIED);
    await settle();
    expect(snapshot(made).joins).toHaveLength(1);
    expect(snapshot(made).carriers).toHaveLength(1);
    made.model.chooseConnection(PLUGIN, 'south');

    expect(snapshot(made)).toMatchObject({
      view: { kind: 'idle' },
      sent: undefined,
      catalog: { kind: 'idle' },
      joins: [],
      carriers: [],
      provider: '',
    });
    // What was typed is the person’s, and stays.
    expect(snapshot(made).text).toBe('MATCH (n) RETURN n LIMIT 1');
  });
});

describe('the time a statement reads as of', () => {
  it('is the time the page shows when it shows a past one, and now when it shows now', async () => {
    const past = await inQuery({ params: { ...QUERY, at: '1500000' } });
    past.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    past.model.runStatement();

    expect(snapshot(past).at).toBe('1500000');
    expect(past.host.calls.statement[0]?.request.at).toBe('1500000');
    expect(snapshot(past).sent).toEqual({
      text: 'MATCH (n) RETURN n LIMIT 1',
      at: '1500000',
      rows: STATEMENT_PAGE,
      explain: false,
    });

    const now = await inQuery();
    now.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    now.model.runStatement();
    expect(now.host.calls.statement[0]?.request.at).toBe('');
  });

  it('is now when the person chooses now, with the time shown unchanged in the route, and the choice stays in the memory of the tab', async () => {
    const made = await inQuery({ params: { ...QUERY, at: '1500000' } });
    made.model.setStatementAt('live');
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();

    expect(made.host.calls.statement[0]?.request.at).toBe('');
    expect(made.model.getSnapshot().request.at).toBe('1500000');
    expect(made.memory.writes.at(-1)).toMatchObject({ statementAt: 'live' });
  });
});

describe('the text of the statement in the memory of the tab', () => {
  it('opens as it was left', async () => {
    const made = await inQuery({
      memory: {
        statementTabs: [{ id: '1', statement: 'MATCH (n) RETURN n LIMIT 9', params: [] }],
        statementTab: '1',
        statementAt: 'live',
      },
    });

    expect(snapshot(made).text).toBe('MATCH (n) RETURN n LIMIT 9');
    expect(made.model.getSnapshot().ui.statementAt).toBe('live');
  });

  it('opens empty when the memory holds something else than text', async () => {
    const made = await inQuery({
      memory: { statementTabs: [{ id: '1', statement: 7, params: [] }], statementAt: 'sometime' },
    });

    expect(snapshot(made).text).toBe('');
    expect(made.model.getSnapshot().ui.statementAt).toBe('shown');
  });

  it('is written when typing rests, once for what was typed, and at once when the statement is run or the page goes', async () => {
    const made = await inQuery();
    made.model.setStatement('M');
    made.model.setStatement('MA');
    expect(made.memory.writes).not.toContainEqual(
      expect.objectContaining({ statementTabs: [expect.objectContaining({ statement: 'MA' })] }),
    );

    made.timers.rest();
    expect(made.memory.writes.at(-1)).toMatchObject({ statementTabs: [{ statement: 'MA' }] });
    expect(REMEMBER_MS).toBeGreaterThan(0);

    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    expect(made.memory.writes.at(-1)).toMatchObject({
      statementTabs: [{ statement: 'MATCH (n) RETURN n LIMIT 1' }],
    });

    made.model.setStatement('MATCH (n) RETURN n LIMIT 7');
    made.detach();
    expect(made.memory.writes.at(-1)).toMatchObject({
      statementTabs: [{ statement: 'MATCH (n) RETURN n LIMIT 7' }],
    });
  });
});

describe('what the history holds, beside the statement', () => {
  it('is read when the Query view is shown, for the connection of the page, and not in another view', async () => {
    const explore = await inQuery({ params: CENTRED_EXPLORE });
    expect(explore.host.calls.catalog).toHaveLength(0);

    const made = await inQuery();
    expect(made.host.calls.catalog.map((call) => call.request)).toEqual([
      { target: { pluginID: PLUGIN, route: { connection: CONNECTION } } },
    ]);
    expect(snapshot(made).catalog).toEqual({ kind: 'loading' });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    expect(snapshot(made).catalog).toEqual({
      kind: 'ready',
      catalog: catalogOf(),
      stale: undefined,
    });
  });

  it('is read when the person comes to the view from another, and the list read before stays while it is read again', async () => {
    const made = await inQuery({ params: CENTRED_QUERY });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.setView('explore');
    expect(made.host.calls.catalog[0]?.cancelled()).toBe(false);
    made.model.setView('query');

    expect(made.host.calls.catalog).toHaveLength(2);
    expect(snapshot(made).catalog).toMatchObject({ kind: 'ready', stale: undefined });
  });

  it('says it failed, and reads again when asked', async () => {
    const made = await inQuery();
    made.host.calls.catalog[0]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made).catalog).toMatchObject({
      kind: 'failed',
      problem: { title: 'Internal error' },
    });

    made.model.retry('catalog');
    expect(made.host.calls.catalog).toHaveLength(2);
    expect(snapshot(made).catalog).toEqual({ kind: 'loading' });
  });

  it('keeps the last list and says the read after it failed', async () => {
    const made = await inQuery();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.retry('catalog');
    made.host.calls.catalog[1]?.reject(INTERNAL);
    await settle();

    expect(snapshot(made).catalog).toMatchObject({
      kind: 'ready',
      catalog: catalogOf(),
      stale: { title: 'Internal error' },
    });
  });

  it('has the provider that serves the kinds, which a link to a resource of an answer names', async () => {
    const made = await inQuery();

    expect(snapshot(made).provider).toBe(PLUGIN);
  });
});

describe('how the kinds are joined, which the examples are made from', () => {
  it('is read with the list of what is recorded, by a statement of the page’s own that is no run of the person’s, and none is made of the person’s statement', async () => {
    const made = await inQuery();

    expect(made.host.calls.joins.map((call) => call.request)).toEqual([
      {
        target: { pluginID: PLUGIN, route: { connection: CONNECTION } },
        text: JOINS_STATEMENT,
        at: '',
        explain: false,
        maxRows: STATEMENT_PAGE,
      },
    ]);
    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).joins).toEqual([]);
    made.host.calls.joins[0]?.resolve(JOINED);
    await settle();

    expect(snapshot(made).joins).toEqual([
      { type: 'owns', from: 'widgets', to: 'sprockets', inverse: false, count: 3, exact: true },
    ]);
  });

  it('is not read in another view, and the read ends when the view is left', async () => {
    const explore = await inQuery({ params: CENTRED_EXPLORE });
    expect(explore.host.calls.joins).toHaveLength(0);

    const made = await inQuery({ params: CENTRED_QUERY });
    made.model.setView('explore');
    expect(made.host.calls.joins[0]?.cancelled()).toBe(true);
  });

  it('are none, and no failure of the list, when the history refuses the statement, fails, or answers in a form the page does not read', async () => {
    const made = await inQuery();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.joins[0]?.resolve(refusal('a statement starts with MATCH or CALL', 1, 1));
    await settle();
    expect(snapshot(made)).toMatchObject({
      joins: [],
      catalog: { kind: 'ready', stale: undefined },
    });

    made.model.retry('catalog');
    made.host.calls.catalog[1]?.resolve(catalogOf());
    made.host.calls.joins[1]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made)).toMatchObject({
      joins: [],
      catalog: { kind: 'ready', stale: undefined },
    });

    made.model.retry('catalog');
    made.host.calls.joins[2]?.resolve({
      envelopeVersion: 9,
      envelope: { version: 9 },
      diagnostic: null,
      skipped: [],
    });
    await settle();
    expect(snapshot(made).joins).toEqual([]);
  });

  it('keeps what was read before when a read after it fails, and takes what the history says when it answers again', async () => {
    const made = await inQuery();
    made.host.calls.joins[0]?.resolve(JOINED);
    await settle();
    made.model.retry('catalog');
    made.host.calls.joins[1]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made).joins).toHaveLength(1);

    made.model.retry('catalog');
    made.host.calls.joins[2]?.resolve(answerRows(JOIN_COLUMNS, []));
    await settle();
    expect(snapshot(made).joins).toEqual([]);
  });

  it('leaves out a row that is not one, and all of them when a column is missing', async () => {
    const made = await inQuery();
    made.host.calls.joins[0]?.resolve(
      answerRows(JOIN_COLUMNS, [
        [
          { string: 'owns' },
          { string: 'widgets' },
          { string: 'sprockets' },
          { bool: false },
          { int: 3 },
          { bool: true },
        ],
        [
          { string: 'owns' },
          null,
          { string: 'sprockets' },
          { bool: false },
          { int: 1 },
          { bool: true },
        ],
        [
          { string: 'uses' },
          { string: 'widgets' },
          { string: 'sprockets' },
          { bool: false },
          { string: 'many' },
          { bool: true },
        ],
        [
          { string: 'uses' },
          { string: 'gadgets' },
          { string: 'sprockets' },
          { string: 'no' },
          { int: 2 },
          { bool: true },
        ],
      ]),
    );
    await settle();
    expect(snapshot(made).joins).toEqual([
      { type: 'owns', from: 'widgets', to: 'sprockets', inverse: false, count: 3, exact: true },
    ]);

    made.model.retry('catalog');
    made.host.calls.joins[1]?.resolve(
      answerRows(
        [
          ['type', 'string'],
          ['src_kind', 'string'],
        ],
        [[{ string: 'owns' }, { string: 'widgets' }]],
      ),
    );
    await settle();
    expect(snapshot(made).joins).toEqual([]);
  });
});

describe('which kinds carry which label keys, which the example of a label is made from', () => {
  it('is read with the list of what is recorded, by a statement of the page’s own that is no run of the person’s and no read of how the kinds are joined', async () => {
    const made = await inQuery();

    expect(made.host.calls.carriers.map((call) => call.request)).toEqual([
      {
        target: { pluginID: PLUGIN, route: { connection: CONNECTION } },
        text: CARRIERS_STATEMENT,
        at: '',
        explain: false,
        maxRows: STATEMENT_PAGE,
      },
    ]);
    expect(made.host.calls.statement).toHaveLength(0);
    expect(made.host.calls.joins).toHaveLength(1);
    expect(snapshot(made).carriers).toEqual([]);
    made.host.calls.carriers[0]?.resolve(CARRIED);
    await settle();

    expect(snapshot(made).carriers).toEqual([{ kind: 'widgets', key: 'app', count: 8 }]);
  });

  it('is not read in another view, and the read ends when the view is left', async () => {
    const explore = await inQuery({ params: CENTRED_EXPLORE });
    expect(explore.host.calls.carriers).toHaveLength(0);

    const made = await inQuery();
    made.model.setView('explore');
    expect(made.host.calls.carriers[0]?.cancelled()).toBe(true);
  });

  it('are none, and no failure of the list, when the history refuses the statement, fails, or answers in a form the page does not read', async () => {
    const made = await inQuery();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.carriers[0]?.resolve(
      refusal('CALL needs a procedure that the language has', 1, 1),
    );
    await settle();
    expect(snapshot(made)).toMatchObject({
      carriers: [],
      catalog: { kind: 'ready', stale: undefined },
    });

    made.model.retry('catalog');
    made.host.calls.catalog[1]?.resolve(catalogOf());
    made.host.calls.carriers[1]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made)).toMatchObject({
      carriers: [],
      catalog: { kind: 'ready', stale: undefined },
    });

    made.model.retry('catalog');
    made.host.calls.carriers[2]?.resolve({
      envelopeVersion: 9,
      envelope: { version: 9 },
      diagnostic: null,
      skipped: [],
    });
    await settle();
    expect(snapshot(made).carriers).toEqual([]);
  });

  it('keeps what was read before when a read after it fails, and takes what the history says when it answers again', async () => {
    const made = await inQuery();
    made.host.calls.carriers[0]?.resolve(CARRIED);
    await settle();
    made.model.retry('catalog');
    made.host.calls.carriers[1]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made).carriers).toHaveLength(1);

    made.model.retry('catalog');
    made.host.calls.carriers[2]?.resolve(answerRows(CARRIER_COLUMNS, []));
    await settle();
    expect(snapshot(made).carriers).toEqual([]);
  });

  it('leaves out a row that is not one, and all of them when a column is missing', async () => {
    const made = await inQuery();
    made.host.calls.carriers[0]?.resolve(
      answerRows(CARRIER_COLUMNS, [
        [{ string: 'widgets' }, { string: 'app' }, { int: 8 }],
        [{ string: 'widgets' }, null, { int: 1 }],
        [{ string: 'sprockets' }, { string: 'tier' }, { string: 'many' }],
      ]),
    );
    await settle();
    expect(snapshot(made).carriers).toEqual([{ kind: 'widgets', key: 'app', count: 8 }]);

    made.model.retry('catalog');
    made.host.calls.carriers[1]?.resolve(
      answerRows(
        [
          ['kind', 'string'],
          ['label', 'string'],
        ],
        [[{ string: 'widgets' }, { string: 'app' }]],
      ),
    );
    await settle();
    expect(snapshot(made).carriers).toEqual([]);
  });
});
