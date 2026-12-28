import assert from 'node:assert/strict';
import test from 'node:test';
import { compareAttention } from './overview.mjs';
import { compareProblems, FIXTURE_PROBLEMS } from './problems.mjs';

// What the Problems tool and the Overview's Needs attention must say, against a list written here (problems.mjs), never against each other: on a new cluster nothing, and after the fixture its four faults, each once.
// Nothing here needs a cluster or a browser: the readings are what the two printed in a real run on kind with docs/ui-next/slices/1a-pods-list/fixture.yaml.

const row = (label, sentence, target) => ({ condition: `${label} ${sentence}`, target });
const ROWS = [
  row(
    "A container's image cannot be pulled",
    'The image registry.invalid/does-not-exist:1 of container app cannot be pulled (ImagePullBackOff).',
    'bad-image',
  ),
  row('A container keeps stopping', 'Container app keeps stopping.', 'crashloop'),
  row(
    'No node can take the Pod',
    'No node can take the Pod: 0/1 nodes are available: 1 Insufficient cpu.',
    'unschedulable',
  ),
  row('A Job failed', 'It gave up (BackoffLimitExceeded).', 'broken-migration'),
];
const read = (over = {}) => ({
  rows: ROWS,
  count: '4 problems',
  said: null,
  unsure: null,
  notes: null,
  ...over,
});
const empty = (over = {}) => ({
  rows: [],
  count: null,
  said: 'No problems found',
  unsure: null,
  notes: null,
  ...over,
});

const attention = (rows, count = rows.length) => ({
  count,
  rows: rows.map(([title, detail]) => ({ title, detail })),
});
const NEEDS = [
  ["A container's image cannot be pulled", 'bad-image · checkout'],
  ['A container keeps stopping', 'crashloop · checkout'],
  ['No node can take the Pod', 'unschedulable · checkout'],
  ['A Job failed', 'broken-migration · batch'],
];

test('the four faults of the fixture, each once, are what both say', () => {
  assert.deepEqual(compareProblems(read(), FIXTURE_PROBLEMS), []);
  assert.deepEqual(compareAttention(attention(NEEDS), FIXTURE_PROBLEMS), []);
});

test('control one row too many: the claim that waits for its first Pod, or the Pod of the failed Job, is reported', () => {
  const claim = row(
    'A claim gets no volume',
    'No volume has been made for the claim.',
    'waits-for-a-pod',
  );
  assert.match(
    compareProblems(read({ rows: [...ROWS, claim], count: '5 problems' }), FIXTURE_PROBLEMS).join(
      '\n',
    ),
    /^problems: a row too many: A claim gets no volume .* \(waits-for-a-pod\)$/m,
  );
  assert.match(
    compareAttention(
      attention([...NEEDS, ['A claim gets no volume', 'waits-for-a-pod · batch']]),
      FIXTURE_PROBLEMS,
    ).join('\n'),
    /^attention: a row too many: A claim gets no volume \(waits-for-a-pod · batch\)$/m,
  );
});

test("control one row missing is reported, and so is an image that is not the fixture's", () => {
  assert.match(
    compareProblems(read({ rows: ROWS.slice(1), count: '3 problems' }), FIXTURE_PROBLEMS).join(
      '\n',
    ),
    /^problems: missing: "A container's image cannot be pulled" of bad-image$/m,
  );
  const other = [
    row(
      "A container's image cannot be pulled",
      'The image nginx:nope of container app cannot be pulled (ErrImagePull).',
      'bad-image',
    ),
    ...ROWS.slice(1),
  ];
  assert.match(
    compareProblems(read({ rows: other }), FIXTURE_PROBLEMS).join('\n'),
    /^problems: "A container's image cannot be pulled" of bad-image does not say registry\.invalid\/does-not-exist:1$/m,
  );
  assert.match(
    compareAttention(attention(NEEDS.slice(1)), FIXTURE_PROBLEMS).join('\n'),
    /^attention: missing: "A container's image cannot be pulled" of bad-image · checkout$/m,
  );
});

test('control a row counted twice is reported: listed twice, or one row that counts for two', () => {
  assert.match(
    compareProblems(read({ rows: [...ROWS, ROWS[1]], count: '5 problems' }), FIXTURE_PROBLEMS).join(
      '\n',
    ),
    /^problems: listed 2 times: "A container keeps stopping" of crashloop$/m,
  );
  assert.deepEqual(compareProblems(read({ count: '5 problems' }), FIXTURE_PROBLEMS), [
    'problems: the footer says "5 problems", wanted "4 problems"',
  ]);
  assert.match(
    compareAttention(attention([...NEEDS, NEEDS[1]], 4), FIXTURE_PROBLEMS).join('\n'),
    /^attention: listed 2 times: "A container keeps stopping" of crashloop · checkout$/m,
  );
  assert.deepEqual(compareAttention(attention(NEEDS, 5), FIXTURE_PROBLEMS), [
    'attention: the section counts 5, wanted 4',
  ]);
});

test('a new cluster: no row, no note, nothing under "Couldn\'t evaluate", and a list that says so', () => {
  assert.deepEqual(compareProblems(empty(), []), []);
  assert.deepEqual(compareAttention(attention([['No findings', '']], null), []), []);
});

test('control an empty list that says "Checking", or nothing at all, is never a cluster with no problem', () => {
  assert.deepEqual(compareProblems(empty({ said: 'Checking kind-x' }), []), [
    'problems: the empty list says "Checking kind-x", wanted "No problems found"',
  ]);
  assert.deepEqual(compareProblems(empty({ said: null }), []), [
    'problems: the empty list says nothing, wanted "No problems found"',
  ]);
  assert.match(
    compareAttention(attention([['Looking for problems', '']], null), []).join('\n'),
    /^attention: a row too many: Looking for problems/m,
  );
  assert.match(
    compareAttention(attention([['Not checked', 'Checks are off']], null), []).join('\n'),
    /^attention: it does not say "No findings"$/m,
  );
});

test('control a problem, a note or a type that could not be judged on a new cluster are each reported', () => {
  assert.match(
    compareProblems(empty({ rows: [ROWS[0]], count: '1 problem', said: null }), []).join('\n'),
    /^problems: a row too many: /m,
  );
  assert.deepEqual(compareProblems(empty({ notes: 'info 3' }), []), [
    'problems: there are notes (info 3), wanted none',
  ]);
  assert.deepEqual(compareProblems(empty({ unsure: "Couldn't evaluate (2)" }), []), [
    "problems: the list could not evaluate something: Couldn't evaluate (2)",
  ]);
});

test('a page that draws no Needs attention fails, whatever is expected', () => {
  assert.deepEqual(compareAttention(null, []), ['attention: the page draws no Needs attention']);
});
