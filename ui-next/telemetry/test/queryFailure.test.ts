import { test } from 'vitest';
import assert from 'node:assert/strict';
import { queryCategory, recordQueryFailure } from '../queryFailure';
import { ATTR, METRIC } from '../registry';
import { RecordingRecorder } from './fakes';

test('a failed query is counted by error class and key category, never by its key or message', () => {
  const r = new RecordingRecorder();
  recordQueryFailure(r, { code: 'NOT_FOUND', message: 'widget secret-name not found' }, ['resource', 'core::v1::Widget', 'secret-name']);
  assert.deepEqual(r.counts, [{ name: METRIC.QUERY_FAILURE, value: 1, attrs: { [ATTR.ERROR_TYPE]: 'not_found', [ATTR.QUERY_CATEGORY]: 'resource' } }]);
  assert.ok(!JSON.stringify(r.counts).includes('secret-name'));
});

test('categories come from the first two segments; anything else is other', () => {
  assert.equal(queryCategory(['acme', 'logs', 'x']), 'logs');
  assert.equal(queryCategory(['plugins']), 'plugin');
  assert.equal(queryCategory(['settings', 'values']), 'settings');
  assert.equal(queryCategory([{ a: 1 }, 'connections']), 'connection');
  assert.equal(queryCategory(['something', 'else', 'resource']), 'other');
  assert.equal(queryCategory(undefined), 'other');
  assert.equal(queryCategory([]), 'other');
});

test('a plugin id that spells a prefix does not override the prefix of a plugin-scoped key', () => {
  assert.equal(queryCategory(['acme', 'connection', 'profiles']), 'connection');
  assert.equal(queryCategory(['logs', 'connection', 'profiles']), 'connection');
  assert.equal(queryCategory(['exec', 'resource-v2', 'enumerate']), 'resource');
  assert.equal(queryCategory(['settings', 'plugin', 'acme']), 'settings', 'a host key keeps its prefix');
  assert.equal(queryCategory(['settings', 'host', '']), 'settings');
  assert.equal(queryCategory(['metric', 'providers']), 'metric');
});

test('native exec queries (useNativeExec) are exec', () => {
  assert.equal(queryCategory(['executions', 'acme', 'widgets', 'actions']), 'exec');
  assert.equal(queryCategory(['executions', 'logs', 'widgets', 'actions']), 'logs', 'plugin-scoped precedence unchanged');
});

test('a classifier that throws never turns the failure into a second one', () => {
  const r = new RecordingRecorder();
  assert.doesNotThrow(() => {
    recordQueryFailure(r, new Error('x'), ['k'], () => {
      throw new Error('classifier');
    });
  });
  assert.equal(r.counts.length, 0);
});
