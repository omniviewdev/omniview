import { expect, it } from 'vitest';

import { readEditorMetadata } from './sourceMetadata';

it('keeps the editing identity and exact double kind with field ownership present', () => {
  const metadata = readEditorMetadata(`apiVersion: tests/v1
kind: TestRecord
metadata:
  managedFields:
    - manager: owner
      operation: Apply
      fieldsType: FieldsV1
      fieldsV1:
        f:spec:
          f:amount: {}
spec:
  amount: 100000000000000000000.0
  ordinal: 18446744073709551615
`);
  expect(metadata).toMatchObject({ kind: 'TestRecord', apiVersion: 'tests/v1' });
  expect(metadata.ownership).toMatchObject({ kind: 'map', value: {
    spec: { kind: 'map', value: {
      amount: { kind: 'double', value: 1e20 },
      ordinal: { kind: 'uint64', value: '18446744073709551615' },
    } },
  } });
});

it('does not withhold the editing identity when ownership input cannot be consumed', () => {
  const metadata = readEditorMetadata(`apiVersion: tests/v1
kind: TestRecord
metadata:
  managedFields:
    - manager: owner
      fieldsV1: *unavailable
`);
  expect(metadata).toEqual({ kind: 'TestRecord', apiVersion: 'tests/v1', ownership: undefined });
});
