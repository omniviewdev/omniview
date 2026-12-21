import { describe, expect, it } from 'vitest';
import { paramsOf } from '../route';
import { answerRows, catalogOf, CONNECTION, info, opened, PLUGIN, refusal, REQUEST, settle, type World } from '../testing';
import { LIVE_STATE } from '../../testing/graphDouble';
import { partOf } from './language/split';
import { MOST_TABS } from './queryMemory';
import { createWindowMemory } from './windowMemory';

// The statement tabs of a Graph tab in the model: each holds a statement, the drafts of its parameters and the answer of its last run (in the page only), the statement at the caret is what a run sends, and the statements that were run in the window are listed again.
// The host is a fake that answers when the test says.

const QUERY = { plugin: PLUGIN, connection: CONNECTION, view: 'query' };
const NAMES = answerRows([['n.name', 'string']], [[{ string: 'w1' }]]);
const OTHERS = answerRows([['n.name', 'string']], [[{ string: 'sprocket-secret' }]]);
const DENIED = { ...LIVE_STATE, phase: 'denied' } as const;

async function inQuery(options: Parameters<typeof opened>[0] = {}): Promise<World & { readonly detach: () => void }> {
  const made = await opened({ params: QUERY, ...options });
  // The editor brings what cuts a text into statements.
  made.model.attachParts(partOf);
  made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
  await settle();
  return made;
}

const snapshot = (made: World) => made.model.getSnapshot().query;
const ids = (made: World): string[] => snapshot(made).tabs.map(({ id }) => id);
const texts = (made: World): string[] => snapshot(made).tabs.map(({ text }) => text);
const sentTexts = (made: World): string[] => made.host.calls.statement.map((call) => call.request.text);

/** Runs `text` in the tab that is open and answers it. */
async function ran(made: World, text: string, answer = NAMES): Promise<void> {
  made.model.setStatement(text);
  made.model.runStatement();
  made.host.calls.statement.at(-1)?.resolve(answer);
  await settle();
}

describe('the statement tabs', () => {
  it('open as one empty tab, and are written to the memory of the tab with the texts and the parameters, and with nothing of an answer', async () => {
    const made = await inQuery();
    expect(snapshot(made)).toMatchObject({ tabs: [{ id: '1', text: '' }], activeTab: '1', tabsFull: false });

    await ran(made, 'MATCH (n) RETURN n.name AS name LIMIT 1');
    made.model.setStatement('RETURN $a');
    made.model.setStatementParam('a', '7');
    made.detach();

    const written = made.memory.writes.at(-1);
    expect(written).toMatchObject({ statementTab: '1', statementTabs: [{ id: '1', statement: 'RETURN $a', params: [['a', '7']] }] });
    expect(JSON.stringify(written)).not.toContain('w1');
  });

  it('open as they were left, with the one that was open', async () => {
    const memory = { statementTabs: [{ id: 'a', statement: 'RETURN 1', params: [] }, { id: 'b', statement: 'RETURN 2', params: [['p', '3']] }], statementTab: 'b' };
    const made = await inQuery({ memory });

    expect(ids(made)).toEqual(['a', 'b']);
    expect(snapshot(made)).toMatchObject({ activeTab: 'b', text: 'RETURN 2', params: { p: '3' } });
    made.model.selectStatementTab('a');
    expect(snapshot(made)).toMatchObject({ activeTab: 'a', text: 'RETURN 1', params: {} });
    expect(texts(made)).toEqual(['RETURN 1', 'RETURN 2']);
  });

  it('are at most twelve: the thirteenth is refused, and a statement is not lost to it', async () => {
    const made = await inQuery();
    for (let tab = 1; tab < MOST_TABS; tab += 1) {
      made.model.openStatementTab();
    }

    expect(snapshot(made).tabs).toHaveLength(12);
    expect(snapshot(made).tabsFull).toBe(true);
    const open = snapshot(made).activeTab;
    made.model.openStatementTab();
    made.model.openRecent('RETURN 1', 'new');

    expect(snapshot(made).tabs).toHaveLength(12);
    expect(snapshot(made).activeTab).toBe(open);
    expect(new Set(ids(made)).size).toBe(12);
  });

  it('keep each its own text, parameters and answer, and choosing one asks the host for nothing', async () => {
    const made = await inQuery();
    await ran(made, 'MATCH (n) RETURN n.name AS name LIMIT 1');
    made.model.openStatementTab();
    expect(snapshot(made)).toMatchObject({ text: '', view: { kind: 'idle' }, sent: undefined, ran: false });
    await ran(made, 'MATCH (s) RETURN s.name AS name LIMIT 2', OTHERS);
    const calls = made.host.calls.statement.length;

    made.model.selectStatementTab('1');
    expect(snapshot(made)).toMatchObject({ text: 'MATCH (n) RETURN n.name AS name LIMIT 1', changed: false, ran: true, view: { kind: 'ready', envelope: { rows: [[{ text: 'w1' }]] } } });
    made.model.selectStatementTab('2');
    expect(snapshot(made)).toMatchObject({ text: 'MATCH (s) RETURN s.name AS name LIMIT 2', view: { kind: 'ready', envelope: { rows: [[{ text: 'sprocket-secret' }]] } } });
    expect(made.host.calls.statement).toHaveLength(calls);
  });

  it('end the run of the tab that is left, which says it was cancelled when the person comes back, and the answer that comes after is dropped', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n.name AS name LIMIT 1');
    made.model.runStatement();
    made.model.openStatementTab();

    expect(made.host.calls.statement[0]?.cancelled()).toBe(true);
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    expect(snapshot(made)).toMatchObject({ text: '', view: { kind: 'idle' } });
    made.model.selectStatementTab('1');
    expect(snapshot(made).view.kind).toBe('cancelled');
  });

  it('are closed by the person: the tab next to the one that closed opens, and the last tab left is emptied, not closed', async () => {
    const made = await inQuery({ memory: { statementTabs: ['a', 'b', 'c'].map((id) => ({ id, statement: `RETURN '${id}'`, params: [] })), statementTab: 'b' } });
    made.model.closeStatementTab('b');
    expect(ids(made)).toEqual(['a', 'c']);
    expect(snapshot(made)).toMatchObject({ activeTab: 'c', text: 'RETURN \'c\'' });

    made.model.closeStatementTab('a');
    expect(ids(made)).toEqual(['c']);
    expect(snapshot(made).activeTab).toBe('c');

    await ran(made, 'RETURN 1');
    made.model.closeStatementTab('c');
    expect(snapshot(made).tabs).toHaveLength(1);
    expect(snapshot(made)).toMatchObject({ text: '', view: { kind: 'idle' }, sent: undefined });
  });

  it('let go of the answers of every tab, those that are not shown too, when the host withholds the history or the connection is another', async () => {
    const made = await inQuery();
    await ran(made, 'MATCH (n) RETURN n.name AS name LIMIT 1');
    made.model.openStatementTab();
    await ran(made, 'MATCH (s) RETURN s.name AS name LIMIT 2', OTHERS);

    made.bindings.say('info', info(), DENIED);
    expect(snapshot(made).view.kind).toBe('idle');
    made.model.selectStatementTab('1');
    expect(snapshot(made)).toMatchObject({ text: 'MATCH (n) RETURN n.name AS name LIMIT 1', view: { kind: 'idle' }, sent: undefined });

    await ran(made, 'MATCH (n) RETURN n.name AS name LIMIT 1');
    made.model.selectStatementTab('2');
    made.model.chooseConnection(PLUGIN, 'elsewhere');
    expect(snapshot(made).view.kind).toBe('idle');
    made.model.selectStatementTab('1');
    expect(snapshot(made)).toMatchObject({ view: { kind: 'idle' }, sent: undefined });
  });
});

describe('running the statement at the caret', () => {
  const TWO = 'MATCH (a) RETURN a.name AS name;\nMATCH (b) RETURN b.name AS name';
  const SECOND = TWO.indexOf('MATCH (b)');

  it('sends the statement whose span holds the caret when the text holds more than one, without its terminator', async () => {
    const made = await inQuery();
    made.model.setStatement(TWO);
    made.model.setStatementSelection({ start: SECOND + 4, end: SECOND + 4 });
    made.model.runStatement();
    made.model.setStatementSelection({ start: 5, end: 5 });
    made.model.runStatement();

    expect(sentTexts(made)).toEqual(['MATCH (b) RETURN b.name AS name', 'MATCH (a) RETURN a.name AS name']);
  });

  it('sends the first of two statements for a caret between them', async () => {
    const made = await inQuery();
    made.model.setStatement(TWO);
    made.model.setStatementSelection({ start: TWO.indexOf(';') + 1, end: TWO.indexOf(';') + 1 });
    made.model.runStatement();

    expect(sentTexts(made)).toEqual(['MATCH (a) RETURN a.name AS name']);
  });

  it('sends the whole text when it holds one statement, terminator and comments as they are written', async () => {
    const made = await inQuery();
    made.model.setStatement('// names\nMATCH (n) RETURN n.name AS name;');
    made.model.setStatementSelection({ start: 12, end: 12 });
    made.model.runStatement();

    expect(sentTexts(made)).toEqual(['// names\nMATCH (n) RETURN n.name AS name;']);
  });

  it('sends the selection when there is one', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (n) RETURN n.name AS name LIMIT 5');
    made.model.setStatementSelection({ start: 0, end: 'MATCH (n) RETURN n.name AS name'.length });
    made.model.runStatement();

    expect(sentTexts(made)).toEqual(['MATCH (n) RETURN n.name AS name']);
  });

  it('explains the statement it would run, and the plan is never the answer of another statement of the same text', async () => {
    const made = await inQuery();
    made.model.setStatement(TWO);
    made.model.setStatementSelection({ start: 5, end: 5 });
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();
    made.model.setStatementSelection({ start: SECOND + 2, end: SECOND + 2 });
    made.model.explainStatement();

    expect(made.host.calls.statement[1]?.request).toMatchObject({ text: 'MATCH (b) RETURN b.name AS name', explain: true });
    expect(snapshot(made).paired).toBeUndefined();
  });

  it('is not an edit of the statement: the answer is not dimmed until the text changes, and Run is not the main command before', async () => {
    const made = await inQuery();
    made.model.setStatement(TWO);
    made.model.setStatementSelection({ start: SECOND + 1, end: SECOND + 1 });
    made.model.runStatement();
    made.host.calls.statement[0]?.resolve(NAMES);
    await settle();

    expect(snapshot(made).changed).toBe(false);
    made.model.setStatement(TWO.replace('(a)', '(aa)'));
    expect(snapshot(made).changed).toBe(true);
  });

  it('binds only the parameters of the statement that is sent', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (a) WHERE a.name = $first RETURN a;\nMATCH (b) WHERE b.name = $second RETURN b');
    made.model.setStatementParam('second', '"w1"');
    made.model.setStatementSelection({ start: 60, end: 60 });
    made.model.runStatement();

    expect(made.host.calls.statement[0]?.request).toMatchObject({ params: { second: 'w1' } });
    expect(made.host.calls.statement[0]?.request.params).not.toHaveProperty('first');
  });

  it('marks a refusal where the statement is in the text, not where it is in the part that was sent', async () => {
    const made = await inQuery();
    made.model.setStatement('MATCH (a) RETURN a;\n  MATCH (b) RETURN b oops');
    made.model.setStatementSelection({ start: 30, end: 30 });
    made.model.runStatement();
    // The host counts from the statement it was sent: line 1, column 28 of `MATCH (b) RETURN b oops` is the `oops`.
    made.host.calls.statement[0]?.resolve(refusal('unexpected oops', 1, 19));
    await settle();

    const { view } = snapshot(made);
    expect(view).toMatchObject({ kind: 'refused', line: 2, column: 21 });
    expect(view.kind === 'refused' ? view.markers : []).toEqual([expect.objectContaining({ startLineNumber: 2, startColumn: 21 })]);
  });

  it('keeps the caret of its own for each tab: a tab that is opened starts at its first statement', async () => {
    const made = await inQuery();
    made.model.setStatement(TWO);
    made.model.setStatementSelection({ start: SECOND + 1, end: SECOND + 1 });
    made.model.openStatementTab();
    made.model.setStatement(TWO);
    made.model.runStatement();

    expect(sentTexts(made)).toEqual(['MATCH (a) RETURN a.name AS name']);
  });
});

describe('the statements run in a window', () => {
  it('are listed in the snapshot, the statement that was sent and nothing of what it read, newest first', async () => {
    const made = await inQuery();
    await ran(made, 'MATCH (n) RETURN n.name AS name LIMIT 1');
    await ran(made, 'MATCH (m) RETURN m.name AS name LIMIT 2');
    await ran(made, 'MATCH (n) RETURN n.name AS name LIMIT 1');

    expect(snapshot(made).recent).toEqual(['MATCH (n) RETURN n.name AS name LIMIT 1', 'MATCH (m) RETURN m.name AS name LIMIT 2']);
    expect(JSON.stringify(snapshot(made).recent)).not.toContain('w1');
  });

  it('hold the statement that ran at the caret and not the text it was in, and no plan, no statement that was refused in the page and none that was not run', async () => {
    const made = await inQuery();
    made.model.setStatement('RETURN 1;\nRETURN $p');
    made.model.setStatementSelection({ start: 12, end: 12 });
    made.model.runStatement();
    expect(snapshot(made).recent).toEqual([]);

    made.model.setStatementParam('p', '2');
    made.model.setStatementSelection({ start: 1, end: 1 });
    made.model.explainStatement();
    expect(snapshot(made).recent).toEqual([]);

    made.model.runStatement();
    expect(snapshot(made).recent).toEqual(['RETURN 1']);
  });

  it('are shared by the Graph pages of one window, which are told when another page runs one, and not by another window', async () => {
    const shared = createWindowMemory();
    const first = await inQuery({ window: shared });
    const second = await inQuery({ window: shared });
    const other = await inQuery();
    let told = 0;
    second.model.subscribe(() => {
      told += 1;
    });
    const before = snapshot(second).recent;
    await ran(first, 'MATCH (n) RETURN n.name AS name LIMIT 1');

    expect(told).toBeGreaterThan(0);
    expect(snapshot(second).recent).toEqual(['MATCH (n) RETURN n.name AS name LIMIT 1']);
    expect(snapshot(second).recent).not.toBe(before);
    expect(snapshot(other).recent).toEqual([]);
  });

  it('open in the tab that is open, which takes its text, or in a new tab, and run nothing', async () => {
    const made = await inQuery();
    made.model.setStatement('RETURN 0');
    made.model.openRecent('RETURN 1', 'here');
    expect(snapshot(made)).toMatchObject({ text: 'RETURN 1', activeTab: '1' });
    expect(snapshot(made).tabs).toHaveLength(1);

    made.model.openRecent('RETURN 2', 'new');
    expect(snapshot(made)).toMatchObject({ text: 'RETURN 2', activeTab: '2' });
    expect(texts(made)).toEqual(['RETURN 1', 'RETURN 2']);
    expect(made.host.calls.statement).toHaveLength(0);
  });

  it('are forgotten when the person clears them, for every page of the window', async () => {
    const shared = createWindowMemory();
    const first = await inQuery({ window: shared });
    const second = await inQuery({ window: shared });
    await ran(first, 'RETURN 1');
    first.model.clearRecent();

    expect(snapshot(first).recent).toEqual([]);
    expect(snapshot(second).recent).toEqual([]);
    expect(shared.statements.list()).toEqual([]);
  });
});

describe('one instant for a Graph tab', () => {
  it('is the time Explore, History and every statement tab ask for, each once, and a tab that does not name one of its own reads it', async () => {
    const at = '1699999000000000';
    const made = await opened({ params: paramsOf(REQUEST) });
    made.model.setInstant(at);
    expect(made.host.calls.neighbourhood.at(-1)?.request.at).toBe(at);
    expect(made.host.calls.neighbourhood.filter((call) => call.request.at === at)).toHaveLength(1);

    // The History view lists every version, bounded by no time, and marks the one of the instant of the page: it reads the versions once, and the instant it marks is the page's.
    made.model.setView('history');
    expect(made.host.calls.history).toHaveLength(1);
    expect(made.host.calls.history[0]?.request.to).toBeUndefined();
    expect(made.model.getSnapshot().request.at).toBe(at);

    made.model.setView('query');
    made.host.calls.catalog[0]?.resolve(catalogOf());
    await settle();
    made.model.setStatement('RETURN 1');
    made.model.runStatement();
    made.model.openStatementTab();
    made.model.setStatement('RETURN 2');
    made.model.runStatement();
    made.model.selectStatementTab('1');
    made.model.selectStatementTab('2');

    expect(made.host.calls.statement.map((call) => [call.request.text, call.request.at])).toEqual([['RETURN 1', at], ['RETURN 2', at]]);
    expect(made.model.getSnapshot().request.at).toBe(at);
  });
});
