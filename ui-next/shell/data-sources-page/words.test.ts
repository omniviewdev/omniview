import { describe, expect, it } from 'vitest';
import type { Form, TestResult } from './types';
import { verdictOf } from './words';

const FORM: Form = {
  fields: [
    { name: 'address', display: 'Address', help: '', type: 'url', required: true, choices: [] },
    { name: 'source', display: 'Data\u202e source', help: '', type: 'text', required: false, choices: [] },
  ],
  credentialSlots: [],
};

const tested = (ok: boolean, answered: string, signedIn: string, hasData: string, ...issues: Array<{ field: string; code: string }>): TestResult => ({
  ok,
  issues,
  checks: [{ step: 'answered', result: answered }, { step: 'signedIn', result: signedIn }, { step: 'hasData', result: hasData }],
});

describe('what a test found, in words', () => {
  it.each([
    ['nothing there', tested(false, 'failed', 'skipped', 'skipped', { field: '', code: 'unreachable' }), 'Nothing answered at this address.'],
    ['a server that is slow', tested(false, 'failed', 'skipped', 'skipped', { field: '', code: 'unreachable' }, { field: 'address', code: 'unreachable' }), 'The server took too long to answer.'],
    ['an unknown issuer', tested(false, 'passed', 'skipped', 'skipped', { field: 'address', code: 'unreachable' }), 'The server answered with a certificate that no authority this computer trusts has signed.'],
    ['a certificate of another name', tested(false, 'passed', 'skipped', 'skipped', { field: 'address', code: 'unreachable' }, { field: 'address', code: 'invalid' }), 'The server answered with a certificate for another name than the address.'],
    ['a certificate out of its time', tested(false, 'passed', 'skipped', 'skipped', { field: 'address', code: 'unreachable' }, { field: '', code: 'invalid' }), 'The server answered with a certificate that has expired or is not yet valid.'],
    ['an error of the server', tested(false, 'passed', 'skipped', 'failed', { field: '', code: 'failed' }), 'The server answered with an error.'],
    ['an error of the server to a test with no sign-in', tested(false, 'passed', 'skipped', 'failed', { field: '', code: 'unreachable' }), 'The server answered with an error.'],
    ['data that was not checked', tested(true, 'passed', 'passed', 'skipped'), 'The address answered. Reading its data was not checked.'],
    ['a server that wants a sign-in', { ok: true, issues: [], checks: [{ step: 'answered', result: 'passed' }, { step: 'signedIn', result: 'skipped' }] }, 'The address answered, and it wants a sign-in. Reading its data was not checked.'],
    ['a refused sign-in', tested(false, 'passed', 'failed', 'skipped', { field: '', code: 'unauthorized' }), 'The server refused the sign-in.'],
    ['a sign-in that may not read', tested(false, 'passed', 'passed', 'failed', { field: '', code: 'unauthorized' }), 'The sign-in is accepted, but it may not read the data. It lacks a permission.'],
    ['a page in front of the server', tested(false, 'passed', 'skipped', 'failed', { field: 'address', code: 'failed' }), 'Something else answered at this address, such as a proxy or its sign-in page.'],
    ['a server that is too old', tested(false, 'passed', 'passed', 'failed', { field: 'address', code: 'failed' }), 'The server does not offer what Omniview asks for. It may be an older version.'],
    ['a name the server does not have', tested(false, 'passed', 'passed', 'failed', { field: 'source', code: 'failed' }), 'The server has nothing under this \u201cData source\u201d.'],
    ['a source with nothing yet', tested(true, 'passed', 'passed', 'failed'), 'The test passed. There is no data to read yet.'],
  ])('%s', (_, result, words) => {
    expect(verdictOf(FORM, result)).toBe(words);
  });

  it.each([
    ['a test that passed', tested(true, 'passed', 'passed', 'passed')],
    ['a failure that the steps do not place', tested(false, 'passed', 'skipped', 'skipped', { field: '', code: 'unauthorized' })],
    ['a plugin that says no steps', { ok: false, issues: [{ field: '', code: 'failed' }] }],
    ['a field that is only missing', tested(false, 'passed', 'passed', 'failed', { field: 'source', code: 'required' })],
  ])('says nothing more of %s', (_, result) => {
    expect(verdictOf(FORM, result)).toBeUndefined();
  });
});
