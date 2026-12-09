import { describe, expect, it } from 'vitest';
import { addressKeyOf, paramsOf, requestOf } from '../route';
import { answerRows, catalogOf, CONNECTION, info, joinsAnswer, PLUGIN, refusal, REQUEST, settle, wireMeta, wireNode, world, type World } from '../testing';
import { CARRIERS_STATEMENT } from './carriers';
import { JOINS_STATEMENT } from './joins';
import { REMEMBER_MS, STATEMENT_ROWS } from './model';

// The Advanced view in the model: a statement is run over what the connection records and what came of it is told apart state by state, the catalogue beside it is read when the view is shown, and the text and the time of the statement live in the
// memory of the tab. The host is a fake that answers when the test says.

const FORBIDDEN = { type: 'omniview:resource/forbidden', title: 'Access denied', status: 403, detail: 'The operation could not be completed.', code: 'FORBIDDEN' };
const INTERNAL = { type: 'omniview:internal', title: 'Internal error', status: 500, detail: 'The operation could not be completed.', code: 'INTERNAL', requestId: 'req_41' };
const NOT_FOUND = { type: 'omniview:resource/not-found', title: 'Not found', status: 404, detail: 'No history was found for this request.', code: 'NOT_FOUND' };
const CANCELLED = { type: 'omniview:cancelled', title: 'Cancelled', status: 499, detail: 'The operation was cancelled.', code: 'CANCELLED' };

const ADVANCED = { plugin: PLUGIN, connection: CONNECTION, view: 'advanced' };
/** The Advanced view of a page with a resource centred, and Explore of it: what Explore reads is the graph around the resource, and none of what the Advanced view reads. (Explore with nothing centred is the first open, which reads what is recorded and how the kinds are joined, for its map.) */
const CENTRED_ADVANCED = paramsOf({ ...REQUEST, view: 'advanced' });
const CENTRED_EXPLORE = paramsOf(REQUEST);
const NAMES = answerRows([['n.name', 'string']], [[{ string: 'w1' }]]);

/** What the history answers to the statement that reads how the kinds are joined: widgets hold three relationships to sprockets, stored from the widget. */
const JOIN_COLUMNS: ReadonlyArray<readonly [string, string]> = [['type', 'string'], ['src_kind', 'string'], ['dst_kind', 'string'], ['inverse', 'bool'], ['count', 'integer'], ['exact', 'bool']];
const JOINED = joinsAnswer([['owns', 'widgets', 'sprockets', false, 3]]);

/** What the history answers to the statement that reads which kinds carry which label keys: eight widgets carry `app`. */
const CARRIER_COLUMNS: ReadonlyArray<readonly [string, string]> = [['kind', 'string'], ['label', 'string'], ['count', 'integer']];
const CARRIED = answerRows(CARRIER_COLUMNS, [[{ string: 'widgets' }, { string: 'app' }, { int: 8 }]]);

/** A page on the Advanced view that is attached and has been answered what the connection records, and the kinds of the plugin. */
async function advanced(options: Parameters<typeof world>[0] = {}): Promise<World & { readonly detach: () => void }> {
  const made = world({ params: ADVANCED, ...options });
  const detach = made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
  await settle();
  return { ...made, detach };
}

const snapshot = (made: World) => made.model.getSnapshot().advanced;

describe('the view', () => {
  it('is named by the route, and read from it', () => {
    expect(requestOf({ view: 'advanced' }).request.view).toBe('advanced');
    expect(paramsOf({ plugin: PLUGIN, connection: CONNECTION, resource: undefined, at: undefined, depth: undefined, compare: undefined, view: 'advanced' })).toMatchObject({ view: 'advanced' });
  });

  it('is read without a comparison, which a statement has no use for, and the page says so', () => {
    const read = requestOf({ view: 'advanced', at: '1000000', compare: 'live' });

    expect(read.request).toMatchObject({ view: 'advanced', at: '1000000', compare: undefined });
    expect(read.ignored).toEqual(['compare']);
  });

  it('is entered from a comparison with the later end of it as the time, as turning the comparison off does', async () => {
    const made = await advanced({ params: { plugin: PLUGIN, connection: CONNECTION, resource: addressKeyOf({ provider: PLUGIN, authority: 'a', type: 'widgets', scope: [], id: 'w1' }), at: '1000000', compare: '2000000' } });
    made.model.setView('advanced');

    expect(made.routes.at(-1)).toMatchObject({ how: 'push', params: { view: 'advanced', at: '2000000' } });
    expect(made.routes.at(-1)?.params).not.toHaveProperty('compare');
  });
});

describe('running a statement', () => {
  it('sends the text with its line breaks as line feeds, for the connection of the page, as of now, bounded, and says it is running', async () => {
    const made = await advanced();
    made.model.setStatement('MATCH (n)\r\nRETURN n.name LIMIT 5\rLIMIT 3');
    made.model.runStatement();

    expect(made.host.calls.statement.map((call) => call.request)).toEqual([
      { target: { pluginID: PLUGIN, route: { connection: CONNECTION } }, text: 'MATCH (n)\nRETURN n.name LIMIT 5\nLIMIT 3', at: '', explain: false, maxRows: STATEMENT_ROWS },
    ]);
    expect(snapshot(made)).toMatchObject({ view: { kind: 'running' }, sent: { text: 'MATCH (n)\nRETURN n.name LIMIT 5\nLIMIT 3', at: '' }, changed: false });
  });

  it('reads the answer into rows and says how long the call took, by the clock of the page', async () => {
    const made = await advanced();
    made.model.setStatement('MATCH (n) RETURN n.name LIMIT 5');
    made.model.runStatement();
    made.advance(42);
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();

    const { view } = snapshot(made);
    expect(view.kind).toBe('ready');
    expect(view.kind === 'ready' ? view.envelope.rows : []).toEqual([[{ tag: 'string', text: 'w1' }]]);
    expect(view.kind === 'ready' ? view.took : -1).toBe(42);
  });

  it('sends nothing for a statement that is empty or only space, and nothing when the page is not on the Advanced view', async () => {
    const made = await advanced();
    made.model.setStatement('  \n\t ');
    made.model.runStatement();
    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).view).toEqual({ kind: 'idle' });

    const explore = await advanced({ params: { plugin: PLUGIN, connection: CONNECTION } });
    explore.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    explore.model.runStatement();
    expect(explore.host.calls.statement).toHaveLength(0);
  });

  it('ends the run before it: only the answer of the last is delivered', async () => {
    const made = await advanced();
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
    const made = await advanced();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.model.cancelStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();

    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    expect(snapshot(made).view).toEqual({ kind: 'cancelled' });
  });

  it('is cancelled when the page goes while it runs, and says so when the page comes back', async () => {
    const made = await advanced();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.detach();

    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    expect(snapshot(made).view).toEqual({ kind: 'cancelled' });
  });

  it('keeps what the last run sent, and says the statement was changed after it ran, while it is not the text that ran', async () => {
    const made = await advanced();
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    expect(snapshot(made).changed).toBe(false);

    made.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(snapshot(made)).toMatchObject({ changed: true, sent: { text: 'MATCH (n) RETURN n LIMIT 1' } });
    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    expect(snapshot(made).changed).toBe(false);
  });

  it('refuses in the page a statement over the host’s limit, in words of its own, and sends nothing', async () => {
    const made = await advanced();
    made.model.setStatement(`MATCH (n) RETURN n // ${'é'.repeat(9_000)}`);
    made.model.runStatement();

    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).view).toMatchObject({ kind: 'failed', problem: { title: 'Over 16 KiB', detail: 'A statement is at most 16 KiB. This one is 18 KiB.' } });
  });
});

describe('what came of a statement', () => {
  const run = async (text = 'MATCH (n) RETURN n LIMIT 1', options: Parameters<typeof advanced>[0] = {}) => {
    const made = await advanced(options);
    made.model.setStatement(text);
    made.model.runStatement();
    return made;
  };

  it('is a refusal with its place when the host says where the statement is wrong, and the place is marked in the text it refused', async () => {
    const made = await run('MATCH (n)\nRETRUN n');
    made.host.calls.statement[0]?.resolve(refusal('Expected RETURN.', 2, 1));
    await settle();

    expect(snapshot(made).view).toMatchObject({ kind: 'refused', message: 'Expected RETURN.', line: 2, column: 1 });
    expect(snapshot(made).markers).toEqual([{ startLineNumber: 2, startColumn: 1, endColumn: 2, severity: 'error', message: 'Expected RETURN.' }]);
  });

  it('has no marker for a refusal that names no place, and keeps the message', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve(refusal('The statement is not valid.', 0, 0));
    await settle();

    expect(snapshot(made).view).toMatchObject({ kind: 'refused', message: 'The statement is not valid.' });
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

    expect(snapshot(made).view).toEqual({ kind: 'failed', problem: { kind: 'other', title: 'Internal error', detail: 'The operation could not be completed.', requestId: 'req_41' } });
  });

  it('is cancelled when the host says it ended the call', async () => {
    const made = await run();
    made.host.calls.statement[0]?.reject(CANCELLED);
    await settle();

    expect(snapshot(made).view).toEqual({ kind: 'cancelled' });
  });

  it('has no history to read when the time that was asked is before the history starts and the host has none for it, and is the host’s failure when it is not', async () => {
    const before = await run('MATCH (n) RETURN n LIMIT 1', { params: { ...ADVANCED, at: '500000' } });
    before.host.calls.statement[0]?.reject(NOT_FOUND);
    await settle();
    expect(before.host.calls.statement[0]?.request.at).toBe('500000');
    expect(snapshot(before).view).toEqual({ kind: 'before-start', start: '1000000' });

    const now = await run();
    now.host.calls.statement[0]?.reject(NOT_FOUND);
    await settle();
    expect(snapshot(now).view).toMatchObject({ kind: 'failed', problem: { kind: 'not-found', detail: 'No history was found for this request.' } });
  });

  it('is unreadable when the answer is not what the envelope says, and is never drawn as an empty table', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve({ envelopeVersion: 1, envelope: { version: 1, columns: [{ name: 'n', type: 'node' }], rows: [[{ node: 3 }]], graph: { nodes: [], edges: [] }, meta: wireMeta() }, diagnostic: null });
    await settle();

    expect(snapshot(made).view).toEqual({ kind: 'unreadable' });
  });

  it('is of a version the page does not know when the answer says so, in the answer or in the envelope', async () => {
    const answer = await run();
    answer.host.calls.statement[0]?.resolve({ envelopeVersion: 2, envelope: { version: 2 }, diagnostic: null });
    await settle();
    expect(snapshot(answer).view).toEqual({ kind: 'version', version: 2 });

    const inside = await run();
    inside.host.calls.statement[0]?.resolve({ envelopeVersion: 1, envelope: { version: 3 }, diagnostic: null });
    await settle();
    expect(snapshot(inside).view).toEqual({ kind: 'version', version: 3 });
  });

  it('is read with the nodes it names, which a link to them is made from', async () => {
    const made = await run();
    made.host.calls.statement[0]?.resolve(answerRows([['n', 'node']], [[{ node: 0 }]], { graph: { nodes: [wireNode('widgets', 'w1')], edges: [] } }));
    await settle();

    const { view } = snapshot(made);
    expect(view.kind === 'ready' ? view.envelope.rows[0]?.[0] : undefined).toMatchObject({ tag: 'node', node: { kind: 'widgets', name: 'w1', scope: 'region=checkout' } });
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

    expect(snapshot(made)).toMatchObject({ view: { kind: 'idle' }, sent: undefined, catalog: { kind: 'idle' }, joins: [], carriers: [], provider: '' });
    // What was typed is the person’s, and stays.
    expect(snapshot(made).text).toBe('MATCH (n) RETURN n LIMIT 1');
  });
});

describe('the time a statement reads as of', () => {
  it('is the time the page shows when it shows a past one, and now when it shows now', async () => {
    const past = await advanced({ params: { ...ADVANCED, at: '1500000' } });
    past.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    past.model.runStatement();

    expect(snapshot(past).at).toBe('1500000');
    expect(past.host.calls.statement[0]?.request.at).toBe('1500000');
    expect(snapshot(past).sent).toEqual({ text: 'MATCH (n) RETURN n LIMIT 1', at: '1500000' });

    const now = await advanced();
    now.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    now.model.runStatement();
    expect(now.host.calls.statement[0]?.request.at).toBe('');
  });

  it('is now when the person chooses now, with the time shown unchanged in the route, and the choice stays in the memory of the tab', async () => {
    const made = await advanced({ params: { ...ADVANCED, at: '1500000' } });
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
    const made = await advanced({ memory: { statement: 'MATCH (n) RETURN n LIMIT 9', statementAt: 'live' } });

    expect(snapshot(made).text).toBe('MATCH (n) RETURN n LIMIT 9');
    expect(made.model.getSnapshot().ui.statementAt).toBe('live');
  });

  it('opens empty when the memory holds something else than text', async () => {
    const made = await advanced({ memory: { statement: 7, statementAt: 'sometime' } });

    expect(snapshot(made).text).toBe('');
    expect(made.model.getSnapshot().ui.statementAt).toBe('shown');
  });

  it('is written when typing rests, once for what was typed, and at once when the statement is run or the page goes', async () => {
    const made = await advanced();
    made.model.setStatement('M');
    made.model.setStatement('MA');
    expect(made.memory.writes).not.toContainEqual(expect.objectContaining({ statement: 'MA' }));

    made.timers.rest();
    expect(made.memory.writes.at(-1)).toMatchObject({ statement: 'MA' });
    expect(REMEMBER_MS).toBeGreaterThan(0);

    made.model.setStatement('MATCH (n) RETURN n LIMIT 1');
    made.model.runStatement();
    expect(made.memory.writes.at(-1)).toMatchObject({ statement: 'MATCH (n) RETURN n LIMIT 1' });

    made.model.setStatement('MATCH (n) RETURN n LIMIT 7');
    made.detach();
    expect(made.memory.writes.at(-1)).toMatchObject({ statement: 'MATCH (n) RETURN n LIMIT 7' });
  });
});

describe('what the history holds, beside the statement', () => {
  it('is read when the Advanced view is shown, for the connection of the page, and not in another view', async () => {
    const explore = await advanced({ params: CENTRED_EXPLORE });
    expect(explore.host.calls.catalog).toHaveLength(0);

    const made = await advanced();
    expect(made.host.calls.catalog.map((call) => call.request)).toEqual([{ target: { pluginID: PLUGIN, route: { connection: CONNECTION } } }]);
    expect(snapshot(made).catalog).toEqual({ kind: 'loading' });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    expect(snapshot(made).catalog).toEqual({ kind: 'ready', catalog: catalogOf(), stale: undefined });
  });

  it('is read when the person comes to the view from another, and the list read before stays while it is read again', async () => {
    const made = await advanced({ params: CENTRED_ADVANCED });
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.setView('explore');
    expect(made.host.calls.catalog[0]?.cancelled()).toBe(false);
    made.model.setView('advanced');

    expect(made.host.calls.catalog).toHaveLength(2);
    expect(snapshot(made).catalog).toMatchObject({ kind: 'ready', stale: undefined });
  });

  it('says it failed, and reads again when asked', async () => {
    const made = await advanced();
    made.host.calls.catalog[0]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made).catalog).toMatchObject({ kind: 'failed', problem: { title: 'Internal error' } });

    made.model.retry('catalog');
    expect(made.host.calls.catalog).toHaveLength(2);
    expect(snapshot(made).catalog).toEqual({ kind: 'loading' });
  });

  it('keeps the last list and says the read after it failed', async () => {
    const made = await advanced();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.retry('catalog');
    made.host.calls.catalog[1]?.reject(INTERNAL);
    await settle();

    expect(snapshot(made).catalog).toMatchObject({ kind: 'ready', catalog: catalogOf(), stale: { title: 'Internal error' } });
  });

  it('has the provider that serves the kinds, which a link to a resource of an answer names', async () => {
    const made = await advanced();

    expect(snapshot(made).provider).toBe(PLUGIN);
  });
});

describe('how the kinds are joined, which the examples are made from', () => {
  it('is read with the list of what is recorded, by a statement of the page’s own that is no run of the person’s, and none is made of the person’s statement', async () => {
    const made = await advanced();

    expect(made.host.calls.joins.map((call) => call.request)).toEqual([{ target: { pluginID: PLUGIN, route: { connection: CONNECTION } }, text: JOINS_STATEMENT, at: '', explain: false, maxRows: STATEMENT_ROWS }]);
    expect(made.host.calls.statement).toHaveLength(0);
    expect(snapshot(made).joins).toEqual([]);
    made.host.calls.joins[0]?.resolve(JOINED);
    await settle();

    expect(snapshot(made).joins).toEqual([{ type: 'owns', from: 'widgets', to: 'sprockets', inverse: false, count: 3, exact: true }]);
  });

  it('is not read in another view, and the read ends when the view is left', async () => {
    const explore = await advanced({ params: CENTRED_EXPLORE });
    expect(explore.host.calls.joins).toHaveLength(0);

    const made = await advanced({ params: CENTRED_ADVANCED });
    made.model.setView('explore');
    expect(made.host.calls.joins[0]?.cancelled()).toBe(true);
  });

  it('are none, and no failure of the list, when the history refuses the statement, fails, or answers in a form the page does not read', async () => {
    const made = await advanced();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.joins[0]?.resolve(refusal('a statement starts with MATCH or CALL', 1, 1));
    await settle();
    expect(snapshot(made)).toMatchObject({ joins: [], catalog: { kind: 'ready', stale: undefined } });

    made.model.retry('catalog');
    made.host.calls.catalog[1]?.resolve(catalogOf());
    made.host.calls.joins[1]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made)).toMatchObject({ joins: [], catalog: { kind: 'ready', stale: undefined } });

    made.model.retry('catalog');
    made.host.calls.joins[2]?.resolve({ envelopeVersion: 9, envelope: { version: 9 }, diagnostic: null });
    await settle();
    expect(snapshot(made).joins).toEqual([]);
  });

  it('keeps what was read before when a read after it fails, and takes what the history says when it answers again', async () => {
    const made = await advanced();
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
    const made = await advanced();
    made.host.calls.joins[0]?.resolve(answerRows(JOIN_COLUMNS, [[{ string: 'owns' }, { string: 'widgets' }, { string: 'sprockets' }, { bool: false }, { int: 3 }, { bool: true }], [{ string: 'owns' }, null, { string: 'sprockets' }, { bool: false }, { int: 1 }, { bool: true }], [{ string: 'uses' }, { string: 'widgets' }, { string: 'sprockets' }, { bool: false }, { string: 'many' }, { bool: true }], [{ string: 'uses' }, { string: 'gadgets' }, { string: 'sprockets' }, { string: 'no' }, { int: 2 }, { bool: true }]]));
    await settle();
    expect(snapshot(made).joins).toEqual([{ type: 'owns', from: 'widgets', to: 'sprockets', inverse: false, count: 3, exact: true }]);

    made.model.retry('catalog');
    made.host.calls.joins[1]?.resolve(answerRows([['type', 'string'], ['src_kind', 'string']], [[{ string: 'owns' }, { string: 'widgets' }]]));
    await settle();
    expect(snapshot(made).joins).toEqual([]);
  });
});

describe('which kinds carry which label keys, which the example of a label is made from', () => {
  it('is read with the list of what is recorded, by a statement of the page’s own that is no run of the person’s and no read of how the kinds are joined', async () => {
    const made = await advanced();

    expect(made.host.calls.carriers.map((call) => call.request)).toEqual([{ target: { pluginID: PLUGIN, route: { connection: CONNECTION } }, text: CARRIERS_STATEMENT, at: '', explain: false, maxRows: STATEMENT_ROWS }]);
    expect(made.host.calls.statement).toHaveLength(0);
    expect(made.host.calls.joins).toHaveLength(1);
    expect(snapshot(made).carriers).toEqual([]);
    made.host.calls.carriers[0]?.resolve(CARRIED);
    await settle();

    expect(snapshot(made).carriers).toEqual([{ kind: 'widgets', key: 'app', count: 8 }]);
  });

  it('is not read in another view, and the read ends when the view is left', async () => {
    const explore = await advanced({ params: CENTRED_EXPLORE });
    expect(explore.host.calls.carriers).toHaveLength(0);

    const made = await advanced();
    made.model.setView('explore');
    expect(made.host.calls.carriers[0]?.cancelled()).toBe(true);
  });

  it('are none, and no failure of the list, when the history refuses the statement, fails, or answers in a form the page does not read', async () => {
    const made = await advanced();
    made.host.calls.catalog[0]?.resolve(catalogOf());
    made.host.calls.carriers[0]?.resolve(refusal('CALL needs a procedure that the language has', 1, 1));
    await settle();
    expect(snapshot(made)).toMatchObject({ carriers: [], catalog: { kind: 'ready', stale: undefined } });

    made.model.retry('catalog');
    made.host.calls.catalog[1]?.resolve(catalogOf());
    made.host.calls.carriers[1]?.reject(INTERNAL);
    await settle();
    expect(snapshot(made)).toMatchObject({ carriers: [], catalog: { kind: 'ready', stale: undefined } });

    made.model.retry('catalog');
    made.host.calls.carriers[2]?.resolve({ envelopeVersion: 9, envelope: { version: 9 }, diagnostic: null });
    await settle();
    expect(snapshot(made).carriers).toEqual([]);
  });

  it('keeps what was read before when a read after it fails, and takes what the history says when it answers again', async () => {
    const made = await advanced();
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
    const made = await advanced();
    made.host.calls.carriers[0]?.resolve(answerRows(CARRIER_COLUMNS, [[{ string: 'widgets' }, { string: 'app' }, { int: 8 }], [{ string: 'widgets' }, null, { int: 1 }], [{ string: 'sprockets' }, { string: 'tier' }, { string: 'many' }]]));
    await settle();
    expect(snapshot(made).carriers).toEqual([{ kind: 'widgets', key: 'app', count: 8 }]);

    made.model.retry('catalog');
    made.host.calls.carriers[1]?.resolve(answerRows([['kind', 'string'], ['label', 'string']], [[{ string: 'widgets' }, { string: 'app' }]]));
    await settle();
    expect(snapshot(made).carriers).toEqual([]);
  });
});
