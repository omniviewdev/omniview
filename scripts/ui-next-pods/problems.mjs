// What a cluster of the Pods check holds wrong, and what the Problems tool says of it (C6, PR 10). The list is written here from the fixture and never read from a page: the Problems tool and the Overview's Needs attention (overview.mjs,
// `compareAttention`) are each held to it, never to each other. Pure functions only but for `readProblemsDom`, which runs in the page, so `problems.test.mjs` proves each failure mode without a cluster.

/**
 * The faults of docs/ui-next/slices/1a-pods-list/fixture.yaml that the plugin's checks say, each one row: the title of the check, the object, and what the sentence has to say. The Pod of the failed Job is the Job's to say, and the claim
 * that waits for its first Pod is no fault.
 */
export const FIXTURE_PROBLEMS = Object.freeze([
  Object.freeze({
    title: "A container's image cannot be pulled",
    name: 'bad-image',
    namespace: 'checkout',
    says: 'registry.invalid/does-not-exist:1',
  }),
  Object.freeze({ title: 'A container keeps stopping', name: 'crashloop', namespace: 'checkout' }),
  Object.freeze({
    title: 'No node can take the Pod',
    name: 'unschedulable',
    namespace: 'checkout',
  }),
  Object.freeze({ title: 'A Job failed', name: 'broken-migration', namespace: 'batch' }),
]);

/** What a list with nothing in it says once everything is looked at; while it is not, it says `Checking <connection>`. */
const NO_PROBLEMS = 'No problems found';

/** How long after its Pods are made the last of them can still begin to be listed: the longest wait of the checks that fire on the fixture (five minutes, unschedulable), and one minute of their clock. */
export const LONGEST_WAIT_MS = 6 * 60_000;

/**
 * The reading of the Problems tool: `rows` as `{ condition, target }` (the text of those two columns), `count` the footer's, `said` the words of a list with no row, `unsure` the summary of "Couldn't evaluate" and `notes` the chip of the
 * notes, each null where the tool draws none. Runs in the page: it names nothing outside itself. Null while the tool is not drawn.
 */
export function readProblemsDom() {
  const body = document.querySelector('[data-shell-part=problemsBody]');
  if (body === null) {
    return null;
  }

  const norm = (element) =>
    element === null || element === undefined
      ? null
      : element.innerText.replace(/\s+/g, ' ').trim();
  const table = body.querySelector('table');
  const columns = [...(table?.querySelectorAll('thead th') ?? [])].map(norm);
  const listed = [...(table?.querySelectorAll('tbody tr[data-ov-index]') ?? [])].map((row) => {
    const cells = [...row.querySelectorAll('td')];
    const cell = (column) => cells[columns.indexOf(column)];
    // The cell's two texts, the check's title and the sentence, stand in elements with no space between them.
    const texts = [];
    const walker = document.createTreeWalker(cell('Condition'), NodeFilter.SHOW_TEXT);
    while (walker.nextNode() !== null) {
      texts.push(walker.currentNode.textContent);
    }

    return {
      condition: texts.join(' ').replace(/\s+/g, ' ').trim(),
      target: norm(cell('Target')) ?? '',
      line: cell('Target')?.childElementCount === 0,
    };
  });
  // What resolved is listed under the open ones, in the same table, behind a row that fills the first column alone.
  const head = listed.findIndex((row) => row.line);
  const rows = (head === -1 ? listed : listed.slice(0, head)).map(({ condition, target }) => ({
    condition,
    target,
  }));
  const search = body.querySelector('[data-shell-part=problemsSearch]');
  const chips = [...(search?.querySelectorAll('button[aria-pressed]') ?? [])].map(norm);
  return {
    rows,
    count: norm(body.querySelector('[data-ov-part=footer] [data-ov-cluster=lead]')),
    said:
      rows.length > 0
        ? null
        : norm(body.querySelector('[data-ov-part=title]') ?? body.querySelector('p[role=status]')),
    unsure: norm(body.querySelector('details > summary')),
    notes: chips.find((chip) => chip.startsWith('info ')) ?? null,
  };
}

/** The reading against the faults the cluster holds, as readable lines; empty when the list says them, each once, and nothing else. */
export function compareProblems(read, expected) {
  const problems = [];
  const left = [...read.rows];
  for (const { title, name, says } of expected) {
    const found = left.filter((row) => row.target === name && row.condition.startsWith(title));
    for (const row of found) {
      left.splice(left.indexOf(row), 1);
    }

    if (found.length === 0) {
      problems.push(`problems: missing: ${JSON.stringify(title)} of ${name}`);
    } else if (found.length > 1) {
      problems.push(
        `problems: listed ${String(found.length)} times: ${JSON.stringify(title)} of ${name}`,
      );
    } else if (says !== undefined && !found[0].condition.includes(says)) {
      problems.push(`problems: ${JSON.stringify(title)} of ${name} does not say ${says}`);
    }
  }

  problems.push(...left.map((row) => `problems: a row too many: ${row.condition} (${row.target})`));
  // A row that stands for several is one row and counts for each: the footer says so.
  const count = `${String(expected.length)} ${expected.length === 1 ? 'problem' : 'problems'}`;
  if (problems.length === 0 && expected.length > 0 && read.count !== count) {
    problems.push(
      `problems: the footer says ${JSON.stringify(read.count)}, wanted ${JSON.stringify(count)}`,
    );
  }

  if (read.notes !== null) {
    problems.push(`problems: there are notes (${read.notes}), wanted none`);
  }

  if (read.unsure !== null) {
    problems.push(`problems: the list could not evaluate something: ${read.unsure}`);
  }

  if (
    expected.length === 0 &&
    read.rows.length === 0 &&
    read.unsure === null &&
    read.said !== NO_PROBLEMS
  ) {
    problems.push(
      `problems: the empty list says ${read.said === null ? 'nothing' : JSON.stringify(read.said)}, wanted ${JSON.stringify(NO_PROBLEMS)}`,
    );
  }

  return problems;
}
