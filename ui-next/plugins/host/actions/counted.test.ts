import { expect, it } from 'vitest';
import cases from '../../../../backend/pkg/actions/testdata/counted.json';
import { counted } from './counted';

// The cases are the host's too (`backend/pkg/actions/delete_title_test.go`): both say a count in the same words.
it('counts nine of each name as the table says', () => {
  expect(cases.map(([singular]) => [singular, counted(9, String(singular))])).toEqual(cases);
});
