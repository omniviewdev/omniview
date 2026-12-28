import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readUsage, tokenize, type Segment } from '../src/usage.ts';

const parts = new Set([
  'DataTable',
  'DataView',
  'ListRows',
  'KeyValue',
  'Field',
  'Select',
  'RichSelect',
  'Link',
  'Button',
  'Text',
  'Count',
]);

/** A text as the page draws it: `[Part]` is a link, `{code}` a code span. */
const drawn = (text: string, self: string) =>
  tokenize(text, parts, self)
    .map((segment: Segment) =>
      segment.kind === 'part'
        ? `[${segment.text}]`
        : segment.kind === 'code'
          ? `{${segment.text}}`
          : segment.text,
    )
    .join('');

test('a sentence that sends the reader to another part leaves its bullet and becomes a related part, with its reason', () => {
  const { bullets, related } = readUsage(
    [
      'Own sort and selection in the caller. Use DataView when the table needs collection states and a footer.',
      'Use ListRows for short summaries that do not need sortable columns.',
    ],
    parts,
    'DataTable',
  );
  assert.deepEqual(bullets, ['Own sort and selection in the caller.']);
  assert.deepEqual(related, [
    { part: 'DataView', note: 'when the table needs collection states and a footer' },
    { part: 'ListRows', note: 'for short summaries that do not need sortable columns' },
  ]);
});

test('one sentence that names two parts is two related parts, each with its own reason', () => {
  const { related } = readUsage(
    [
      'Use DataTable for comparable records that need sorting, or KeyValue for labeled facts about one record.',
    ],
    parts,
    'ListRows',
  );
  assert.deepEqual(related, [
    { part: 'DataTable', note: 'for comparable records that need sorting' },
    { part: 'KeyValue', note: 'for labeled facts about one record' },
  ]);
});

test('advice that only names a part, or is about the part itself, stays where it is', () => {
  const { bullets, related } = readUsage(
    [
      'Use Field or a standalone label so that the input has a name.',
      'Use Link for destinations and Button for commands.',
      'Use stable keys. Use DataView directly when the view owns the controls.',
    ],
    parts,
    'Link',
  );
  assert.deepEqual(bullets, [
    'Use Field or a standalone label so that the input has a name.',
    'Use Link for destinations and Button for commands.',
    'Use stable keys.',
  ]);
  // The ones the bullets that stay name follow: Field is named as a requirement, Button as a companion.
  assert.deepEqual(
    related.map(({ part }) => part),
    ['DataView', 'Field', 'Button'],
  );
});

test('a name is a link where it is a name: a part is never linked to itself, and a common word at the start of a sentence is a word', () => {
  assert.equal(
    drawn('Count the rows. Pass a Count to the footer.', 'Select'),
    'Count the rows. Pass a [Count] to the footer.',
  );
  assert.equal(
    drawn('Use DataTable for rows, and Select for one.', 'Select'),
    'Use [DataTable] for rows, and Select for one.',
  );
  assert.equal(drawn('Text clips. Wrap it in Text.', 'Link'), 'Text clips. Wrap it in [Text].');
  assert.equal(
    drawn('Pair it with a ListRows or a `DataView`.', 'Button'),
    'Pair it with a [ListRows] or a [DataView].',
  );
});

test('props, attributes and identifiers are code, and words that only look like them are not', () => {
  assert.equal(
    drawn(
      'Set fit="id" and lines={2}; pair onRowActivate with aria-expanded on a WebKit view of LogFeed.',
      'DataTable',
    ),
    'Set {fit="id"} and {lines={2}}; pair {onRowActivate} with {aria-expanded} on a WebKit view of {LogFeed}.',
  );
  assert.equal(
    drawn('A `<Stack>` is not a part name.', 'Button'),
    'A {<Stack>} is not a part name.',
  );
});

test('no sentence of the shipped advice is lost: what leaves a bullet is what the related parts say', () => {
  const advice = [
    'Keep the label short. Use RichSelect when each option has a mark; Select’s options are text.',
  ];
  const { bullets, related } = readUsage(advice, parts, 'Select');
  assert.equal(bullets.join(' '), 'Keep the label short.');
  assert.deepEqual(related, [
    { part: 'RichSelect', note: 'when each option has a mark; Select’s options are text' },
  ]);
});
