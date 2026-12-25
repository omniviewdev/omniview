import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import { BOUNDS, plain } from '../credentials-page/core/text';
import type { Form, TestResult } from './types';

/** What the host said of a call that failed, in its own words. */
export const sentenceOf = (error: unknown): string => parseAppError(error).detail || 'Omniview did not answer.';

/**
 * What the steps of a test say of it beyond its issue, in the host's words, and `undefined` where they say no more. No plugin sends a sentence: the steps
 * and the fields and codes of the issues place the failure. A second issue says which it is where the steps and the first do not.
 */
export function verdictOf(form: Form, result: TestResult): string | undefined {
  const state = (step: string): string | undefined => result.checks?.find((check) => check.step === step)?.result;
  const [issue, which] = result.issues;
  const field = form.fields.find((each) => each.name === issue?.field);
  if (result.ok) {
    if (state('hasData') === 'failed') {
      return 'The test passed. There is no data to read yet.';
    }

    if (state('hasData') === 'skipped') {
      return 'The address answered. Reading its data was not checked.';
    }

    // A sign-in that was not sent is skipped, and a server that wanted one says nothing of its data.
    return state('signedIn') === 'skipped' && state('hasData') === undefined ? 'The address answered, and it wants a sign-in. Reading its data was not checked.' : undefined;
  }

  if (state('answered') === 'failed') {
    return which === undefined ? 'Nothing answered at this address.' : 'The server took too long to answer.';
  }

  if (state('signedIn') === 'failed') {
    return 'The server refused the sign-in.';
  }

  if (issue === undefined) {
    return undefined;
  }

  // An address that answered and could not be reached: its certificate was refused.
  if (state('answered') === 'passed' && state('hasData') === 'skipped' && issue.code === 'unreachable' && field?.type === 'url') {
    if (which === undefined) {
      return 'The server answered with a certificate that no authority this computer trusts has signed.';
    }

    return which.field === issue.field
      ? 'The server answered with a certificate for another name than the address.'
      : 'The server answered with a certificate that has expired or is not yet valid.';
  }

  // A setting that is only missing says so at its field.
  if (state('hasData') !== 'failed' || issue.code === 'required') {
    return undefined;
  }

  const accepted = state('signedIn') === 'passed';
  if (issue.code === 'unauthorized') {
    return accepted ? 'The sign-in is accepted, but it may not read the data. It lacks a permission.' : undefined;
  }

  if (issue.field === '') {
    return 'The server answered with an error.';
  }

  if (field === undefined) {
    return undefined;
  }

  if (field.type === 'url') {
    return accepted
      ? 'The server does not offer what Omniview asks for. It may be an older version.'
      : 'Something else answered at this address, such as a proxy or its sign-in page.';
  }

  return `The server has nothing under this \u201c${plain(field.display, BOUNDS.label)}\u201d.`;
}
