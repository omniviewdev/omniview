import { describe, expect, it } from 'vitest';
import type { Form, TestResult } from './types';
import { verdictOf } from './words';

const FORM: Form = {
  fields: [
    { name: 'address', display: 'Address', help: '', type: 'url', required: true, choices: [] },
    {
      name: 'source',
      display: 'Data\u202e source',
      help: '',
      type: 'text',
      required: false,
      choices: [],
    },
  ],
  credentialSlots: [],
};

const tested = (
  ok: boolean,
  answered: string,
  signedIn: string,
  hasData: string,
  ...issues: Array<{ field: string; code: string }>
): TestResult => ({
  ok,
  issues,
  checks: [
    { step: 'answered', result: answered },
    { step: 'signedIn', result: signedIn },
    { step: 'hasData', result: hasData },
  ],
});

/** A failed test whose answered step says why. */
const because = (reason: string): TestResult => ({
  ok: false,
  issues: [{ field: '', code: 'unreachable' }],
  checks: [{ step: 'answered', result: 'failed', reason }],
});

describe('what a test found, in words', () => {
  it.each([
    [
      'certificateUntrusted',
      'The server answered with a certificate that this computer does not trust.',
    ],
    [
      'certificateWrongName',
      'The server answered with a certificate for another name than the address.',
    ],
    [
      'certificateExpired',
      'The server answered with a certificate that has expired or is not yet valid.',
    ],
    ['tooSlow', 'The server took too long to answer.'],
    ['serverError', 'The server answered with an error.'],
    [
      'unexpectedAnswer',
      'Something else answered at this address, such as a proxy or its sign-in page.',
    ],
    ['notOffered', 'The server does not offer what Omniview asks for. It may be an older version.'],
    ['noPermission', 'It may not be read: a permission is missing.'],
    [
      'addressNotFound',
      'The name in this address cannot be found. Check its spelling, and the network or VPN that it needs.',
    ],
    [
      'connectionRefused',
      'The machine at this address refused the connection. Check the port, and that the server is running.',
    ],
    ['limitReached', 'The server says that a limit is reached. Try again later.'],
  ])('says the reason %s', (reason, words) => {
    expect(verdictOf(FORM, because(reason))).toBe(words);
  });

  it('says that the sign-in is accepted only where its step passed', () => {
    const lacking = (signedIn: string): TestResult => ({
      ok: false,
      issues: [{ field: '', code: 'unauthorized' }],
      checks: [
        { step: 'signedIn', result: signedIn },
        { step: 'hasData', result: 'failed', reason: 'noPermission' },
      ],
    });

    expect(verdictOf(FORM, lacking('passed'))).toBe(
      'The sign-in is accepted, but it may not read the data. It lacks a permission.',
    );
    expect(verdictOf(FORM, lacking('skipped'))).toBe(
      'It may not be read: a permission is missing.',
    );
  });

  it('leaves a sign-in that is wanted to its step', () => {
    expect(verdictOf(FORM, because('signInWanted'))).toBeUndefined();
  });

  it('says nothing of the reason of a step that passed', () => {
    const passed: TestResult = {
      ok: true,
      issues: [],
      checks: [{ step: 'answered', result: 'passed', reason: 'certificateExpired' }],
    };

    expect(verdictOf(FORM, passed)).toBeUndefined();
  });

  it.each(['aReasonOfLater', 'toString', ''])(
    'says of the reason "%s" what the steps say',
    (reason) => {
      expect(verdictOf(FORM, because(reason))).toBe('Nothing answered at this address.');
    },
  );

  it.each([
    [
      'nothing there',
      tested(false, 'failed', 'skipped', 'skipped', { field: '', code: 'unreachable' }),
      'Nothing answered at this address.',
    ],
    [
      'data that was not checked',
      tested(true, 'passed', 'passed', 'skipped'),
      'The address answered. Reading its data was not checked.',
    ],
    [
      'a refused sign-in',
      tested(false, 'passed', 'failed', 'skipped', { field: '', code: 'unauthorized' }),
      'The server refused the sign-in.',
    ],
    [
      'a name the server does not have',
      tested(false, 'passed', 'passed', 'failed', { field: 'source', code: 'failed' }),
      'The server has nothing under this \u201cData source\u201d.',
    ],
    [
      'a source with nothing yet',
      tested(true, 'passed', 'passed', 'failed'),
      'The test passed. There is no data to read yet.',
    ],
  ])('%s', (_, result, words) => {
    expect(verdictOf(FORM, result)).toBe(words);
  });

  it.each([
    ['a test that passed', tested(true, 'passed', 'passed', 'passed')],
    [
      'a failure that the steps do not place',
      tested(false, 'passed', 'skipped', 'skipped', { field: '', code: 'unauthorized' }),
    ],
    ['a plugin that says no steps', { ok: false, issues: [{ field: '', code: 'failed' }] }],
    [
      'a field that is only missing',
      tested(false, 'passed', 'passed', 'failed', { field: 'source', code: 'required' }),
    ],
    [
      'an address that failed with no reason',
      tested(false, 'passed', 'skipped', 'failed', { field: 'address', code: 'failed' }),
    ],
  ])('says nothing more of %s', (_, result) => {
    expect(verdictOf(FORM, result)).toBeUndefined();
  });
});
