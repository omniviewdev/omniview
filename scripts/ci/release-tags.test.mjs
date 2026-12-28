// What a tag of release.yaml publishes: a tag with `-` is a pre-release, and publishes no npm `latest`. No installed
// dependency is needed: the workflow is read as text, and each job's condition is answered for the tag shapes.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const workflow = readFileSync(
  new URL('../../.github/workflows/release.yaml', import.meta.url),
  'utf8',
);

/** The jobs of the workflow, by name, each as its own text. */
const jobs = new Map(
  workflow
    .slice(workflow.indexOf('\njobs:\n'))
    .split(/\n(?= {2}[\w-]+:\n)/)
    .slice(1)
    .map((body) => [body.match(/^ {2}([\w-]+):/)[1], body]),
);

/** The job's own `if:`, without its `${{ }}`. */
const conditionOf = (name) =>
  jobs
    .get(name)
    .match(/^ {4}if: (.*)$/m)?.[1]
    .replace(/^\$\{\{ (.*) \}\}$/, '$1');

/** Whether the job runs for the tag, where nothing before it failed. A job with no condition runs. */
function runs(name, tag) {
  const condition = conditionOf(name) ?? 'true';
  const script = condition
    .replaceAll("!contains(github.ref_name, '-')", String(!tag.includes('-')))
    .replaceAll("github.event_name == 'push'", 'true')
    .replaceAll('!failure()', 'true')
    .replaceAll('!cancelled()', 'true');
  assert.match(
    script,
    /^(true|false|&&| )+$/,
    `${name} has a condition this test cannot answer: ${condition}`,
  );
  return script.split('&&').every((part) => part.trim() === 'true');
}

/** A job is skipped when one it needs was, unless its condition asks about failure and cancellation itself. */
function reaches(name, tag) {
  const needs =
    jobs
      .get(name)
      .match(/^ {4}needs: \[?([^\]\n]*)\]?$/m)?.[1]
      .split(',')
      .map((need) => need.trim()) ?? [];
  const asks = /!failure\(\)|always\(\)/.test(conditionOf(name) ?? '');
  return runs(name, tag) && (asks || needs.every((need) => reaches(need, tag)));
}

const latest = [...jobs]
  .filter(([, body]) => /^ {6}dist-tag: latest$/m.test(body))
  .map(([name]) => name);

test('a release tag publishes npm latest, and a tag with - does not', () => {
  assert.deepEqual(latest, ['publish-npm']);
  assert.ok(reaches('publish-npm', 'v0.37.0'));
  for (const tag of ['v0.37.0-rc.1', 'v0.37.0-beta', 'v1.0.0-feature-ui-next.1']) {
    assert.ok(!reaches('publish-npm', tag), `${tag} publishes no npm latest`);
  }
});

// The release action only warns when the file is missing, so a renamed file or path would publish without the notes.
test('the workflow finds the notes of v0.37.0', () => {
  const path = jobs
    .get('publish')
    .match(/^ {10}body_path: (.*)$/m)[1]
    .replace('${{ github.ref_name }}', 'v0.37.0');
  assert.match(
    readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8'),
    /^## Upgrading from /m,
  );
});

test('a pre-release tag still makes its GitHub release', () => {
  for (const tag of ['v0.37.0', 'v0.37.0-rc.1']) {
    assert.ok(reaches('publish', tag), `${tag} makes a GitHub release`);
  }
});
