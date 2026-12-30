import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { tellBody } from '@omniviewdev/runtime/ui/testing';
import type { ActionCondition, ResourceRecord, Value } from '@omniviewdev/runtime/ui/v2';
import { actionDisabledReason } from './availability';

// The host judges the same table in Go (backend/pkg/leftopen), so that the two evaluators cannot drift.
type Row = {
  name: string;
  representation: string;
  when: ActionCondition[];
  record: {
    representation: string;
    body: Value;
    coverage: ResourceRecord['coverage'] & { projectedFrom?: string };
  };
  verdict: 'offered' | 'notOffered' | 'unknown';
};

const path = resolve(__dirname, '../../../../backend/pkg/leftopen/testdata/conditions.json');
const table = JSON.parse(readFileSync(path, 'utf8')) as Row[];
const reference = {
  address: { provider: 'example', authority: 'one', type: 'widget', scope: [], id: 'one' },
};

describe('the table of conditions shared with the host', () => {
  it.each(table)('$name', ({ representation, when, record, verdict }) => {
    const { projectedFrom, ...coverage } = record.coverage;
    const held: ResourceRecord = {
      reference,
      representation: { id: record.representation, revision: '1' },
      ...tellBody(record.body),
      coverage: { ...coverage, ...(projectedFrom === undefined ? {} : { projectedFrom }) },
    };
    const reason = actionDisabledReason(
      { representation, when, reason: 'no' },
      { pluginID: 'example', route: { connection: 'one' }, reference, record: held },
    );
    const got =
      reason === undefined ? 'offered' : reason === 'example says: “no”' ? 'notOffered' : 'unknown';
    expect(got).toBe(verdict);
  });
});
