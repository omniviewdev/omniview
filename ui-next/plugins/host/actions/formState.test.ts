import type { Schema, Value } from '@omniviewdev/runtime/ui/v2';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, it } from 'vitest';
import { parseFormState } from './formState';

type Vectors = {
  readonly params: Schema;
  readonly cases: ReadonlyArray<{
    readonly name: string;
    readonly result: Value;
    readonly fields: unknown;
  }>;
};

// The same vectors hold the Go side to the SDK's own parser (backend/pkg/actions/form_state_vectors_test.go).
const { params, cases } = JSON.parse(
  readFileSync(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../backend/pkg/actions/testdata/form_state.json',
    ),
    'utf8',
  ),
) as Vectors;

it.each(cases.map((vector) => [vector.name, vector] as const))(
  'reads form state as the SDK does: %s',
  (_name, { result, fields }) => {
    expect(parseFormState(result, params) ?? null).toEqual(fields);
  },
);
