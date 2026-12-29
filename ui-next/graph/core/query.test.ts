import { describe, expect, it } from 'vitest';
import {
  answerRows,
  catalogOf,
  CONNECTION,
  COMPLETE,
  info,
  PLUGIN,
  recording,
  refusal,
  settle,
  WIRE_TIME,
  wireNode,
  world,
  type World,
} from '../testing';
import type { GraphCatalogResult } from '@omniviewdev/runtime/models';
import {
  catalogueOf,
  examplesOf,
  failureRowsOf,
  isEdited,
  replacesUnrun,
  runIsPrimary,
  statementNotesOf,
  titleOf,
  type StatementNote,
} from './query';
import { ownTimeOf, statementFooterOf } from './language/display';
import { partOf } from './language/split';
import { instantOfWire } from '@omniviewdev/runtime/api';
import type { Carrier } from './carriers';
import type { Join } from './joins';
import { sayOf } from './present';

// What the Query view says: the examples and lists made from what the history holds, the notes about an answer, the line under the result, what the toolbar says of a statement that was edited since it ran, and the facts of a failure. The answers come through the model, as they do in the page.

const NOW = '1795000000000000';
const say = sayOf('utc', 'UTC', NOW);
const NAMES: ReadonlyMap<string, string> = new Map([
  ['widgets', 'Widget'],
  ['sprockets', 'Sprocket'],
]);
const kindName = (type: string): string => NAMES.get(type) ?? type;

type Answer =
  | Parameters<World['host']['calls']['statement'][number]['resolve']>[0]
  | { readonly reject: unknown };

/** The page on the Query view after a statement was run and answered with `answer`. `read` is what the page read besides: the statement that was run, the names of the kinds, and what the history holds (not read when none is given). */
async function answered(
  answer: Answer,
  params: Record<string, string> = {},
  read: {
    readonly text?: string;
    readonly names?: ReadonlyMap<string, string>;
    readonly catalog?: GraphCatalogResult;
    readonly rows?: number;
    readonly bindings?: Readonly<Record<string, string>>;
  } = {},
): Promise<World> {
  const made = world({
    params: { plugin: PLUGIN, connection: CONNECTION, view: 'query', ...params },
  });
  made.attach();
  made.host.calls.info[0]?.resolve(info());
  await settle();
  made.kinds.calls[0]?.resolve(read.names ?? NAMES);
  if (read.catalog !== undefined) {
    made.host.calls.catalog[0]?.resolve(read.catalog);
  }

  await settle();
  if (read.rows !== undefined) {
    made.model.setStatementRows(read.rows);
  }

  made.model.setStatement(read.text ?? 'MATCH (n) RETURN n.name LIMIT 5');
  for (const [name, json] of Object.entries(read.bindings ?? {})) {
    made.model.setStatementParam(name, json);
  }

  made.model.runStatement();
  if ('reject' in answer) {
    made.host.calls.statement[0]?.reject(answer.reject);
  } else {
    made.host.calls.statement[0]?.resolve(answer);
  }

  await settle();
  return made;
}

const ROWS: ReadonlyArray<readonly [string, string]> = [['n.name', 'string']];
const ONE = [[{ string: 'w1' }]];

/** A row of the answer that says how the kinds are joined: stored from the kind that holds the relationship unless it says otherwise (`null`: in no sense that is known), and all there are. */
const join = (
  type: string,
  from: string,
  to: string,
  count: number,
  inverse: boolean | null = false,
): Join => ({ type, from, to, inverse: inverse ?? undefined, count, exact: true });

/** How the invented kinds are joined: sprockets hold the relationships of nine in all that widgets are on the other end of. */
const JOINS: readonly Join[] = [
  join('owns', 'sprockets', 'widgets', 7),
  join('owns', 'widgets', 'widgets', 2),
  join('runs_on', 'widgets', 'sprockets', 2),
];

/** Which kinds carry the key of the invented label: eight of the twelve widgets, and all three sprockets. */
const CARRIERS: readonly Carrier[] = [
  { kind: 'widgets', key: 'app', count: 8 },
  { kind: 'sprockets', key: 'app', count: 3 },
];

describe('the examples', () => {
  it('start from any resources, then the most numerous kind, what a joined kind is joined to, the most numerous relationship between two kinds and the most numerous label key, each bounded by its own limit', () => {
    const examples = examplesOf(catalogOf(), JOINS, CARRIERS, kindName);

    expect(examples.map((example) => example.id)).toEqual([
      'some',
      'list',
      'joined',
      'relationship',
      'label',
    ]);
    expect(examples.map((example) => example.text)).toEqual([
      'MATCH (n) RETURN n LIMIT 25',
      'MATCH (n:`widgets`) RETURN n.name AS name, n.scope AS scope',
      'MATCH (a:`sprockets`)-[r]-(b) RETURN a.name AS resource, type(r) AS relationship, b.kind AS kind, b.name AS other',
      'MATCH (a:`sprockets`)-[r:`owns`]-(b:`widgets`) RETURN r',
      'MATCH (n:`sprockets`) WHERE n.labels.`app` IS NOT NULL RETURN n.name AS name, n.scope AS scope, n.labels.`app` AS value',
    ]);
    expect(examples.map((example) => example.title)).toEqual([
      'Some resources',
      'List Widget',
      'Joins of Sprocket',
      'Resources joined by “owns”',
      'Sprocket label “app”',
    ]);
  });

  it('never filter or order by the label of a relationship, which the history refuses, and never order at all: an order over an answer that was cut is refused too', () => {
    for (const example of examplesOf(catalogOf(), JOINS, CARRIERS, kindName)) {
      expect(example.text).not.toMatch(/ORDER BY/u);
      expect(example.text).not.toMatch(/\br\.label\b|label\(r\)/u);
    }
  });

  it('take the most numerous of each, the first by name when they are as numerous', () => {
    const examples = examplesOf(
      catalogOf({
        types: [
          { name: 'b', count: 5 },
          { name: 'a', count: 5 },
          { name: 'c', count: 1 },
        ],
      }),
      JOINS,
      CARRIERS,
      kindName,
    );

    expect(examples.find((example) => example.id === 'list')?.text).toContain('`a`');

    const tied = examplesOf(
      catalogOf(),
      [join('owns', 'widgets', 'sprockets', 4), join('owns', 'sprockets', 'widgets', 4)],
      CARRIERS,
      kindName,
    );
    expect(tied.find((example) => example.id === 'relationship')?.text).toBe(
      'MATCH (a:`sprockets`)-[r:`owns`]-(b:`widgets`) RETURN r',
    );
  });

  it('start what follows a relationship from the end of the join that holds the fewer resources, since the history reads a statement from only part of a numerous kind, and the other end when the kind is not in the list', () => {
    const fewer = examplesOf(
      catalogOf(),
      [join('owns', 'widgets', 'sprockets', 5)],
      CARRIERS,
      kindName,
    );
    expect(fewer.find((example) => example.id === 'relationship')?.text).toBe(
      'MATCH (a:`sprockets`)-[r:`owns`]-(b:`widgets`) RETURN r',
    );

    const unlisted = examplesOf(
      catalogOf(),
      [join('owns', 'gadgets', 'sprockets', 5)],
      CARRIERS,
      kindName,
    );
    expect(unlisted.find((example) => example.id === 'relationship')?.text).toBe(
      'MATCH (a:`sprockets`)-[r:`owns`]-(b:`gadgets`) RETURN r',
    );
  });

  it('are made from a join of the most numerous relationship, and of another when the history tells of no join of it', () => {
    const other = examplesOf(
      catalogOf(),
      [join('runs_on', 'widgets', 'sprockets', 2)],
      CARRIERS,
      kindName,
    );

    expect(other.find((example) => example.id === 'relationship')?.text).toBe(
      'MATCH (a:`sprockets`)-[r:`runs_on`]-(b:`widgets`) RETURN r',
    );
    expect(other.find((example) => example.id === 'relationship')?.title).toBe(
      'Resources joined by “runs on”',
    );
  });

  it('count the rows of a pair of kinds together, whichever sense its relationships were stored in, when they take the most numerous join', () => {
    // Three relationships of one pair are stored from widgets and three more in no sense that is known: six in all, more than the five of the other pair, though no one row is.
    const rows = [
      join('owns', 'widgets', 'gadgets', 3),
      join('owns', 'widgets', 'gadgets', 3, null),
      join('owns', 'sprockets', 'gadgets', 5),
    ];
    const examples = examplesOf(catalogOf(), rows, CARRIERS, kindName);

    expect(examples.find((example) => example.id === 'relationship')?.text).toBe(
      'MATCH (a:`widgets`)-[r:`owns`]-(b:`gadgets`) RETURN r',
    );
  });

  it('are the ones that need no join when the history has told of none, and never one that may read nothing', () => {
    expect(examplesOf(catalogOf(), [], CARRIERS, kindName).map((example) => example.id)).toEqual([
      'some',
      'list',
      'label',
    ]);
  });

  it('are the one that reads any resources when the history holds nothing yet, and no more', () => {
    expect(
      examplesOf(catalogOf({ types: [], relationships: [], labelKeys: [] }), [], [], kindName).map(
        (example) => example.id,
      ),
    ).toEqual(['some']);
  });
});

describe('the example of a label', () => {
  const label = (catalog: GraphCatalogResult, carriers: readonly Carrier[]) =>
    examplesOf(catalog, JOINS, carriers, kindName).find((example) => example.id === 'label');
  const text = (kind: string, key: string) =>
    `MATCH (n:\`${kind}\`) WHERE n.labels.\`${key}\` IS NOT NULL RETURN n.name AS name, n.scope AS scope, n.labels.\`${key}\` AS value`;

  it('starts from a kind that carries the key, which a statement that starts from no kind may not read any resource of, and says the kind', () => {
    const example = label(catalogOf(), CARRIERS);

    expect(example?.text).toBe(text('sprockets', 'app'));
    expect(example).toMatchObject({ title: 'Sprocket label “app”' });
  });

  it('starts from the kind whose resources most carry the key, since the history reads only the first of a numerous kind: not the kind that holds most of them', () => {
    // Widgets hold six carriers of twelve, sprockets three of three: a read of the first resources of widgets may hold none of the six, and one of sprockets holds all three.
    const kinds = catalogOf();

    expect(
      label(kinds, [
        { kind: 'widgets', key: 'app', count: 6 },
        { kind: 'sprockets', key: 'app', count: 3 },
      ])?.text,
    ).toBe(text('sprockets', 'app'));
    expect(
      label(kinds, [
        { kind: 'sprockets', key: 'app', count: 3 },
        { kind: 'widgets', key: 'app', count: 6 },
      ])?.text,
    ).toBe(text('sprockets', 'app'));
  });

  it('takes the kind that holds more carriers when they are as large a part of the kinds, and the first by name when they hold as many', () => {
    const kinds = catalogOf({
      types: [
        { name: 'widgets', count: 10 },
        { name: 'sprockets', count: 5 },
        { name: 'gadgets', count: 5 },
      ],
    });

    expect(
      label(kinds, [
        { kind: 'widgets', key: 'app', count: 4 },
        { kind: 'sprockets', key: 'app', count: 2 },
      ])?.text,
    ).toBe(text('widgets', 'app'));
    expect(
      label(kinds, [
        { kind: 'sprockets', key: 'app', count: 2 },
        { kind: 'gadgets', key: 'app', count: 2 },
      ])?.text,
    ).toBe(text('gadgets', 'app'));
  });

  it('takes a kind the list of kinds does not hold only when no other carries the key, and never one that carries it by no resource', () => {
    const kinds = catalogOf();

    expect(
      label(kinds, [
        { kind: 'gizmos', key: 'app', count: 4 },
        { kind: 'widgets', key: 'app', count: 1 },
      ])?.text,
    ).toBe(text('widgets', 'app'));
    expect(label(kinds, [{ kind: 'gizmos', key: 'app', count: 4 }])?.text).toBe(
      text('gizmos', 'app'),
    );
    expect(label(kinds, [{ kind: 'widgets', key: 'app', count: 0 }])).toBeUndefined();
  });

  it('is of the most numerous key that some kind is known to carry: the next when the history names no kind of the first, since a list that was cut leaves some out', () => {
    const kinds = catalogOf({
      labelKeys: [
        { name: 'app', count: 10 },
        { name: 'tier', count: 4 },
        { name: 'zone', count: 4 },
      ],
    });

    expect(
      label(kinds, [
        { kind: 'widgets', key: 'tier', count: 4 },
        { kind: 'sprockets', key: 'zone', count: 3 },
      ])?.text,
    ).toBe(text('widgets', 'tier'));
    expect(
      label(kinds, [
        { kind: 'sprockets', key: 'zone', count: 3 },
        { kind: 'widgets', key: 'tier', count: 4 },
      ])?.text,
    ).toBe(text('widgets', 'tier'));
  });

  it('is not offered when the history has told of no kind that carries a key, or of none that carries one it lists: an example that may read nothing is worse than none', () => {
    expect(label(catalogOf(), [])).toBeUndefined();
    expect(label(catalogOf(), [{ kind: 'widgets', key: 'unlisted', count: 4 }])).toBeUndefined();
    expect(label(catalogOf({ labelKeys: [] }), CARRIERS)).toBeUndefined();
  });

  it('writes the kind and the key in backticks, a backtick in them twice', () => {
    const kinds = catalogOf({
      types: [{ name: 'acme.example/odd`kind', count: 3 }],
      labelKeys: [{ name: 'app.example/odd`key', count: 3 }],
    });

    expect(
      label(kinds, [{ kind: 'acme.example/odd`kind', key: 'app.example/odd`key', count: 3 }])?.text,
    ).toBe(text('acme.example/odd``kind', 'app.example/odd``key'));
  });
});

describe('what is recorded, as a pane lists it', () => {
  async function pane(
    catalog = catalogOf(),
    access = recording(),
    joins: readonly Join[] = [],
    carriers: readonly Carrier[] = [],
  ) {
    const made = world({ params: { plugin: PLUGIN, connection: CONNECTION, view: 'query' } });
    made.attach();
    made.host.calls.info[0]?.resolve(info({ recording: access }));
    await settle();
    made.kinds.calls[0]?.resolve(NAMES);
    await settle();
    return catalogueOf(catalog, joins, carriers, made.model.getSnapshot());
  }

  it('lists kinds by the name the page says them with, the token beside it when it is another, with how many of each, in order of name', async () => {
    const { kinds } = await pane();

    expect(kinds).toEqual([
      { id: 'sprockets', title: 'Sprocket', detail: 'sprockets', count: 3 },
      { id: 'widgets', title: 'Widget', detail: 'widgets', count: 12 },
    ]);
  });

  it('lists relationships by the word the page says them with, and label keys as they are', async () => {
    const { relationships, labelKeys } = await pane();

    expect(relationships).toEqual([
      { id: 'owns', title: 'Owns', detail: undefined, count: 9 },
      { id: 'runs_on', title: 'Runs on', detail: 'runs_on', count: 2 },
    ]);
    expect(labelKeys).toEqual([{ id: 'app', title: 'app', detail: undefined, count: 10 }]);
  });

  it('says a list that was cut, a kind that was not observed, and the relationships that are not recorded', async () => {
    const { notes } = await pane(
      catalogOf({
        truncation: { truncated: true, causes: ['rows'] },
        coverage: { ...COMPLETE, partial: true },
      }),
    );

    expect(notes.map((note) => note.id)).toEqual(['cut', 'partial', 'unrecorded']);
    expect(notes.at(-1)?.message).toBe('Not recorded yet: selects.');
  });

  it('says nothing of what it does not know', async () => {
    const { notes } = await pane(catalogOf(), recording({ unrecordedRelationships: [] }));

    expect(notes).toEqual([]);
  });
});

describe('the notes about an answer', () => {
  it('say nothing of an answer that is whole and was read as asked', async () => {
    const made = await answered(answerRows(ROWS, ONE));

    expect(statementNotesOf(made.model.getSnapshot())).toEqual([]);
  });

  it('say a cut by what cut it, in a sentence for each cause, and not the same twice', async () => {
    const made = await answered(
      answerRows(ROWS, [[{ string: 'w1' }], [{ string: 'w2' }], [{ string: 'w3' }]], {
        meta: { complete: false, truncated: ['rows', 'scan', 'rows'], maxRows: 3 },
      }),
    );
    const [note] = statementNotesOf(made.model.getSnapshot());

    expect(note).toMatchObject({ id: 'cut', tone: 'warning', title: 'Row limit +1' });
    expect(note?.message).toBe(
      'The answer reached its limit of 3 rows, and more exist. The read stopped at its time limit before it had looked through everything.',
    );
  });

  it('never say the answer reached its limit on rows when it is short of it: a step of the statement that stopped at a bound of its own cut it, with a few rows or none', async () => {
    // What a real history answers to a pattern that names no kind: the first step stops at its own bound on how many resources it starts from, and the rows that were read are far short of the 1000 the answer may hold.
    const few = await answered(
      answerRows(ROWS, ONE, { meta: { complete: false, truncated: ['rows'], maxRows: 1000 } }),
    );
    const none = await answered(
      answerRows(ROWS, [], { meta: { complete: false, truncated: ['rows'], maxRows: 1000 } }),
    );
    const said =
      'A step of the statement stopped at its limit on rows, and more qualified, so rows that match may be missing. Narrow the statement to read them.';

    expect(statementNotesOf(few.model.getSnapshot())[0]).toMatchObject({
      id: 'cut',
      message: said,
    });
    expect(statementNotesOf(none.model.getSnapshot())[0]).toMatchObject({
      id: 'cut',
      message: said,
    });
  });

  it('say a cause the page has no word for as the read being cut by a limit', async () => {
    const made = await answered(
      answerRows(ROWS, ONE, { meta: { complete: false, truncated: ['something_new'] } }),
    );

    expect(statementNotesOf(made.model.getSnapshot())[0]?.message).toBe(
      'The read was cut by a limit.',
    );
  });

  it('say which kinds were not observed, by the names the page gives them, and that there are others when the history named more', async () => {
    const some = await answered(
      answerRows(ROWS, ONE, {
        meta: {
          complete: false,
          partial: true,
          unobserved: [
            { connection: 'e1', type: 'widgets', scope: 'a=1' },
            { connection: 'e1', type: 'widgets', scope: 'a=2' },
          ],
          unobservedTotal: 2,
        },
      }),
    );
    expect(statementNotesOf(some.model.getSnapshot())[0]).toMatchObject({
      id: 'partial',
      tone: 'warning',
      message:
        'Widget was not observed for part of the time the statement reads, so rows may be missing: that is unknown, not absent.',
    });

    const more = await answered(
      answerRows(ROWS, ONE, {
        meta: {
          complete: false,
          partial: true,
          unobserved: [{ connection: 'e1', type: 'widgets', scope: 'a=1' }],
          unobservedTotal: 40,
        },
      }),
    );
    expect(statementNotesOf(more.model.getSnapshot())[0]?.message).toContain(
      'Widget and others were not observed',
    );

    const unnamed = await answered(
      answerRows(ROWS, ONE, { meta: { complete: false, partial: true } }),
    );
    expect(statementNotesOf(unnamed.model.getSnapshot())[0]?.message).toBe(
      'Some of what the statement reads was not observed for part of the time it reads, so rows may be missing: that is unknown, not absent.',
    );
  });

  it('say nothing of the statement’s own limit holding rows back, which is no cut: the footer shows the clause', async () => {
    const made = await answered(answerRows(ROWS, ONE, { meta: { limitReached: true } }));

    expect(statementNotesOf(made.model.getSnapshot())).toEqual([]);
  });

  it('say nothing of the time shown, whether the statement read it or took another: the toolbar shows the statement’s own time, and the footer the time the answer read', async () => {
    const ignored = await answered(answerRows(ROWS, ONE, { meta: { live: true } }), {
      at: '1500000',
    });
    const own = await answered(
      answerRows(ROWS, ONE, {
        meta: { live: false, asOf: instantOfWire('2026-11-16T00:00:00.000000Z') },
      }),
      { at: '1500000' },
    );

    expect(statementNotesOf(ignored.model.getSnapshot())).toEqual([]);
    expect(statementNotesOf(own.model.getSnapshot())).toEqual([]);
  });
});

describe('a statement that was edited since it ran', () => {
  /** The page on the Query view with a statement in the editor that was never run. */
  async function opened(text: string): Promise<World> {
    const made = world({ params: { plugin: PLUGIN, connection: CONNECTION, view: 'query' } });
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    made.kinds.calls[0]?.resolve(NAMES);
    await settle();
    made.model.setStatement(text);
    return made;
  }

  it('is edited for an answer, a refusal and a failure, and not before a run, while it runs or after it was cancelled', async () => {
    const ready = await answered(answerRows(ROWS, ONE));
    expect(isEdited(ready.model.getSnapshot().query)).toBe(false);
    ready.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(isEdited(ready.model.getSnapshot().query)).toBe(true);
    ready.model.setStatement('MATCH (n) RETURN n.name LIMIT 5');
    expect(isEdited(ready.model.getSnapshot().query)).toBe(false);

    const refused = await answered(refusal('Expected RETURN.', 1, 1));
    refused.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(isEdited(refused.model.getSnapshot().query)).toBe(true);

    const failed = await answered({
      reject: {
        type: 'omniview:internal',
        title: 'Internal error',
        status: 500,
        detail: 'The operation could not be completed.',
      },
    });
    failed.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(isEdited(failed.model.getSnapshot().query)).toBe(true);

    const fresh = await opened('MATCH (n) RETURN n');
    expect(isEdited(fresh.model.getSnapshot().query)).toBe(false);

    const running = await answered(answerRows(ROWS, ONE));
    running.model.runStatement();
    running.model.setStatement('MATCH (n) RETURN n LIMIT 3');
    expect(isEdited(running.model.getSnapshot().query)).toBe(false);
    running.model.cancelStatement();
    expect(isEdited(running.model.getSnapshot().query)).toBe(false);
  });

  it('is cleared by running it, which makes the answer the one of the text that is in the editor', async () => {
    const made = await answered(answerRows(ROWS, ONE));
    made.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    made.model.runStatement();
    made.host.calls.statement[1]?.resolve(answerRows(ROWS, ONE));
    await settle();

    expect(isEdited(made.model.getSnapshot().query)).toBe(false);
  });

  it('makes Run the main command while there is something new to run: text that was edited, text that never ran, and while it runs; not for an answer that is the text’s own, or an empty editor', async () => {
    const never = await opened('MATCH (n) RETURN n');
    expect(runIsPrimary(never.model.getSnapshot().query)).toBe(true);

    const empty = await opened('  \n ');
    expect(runIsPrimary(empty.model.getSnapshot().query)).toBe(false);

    const ran = await answered(answerRows(ROWS, ONE));
    expect(runIsPrimary(ran.model.getSnapshot().query)).toBe(false);
    ran.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(runIsPrimary(ran.model.getSnapshot().query)).toBe(true);
    ran.model.setStatement('MATCH (n) RETURN n.name LIMIT 5');
    expect(runIsPrimary(ran.model.getSnapshot().query)).toBe(false);
    ran.model.runStatement();
    expect(runIsPrimary(ran.model.getSnapshot().query)).toBe(true);
    ran.model.cancelStatement();
    expect(runIsPrimary(ran.model.getSnapshot().query)).toBe(false);
  });

  it('asks before an example takes the place of text that was edited and has not run, and never for text that ran or for none', async () => {
    const empty = await opened('   ');
    expect(replacesUnrun(empty.model.getSnapshot().query)).toBe(false);

    const never = await opened('MATCH (n) RETURN n');
    expect(replacesUnrun(never.model.getSnapshot().query)).toBe(true);

    const ran = await answered(answerRows(ROWS, ONE));
    expect(replacesUnrun(ran.model.getSnapshot().query)).toBe(false);
    ran.model.setStatement('MATCH (n) RETURN n LIMIT 2');
    expect(replacesUnrun(ran.model.getSnapshot().query)).toBe(true);
    ran.model.setStatement('MATCH (n) RETURN n.name LIMIT 5');
    expect(replacesUnrun(ran.model.getSnapshot().query)).toBe(false);
  });

  it('asks too when the last run covered only a part of the text, for the rest of it has not run; not for a run of all of it', async () => {
    const made = await answered(answerRows(ROWS, ONE));
    made.model.attachParts(partOf);
    made.model.setStatement('MATCH (n) RETURN n.name LIMIT 5; MATCH (m) RETURN m.name LIMIT 6');
    made.model.setStatementSelection({ start: 2, end: 2 });
    made.model.runStatement();
    made.host.calls.statement.at(-1)?.resolve(answerRows(ROWS, ONE));
    await settle();

    expect(made.model.getSnapshot().query).toMatchObject({ ran: true, changed: false });
    expect(replacesUnrun(made.model.getSnapshot().query)).toBe(true);

    made.model.setStatement('MATCH (n) RETURN n.name LIMIT 5;');
    made.model.runStatement();
    made.host.calls.statement.at(-1)?.resolve(answerRows(ROWS, ONE));
    await settle();
    expect(replacesUnrun(made.model.getSnapshot().query)).toBe(false);
  });
});

describe('the time a statement names itself', () => {
  it('is the instant it writes, said as the page says an instant, in place of the time to choose', () => {
    expect(ownTimeOf("AS OF '2026-11-16T00:00:00.000000Z' MATCH (n) RETURN n", say)).toEqual({
      text: `As of ${say.moment(instantOfWire('2026-11-16T00:00:00.000000Z') ?? '')}`,
      written: false,
    });
    expect(ownTimeOf("as of '2026-11-16T00:00:00Z'\nMATCH (n) RETURN n", say)).toEqual({
      text: `As of ${say.moment(instantOfWire('2026-11-16T00:00:00Z') ?? '')}`,
      written: false,
    });
  });

  it('is now for now(), and what is written for a time the page cannot read: a parameter, a call, a string that is no instant', () => {
    expect(ownTimeOf('AS OF now() MATCH (n) RETURN n', say)).toEqual({
      text: 'Now',
      written: false,
    });
    expect(ownTimeOf('AS OF NOW( ) MATCH (n) RETURN n', say)).toEqual({
      text: 'Now',
      written: false,
    });
    expect(ownTimeOf('AS OF $at MATCH (n) RETURN n', say)).toEqual({
      text: 'AS OF $at',
      written: true,
    });
    expect(ownTimeOf("AS OF now() - duration('PT1H') MATCH (n) RETURN n", say)).toEqual({
      text: "AS OF now() - duration('PT1H')",
      written: true,
    });
    expect(ownTimeOf("AS OF 'yesterday' MATCH (n) RETURN n", say)).toEqual({
      text: "AS OF 'yesterday'",
      written: true,
    });
  });

  it('is none for a statement that names none, which reads the time of the page', () => {
    expect(ownTimeOf('MATCH (n) RETURN n', say)).toBeUndefined();
    expect(ownTimeOf("MATCH (n) WHERE n.name = 'AS OF now()' RETURN n", say)).toBeUndefined();
    expect(ownTimeOf('AS OF', say)).toBeUndefined();
  });
});

describe('the note about a kind that the statement names as the page does', () => {
  const NONE = answerRows(ROWS, []);
  const SAME: ReadonlyMap<string, string> = new Map([
    ['acme.example/reports', 'Report'],
    ['beta.example/reports', 'Report'],
    ['gamma.example/reports', 'Report'],
    ['widgets', 'Widget'],
  ]);
  const SHARED = catalogOf({
    types: [
      { name: 'acme.example/reports', count: 4 },
      { name: 'beta.example/reports', count: 2 },
      { name: 'widgets', count: 9 },
    ],
  });
  const notes = async (
    text: string,
    answer: Answer = NONE,
    read: {
      readonly names?: ReadonlyMap<string, string>;
      readonly catalog?: GraphCatalogResult | undefined;
    } = { catalog: catalogOf() },
  ): Promise<readonly StatementNote[]> =>
    statementNotesOf((await answered(answer, {}, { text, ...read })).model.getSnapshot());

  it('says the history names the kind by its token, shows the token as a statement writes it, and offers the statement with the token in place of the name', async () => {
    expect(await notes('MATCH (n:Widget) RETURN n.name LIMIT 5')).toEqual([
      {
        id: 'kind:Widget',
        tone: 'info',
        title: 'Kind token',
        message:
          'The statement says “Widget”, which is how this page names a kind. A statement names it by its token, `widgets`.',
        offers: [{ label: 'Use `widgets`', text: 'MATCH (n:`widgets`) RETURN n.name LIMIT 5' }],
      },
    ]);
  });

  it('says it for each name of the statement, and replaces the name in every place it is written', async () => {
    const found = await notes('MATCH (a:Widget)-[r]-(b:Sprocket), (c:Widget) RETURN a.name');

    expect(found.map((note) => note.id)).toEqual(['kind:Widget', 'kind:Sprocket']);
    expect(found[0]?.offers).toEqual([
      {
        label: 'Use `widgets`',
        text: 'MATCH (a:`widgets`)-[r]-(b:Sprocket), (c:`widgets`) RETURN a.name',
      },
    ]);
    expect(found[1]?.offers).toEqual([
      {
        label: 'Use `sprockets`',
        text: 'MATCH (a:Widget)-[r]-(b:`sprockets`), (c:Widget) RETURN a.name',
      },
    ]);
  });

  it('names the token of a kind whose name has punctuation, as a statement writes it, and finds the name in backticks', async () => {
    const names = new Map([['acme.example/left-hand-widgets', 'Left-hand Widget (legacy)']]);
    const [note] = await notes('MATCH (n:`Left-hand Widget (legacy)`) RETURN n', NONE, {
      names,
      catalog: catalogOf({ types: [{ name: 'acme.example/left-hand-widgets', count: 1 }] }),
    });

    expect(note?.message).toBe(
      'The statement says “Left-hand Widget (legacy)”, which is how this page names a kind. A statement names it by its token, `acme.example/left-hand-widgets`.',
    );
    expect(note?.offers).toEqual([
      {
        label: 'Use `acme.example/left-hand-widgets`',
        text: 'MATCH (n:`acme.example/left-hand-widgets`) RETURN n',
      },
    ]);
  });

  it('offers each of the kinds that share the name, by token, and chooses none', async () => {
    const [note, ...more] = await notes('MATCH (n:Report) RETURN n.name', NONE, {
      names: SAME,
      catalog: SHARED,
    });

    expect(more).toEqual([]);
    expect(note?.message).toBe(
      'The statement says “Report”, which is how this page names more than one kind. A statement names one by its token: `acme.example/reports`, `beta.example/reports`.',
    );
    expect(note?.offers?.map((offer) => offer.label)).toEqual([
      'Use `acme.example/reports`',
      'Use `beta.example/reports`',
    ]);
    expect(note?.offers?.map((offer) => offer.text)).toEqual([
      'MATCH (n:`acme.example/reports`) RETURN n.name',
      'MATCH (n:`beta.example/reports`) RETURN n.name',
    ]);
  });

  it('offers nothing, and still names the tokens, when more kinds share the name than a notice has commands for', async () => {
    const crowded = catalogOf({
      types: [
        { name: 'acme.example/reports', count: 4 },
        { name: 'beta.example/reports', count: 2 },
        { name: 'gamma.example/reports', count: 1 },
      ],
    });
    const [note] = await notes('MATCH (n:Report) RETURN n.name', NONE, {
      names: SAME,
      catalog: crowded,
    });

    expect(note?.message).toBe(
      'The statement says “Report”, which is how this page names more than one kind. A statement names one by its token: `acme.example/reports`, `beta.example/reports`, `gamma.example/reports`.',
    );
    expect(note).not.toHaveProperty('offers');
  });

  it('says it for an answer that is empty and is not complete too: it says nothing of why nothing matched', async () => {
    const [note] = await notes(
      'MATCH (n:Widget) RETURN n.name',
      answerRows(ROWS, [], { meta: { complete: false, truncated: ['scan'] } }),
    );

    expect(note?.id).toBe('kind:Widget');
    expect(note?.message).not.toMatch(/matched/u);
  });

  it('says nothing when the answer holds rows: the name found something', async () => {
    expect(await notes('MATCH (n:Widget) RETURN n.name', answerRows(ROWS, ONE))).toEqual([]);
  });

  it('says nothing for a refusal or a failure, which are said in their own words', async () => {
    expect(
      await notes('MATCH (n:Widget) RETURN', refusal('Expected an expression.', 1, 24)),
    ).toEqual([]);
    expect(
      await notes('MATCH (n:Widget) RETURN n', {
        reject: {
          type: 'omniview:internal',
          title: 'Internal error',
          status: 500,
          detail: 'The operation could not be completed.',
        },
      }),
    ).toEqual([]);
  });

  it('says nothing when the label is a token, or the name of no kind', async () => {
    expect(await notes('MATCH (n:widgets) RETURN n.name')).toEqual([]);
    expect(await notes('MATCH (n:`widgets`) RETURN n.name')).toEqual([]);
    expect(await notes('MATCH (n:Cog) RETURN n.name')).toEqual([]);
    expect(await notes("MATCH (n) WHERE n.kind = 'Widget' RETURN n.name")).toEqual([]);
  });

  it('says nothing while what is recorded is not read, or could not be, since the page then knows no kind to name', async () => {
    expect(await notes('MATCH (n:Widget) RETURN n.name', NONE, { catalog: undefined })).toEqual([]);
  });

  it('says nothing while the text is not the one that ran, and says it again when it is the same text: the note is of the statement that was answered', async () => {
    const made = await answered(
      NONE,
      {},
      { text: 'MATCH (n:Widget)\nRETURN n.name', catalog: catalogOf() },
    );
    made.model.setStatement('MATCH (n:Widget)\nRETURN n.name LIMIT 3');
    expect(statementNotesOf(made.model.getSnapshot())).toEqual([]);

    made.model.setStatement('MATCH (n:Widget)\r\nRETURN n.name');
    expect(statementNotesOf(made.model.getSnapshot()).map((note) => note.id)).toEqual([
      'kind:Widget',
    ]);
    expect(statementNotesOf(made.model.getSnapshot())[0]?.offers?.[0]?.text).toBe(
      'MATCH (n:`widgets`)\r\nRETURN n.name',
    );
  });

  it('puts it first, before what the answer leaves out', async () => {
    const found = await notes(
      'MATCH (n:Widget) RETURN n.name',
      answerRows(ROWS, [], { meta: { complete: false, partial: true } }),
    );

    expect(found.map((note) => note.id)).toEqual(['kind:Widget', 'partial']);
  });
});

describe('the line under the result', () => {
  const WHOLE = 'MATCH (n) RETURN n.name';
  /** `count` rows of one column, named. */
  const named = (count: number): unknown[][] =>
    Array.from({ length: count }, (_, index) => [{ string: `w${String(index)}` }]);
  const footer = async (
    meta: Record<string, unknown> = {},
    rows: readonly unknown[][] = ONE,
    text = WHOLE,
    read: { readonly rows?: number; readonly bindings?: Readonly<Record<string, string>> } = {},
  ) => {
    const made = await answered(answerRows(ROWS, rows, { meta }), {}, { text, ...read });
    const line = statementFooterOf(made.model.getSnapshot(), say);
    if (line === undefined) {
      throw new Error('There is no line under the result.');
    }

    return line;
  };

  it('says how many rows when the answer is whole, the time it read and how long the read took, and no mark, no clause, no more rows', async () => {
    const made = world({ params: { plugin: PLUGIN, connection: CONNECTION, view: 'query' } });
    made.attach();
    made.host.calls.info[0]?.resolve(info());
    await settle();
    made.model.setStatement(WHOLE);
    made.model.runStatement();
    made.advance(120);
    made.host.calls.statement[0]?.resolve(answerRows(ROWS, [...ONE, ...ONE]));
    await settle();

    expect(statementFooterOf(made.model.getSnapshot(), say)).toEqual({
      start: [{ value: '2', label: 'rows' }],
      limit: undefined,
      size: '500',
      sizes: [
        { value: '100', label: '100 per page' },
        { value: '500', label: '500 per page' },
        { value: '1000', label: '1,000 per page' },
        { value: '5000', label: '5,000 per page' },
        { value: '10000', label: '10,000 per page' },
      ],
      more: undefined,
      end: [
        { text: `Now, ${say.moment(instantOfWire(WIRE_TIME) ?? '')}`, tone: 'muted' },
        { text: '120 ms', tone: 'muted' },
      ],
    });
  });

  it('says one row in the singular, and thousands set apart', async () => {
    expect((await footer()).start[0]).toEqual({ value: '1', label: 'row' });
    expect((await footer({}, named(1_200))).start[0]).toEqual({ value: '1,200', label: 'rows' });
  });

  it('says how long the read took in milliseconds, and in seconds from a second on', async () => {
    const took = async (ms: number) => {
      const made = world({ params: { plugin: PLUGIN, connection: CONNECTION, view: 'query' } });
      made.attach();
      made.host.calls.info[0]?.resolve(info());
      await settle();
      made.model.setStatement(WHOLE);
      made.model.runStatement();
      made.advance(ms);
      made.host.calls.statement[0]?.resolve(answerRows(ROWS, ONE));
      await settle();
      return statementFooterOf(made.model.getSnapshot(), say)?.end.at(-1);
    };

    expect(await took(84)).toEqual({ text: '84 ms', tone: 'muted' });
    expect(await took(999)).toEqual({ text: '999 ms', tone: 'muted' });
    expect(await took(1_240)).toEqual({ text: '1.2 s', tone: 'muted' });
  });

  it('says a cut of the rows by the count itself, at least, in the warning tone, with the bound for its tip, and no glyph beside it', async () => {
    const line = await footer({ complete: false, truncated: ['rows'], maxRows: 500 }, named(500));

    expect(line.start).toEqual([
      { value: '500+', label: 'rows', tone: 'warning', detail: 'Row limit' },
    ]);
    expect(line.limit).toBeUndefined();
  });

  it('says the statement’s own LIMIT holding the answer by the count at least, with no tone and no tip, and the clause as it is written beside it', async () => {
    const line = await footer(
      { complete: false, limitReached: true },
      named(50),
      'MATCH (n) RETURN n.name\nLIMIT   50',
    );

    expect(line.start).toEqual([{ value: '50+', label: 'rows' }]);
    expect(line.limit).toBe('LIMIT 50');
  });

  it('says both when a bound cut the rows short of the statement’s own LIMIT, and the clause even when it held nothing back', async () => {
    const both = await footer(
      { complete: false, truncated: ['rows'], maxRows: 500 },
      named(500),
      'MATCH (n) RETURN n.name LIMIT 2000',
    );
    expect(both.start).toEqual([
      { value: '500+', label: 'rows', tone: 'warning', detail: 'Row limit' },
    ]);
    expect(both.limit).toBe('LIMIT 2000');

    const whole = await footer({}, named(3), 'MATCH (n) RETURN n.name LIMIT $count', {
      bindings: { count: '3' },
    });
    expect(whole.start).toEqual([{ value: '3', label: 'rows' }]);
    expect(whole.limit).toBe('LIMIT $count');
  });

  it('says no clause for a statement that has none, and never one that is only in a string or a comment', async () => {
    expect(
      (await footer({}, ONE, "MATCH (n) WHERE n.name = 'LIMIT 5' RETURN n.name // LIMIT 3")).limit,
    ).toBeUndefined();
  });

  it('says what the answer may get wrong by a mark with a name, and none when it is complete: partly observed, or not known to be complete', async () => {
    expect((await footer({ complete: false, partial: true })).start).toMatchObject([
      { value: '1', label: 'row' },
      { badge: { icon: 'circle-half', tone: 'warning', label: 'Partly observed' } },
    ]);
    expect((await footer({ complete: false })).start).toMatchObject([
      { value: '1', label: 'row' },
      { badge: { icon: 'circle-dashed', tone: 'warning', label: 'Maybe incomplete' } },
    ]);
    expect((await footer({ complete: true })).start).toEqual([{ value: '1', label: 'row' }]);
  });

  it('keeps the unobserved mark beside LIMIT when only the number of unobserved populations is known', async () => {
    const line = await footer(
      { complete: false, partial: false, unobserved: [], unobservedTotal: 1, limitReached: true },
      ONE,
      'MATCH (n) RETURN n.name LIMIT 1',
    );
    expect(line.start).toMatchObject([
      { value: '1+', label: 'rows' },
      { badge: { icon: 'circle-half', tone: 'warning', label: 'Partly observed' } },
    ]);
    expect(line.limit).toBe('LIMIT 1');
  });

  it('does not say maybe incomplete when something else says what was left out: a bound, or the statement’s own LIMIT', async () => {
    expect((await footer({ complete: false, truncated: ['scan'] })).start).toEqual([
      { value: '1+', label: 'rows', tone: 'warning', detail: 'Scan limit' },
    ]);
    expect(
      (
        await footer(
          { complete: false, limitReached: true },
          ONE,
          'MATCH (n) RETURN n.name LIMIT 1',
        )
      ).start,
    ).toEqual([{ value: '1+', label: 'rows' }]);
  });

  it('says the time it was read as of when that is a past one, and nothing of the time when the answer reads no one instant', async () => {
    expect(
      (await footer({ live: false, asOf: instantOfWire('2026-11-16T00:00:00.000000Z') })).end[0],
    ).toEqual({
      text: `As of ${say.moment(instantOfWire('2026-11-16T00:00:00.000000Z') ?? '')}`,
      tone: 'muted',
    });
    expect((await footer({ live: false, asOf: '' })).end).toEqual([
      { text: '0 ms', tone: 'muted' },
    ]);
    expect((await footer({ live: true, asOf: '' })).end[0]).toEqual({ text: 'Now', tone: 'muted' });
  });

  it('says the times that are only bounds by one tilde, with the number of rows that hold a resource or a relationship found after a gap', async () => {
    const gapped = { ...wireNode('widgets', 'w1'), fromGap: '1794880800000000' };
    const made = await answered(
      answerRows([['n', 'node']], [[{ node: 0 }], [{ node: 1 }], [{ node: 2 }]], {
        graph: {
          nodes: [
            gapped,
            wireNode('widgets', 'w2'),
            { ...gapped, resource: wireNode('widgets', 'w3').resource },
          ],
          edges: [],
        },
      }),
    );

    expect(statementFooterOf(made.model.getSnapshot(), say)?.start).toEqual([
      { value: '3', label: 'rows' },
      {
        badge: {
          range: true,
          count: 2,
          label: 'Times are ranges',
          description:
            'A resource or a relationship in these rows was found after a gap in what was observed, so its time is known only to lie between two moments.',
        },
      },
    ]);
  });

  it('says a bare instant that is a bound as the same mark with no number, since no row can be counted, and says both when both hold', async () => {
    const bare = await footer({ boundedInstants: true });
    expect(bare.start).toMatchObject([
      { value: '1', label: 'row' },
      {
        badge: {
          range: true,
          label: 'Times are ranges',
          description: expect.stringContaining('A cell of a time can’t say which') as string,
        },
      },
    ]);
    expect(bare.start[1]).not.toHaveProperty('badge.count');

    const gapped = { ...wireNode('widgets', 'w1'), fromGap: '1794880800000000' };
    const both = await answered(
      answerRows([['n', 'node']], [[{ node: 0 }]], {
        graph: { nodes: [gapped], edges: [] },
        meta: { boundedInstants: true },
      }),
    );
    expect(statementFooterOf(both.model.getSnapshot(), say)?.start[1]).toMatchObject({
      badge: {
        range: true,
        count: 1,
        description: expect.stringMatching(
          /between two moments\. Some time in the cells/u,
        ) as string,
      },
    });
  });

  it('says no such mark of an answer none of whose times is a bound, whatever its notices say', async () => {
    const made = await answered(
      answerRows([['n', 'node']], [[{ node: 0 }]], {
        graph: { nodes: [wireNode('widgets', 'w1')], edges: [] },
        meta: { notices: ['valid_from or valid_to of some versions in this answer is a bound.'] },
      }),
    );

    expect(statementFooterOf(made.model.getSnapshot(), say)?.start).toEqual([
      { value: '1', label: 'row' },
    ]);
  });

  it('is none until there is an answer', async () => {
    const made = await answered({
      reject: {
        type: 'omniview:internal',
        title: 'Internal error',
        status: 500,
        detail: 'The operation could not be completed.',
      },
    });

    expect(statementFooterOf(made.model.getSnapshot(), say)).toBeUndefined();
  });

  describe('Load more', () => {
    const cut = { complete: false, truncated: ['rows'], maxRows: 500 };

    it('is offered, with the next step of rows, while the rows are what cut the answer and it holds as many as it was asked for', async () => {
      expect((await footer(cut, named(500))).more).toEqual({ kind: 'available', rows: 1_000 });
      expect(
        (await footer({ ...cut, maxRows: 100 }, named(100), WHOLE, { rows: 100 })).more,
      ).toEqual({ kind: 'available', rows: 500 });
      expect(
        (await footer({ ...cut, maxRows: 1000 }, named(1_000), WHOLE, { rows: 1_000 })).more,
      ).toEqual({ kind: 'available', rows: 5_000 });
      expect(
        (await footer({ ...cut, maxRows: 5000 }, named(5_000), WHOLE, { rows: 5_000 })).more,
      ).toEqual({ kind: 'available', rows: 10_000 });
    });

    it('hides Load more and page sizes above the budget of the statement answer', async () => {
      const budget = { unbounded: false, rounds: 2, operations: 6, anchors: 50, rows: 500 };
      const made = await answered(
        { ...answerRows(ROWS, named(500), { meta: cut }), budget },
        {},
        { text: WHOLE },
      );

      const line = statementFooterOf(made.model.getSnapshot(), say);
      expect(line?.sizes.map(({ value }) => value)).toEqual(['100', '500']);
      expect(line?.more).toBeUndefined();
    });

    it('says the steps are used up at the most the host returns', async () => {
      expect(
        (await footer({ ...cut, maxRows: 10000 }, named(10_000), WHOLE, { rows: 10_000 })).more,
      ).toEqual({ kind: 'maximum' });
    });

    it('is not offered for an answer that is whole', async () => {
      expect((await footer({}, named(500))).more).toBeUndefined();
    });

    it('is not offered when another bound cut the answer, alone or beside the rows: narrowing the statement is what shows more', async () => {
      expect(
        (await footer({ complete: false, truncated: ['scan'], maxRows: 500 }, named(500))).more,
      ).toBeUndefined();
      expect(
        (await footer({ complete: false, truncated: ['nodes'] }, named(500))).more,
      ).toBeUndefined();
      expect(
        (await footer({ complete: false, truncated: ['rows', 'scan'], maxRows: 500 }, named(500)))
          .more,
      ).toBeUndefined();
    });

    it('is not offered when a step of the statement stopped at a bound of its own with fewer rows than the answer may hold', async () => {
      expect((await footer(cut, named(40))).more).toBeUndefined();
      expect((await footer(cut, [])).more).toBeUndefined();
    });

    it('is not offered when the statement’s own LIMIT held the answer, whatever else cut it', async () => {
      expect(
        (
          await footer(
            { ...cut, limitReached: true },
            named(500),
            'MATCH (n) RETURN n.name LIMIT 500',
          )
        ).more,
      ).toBeUndefined();
      expect(
        (
          await footer(
            { complete: false, limitReached: true },
            named(50),
            'MATCH (n) RETURN n.name LIMIT 50',
          )
        ).more,
      ).toBeUndefined();
    });
  });
});

describe('the facts of a failed statement', () => {
  it('say what failed, why in the host’s words, which connection and which request, for a person who reports it', () => {
    expect(
      failureRowsOf(
        {
          kind: 'other',
          title: 'Internal error',
          detail: 'The operation could not be completed.',
          requestId: 'req_41',
        },
        'North',
      ),
    ).toEqual([
      { label: 'What failed', value: 'Running the statement' },
      { label: 'Why', value: 'The operation could not be completed.' },
      { label: 'Connection', value: 'North' },
      { label: 'Request', value: 'req_41', mono: true },
    ]);
  });

  it('leave out what is not known, and say the title when the host gave no sentence', () => {
    expect(
      failureRowsOf(
        { kind: 'other', title: 'Internal error', detail: '', requestId: undefined },
        '',
      ),
    ).toEqual([
      { label: 'What failed', value: 'Running the statement' },
      { label: 'Why', value: 'Internal error' },
    ]);
  });
});

describe('the title of a statement tab', () => {
  it('is the first words of the statement, on one line', () => {
    expect(titleOf('MATCH (n)\n   RETURN n')).toBe('MATCH (n) RETURN n');
  });

  it('begins after the comments and the space before the statement', () => {
    expect(titleOf('  // the widgets\n/* and more */\nMATCH (n) RETURN n')).toBe(
      'MATCH (n) RETURN n',
    );
  });

  it('is cut at twenty-eight characters with an ellipsis, and never inside a character of more than one unit', () => {
    expect(titleOf("MATCH (n:`Widget`) WHERE n.name = 'a' RETURN n")).toBe(
      'MATCH (n:`Widget`) WHERE n.…',
    );
    expect(Array.from(titleOf('😀'.repeat(40)))).toHaveLength(28);
  });

  it('is empty for text with nothing but space and comments, and does not read all of a long text', () => {
    expect(titleOf('')).toBe('');
    expect(titleOf(' \n // nothing\n')).toBe('');
    expect(titleOf(`${' '.repeat(100_000)}RETURN 1`)).toBe('');
  });

  it('is data: nothing in it is read as markup or as a name of the page', () => {
    expect(titleOf("RETURN '<b>x</b>'")).toBe("RETURN '<b>x</b>'");
  });
});
