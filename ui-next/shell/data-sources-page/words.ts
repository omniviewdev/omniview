import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import { BOUNDS, plain } from '../credentials-page/core/text';
import type { Form, TestResult } from './types';

/** What the host said of a call that failed, in its own words. */
export const sentenceOf = (error: unknown): string => parseAppError(error).detail || 'Omniview did not answer.';

/**
 * What the steps of a test say of it beyond its issue, in the host's words, and `undefined` where they say no more. No plugin sends a sentence: the step
 * that failed and the field of the issue place the failure. A server that did not answer, refused the sign-in, lets nobody read, is another than was
 * expected (a proxy's page), or is too old for what is asked each reads differently.
 */
export function verdictOf(form: Form, result: TestResult): string | undefined {
  const state = (step: string): string | undefined => result.checks?.find((check) => check.step === step)?.result;
  if (result.ok) {
    return state('hasData') === 'failed' ? 'The test passed. There is no data to read yet.' : undefined;
  }

  if (state('answered') === 'failed') {
    return 'Nothing answered at this address.';
  }

  if (state('signedIn') === 'failed') {
    return 'The server refused the sign-in.';
  }

  const issue = result.issues[0];
  if (state('hasData') !== 'failed' || issue === undefined) {
    return undefined;
  }

  const accepted = state('signedIn') === 'passed';
  if (issue.code === 'unauthorized') {
    return accepted ? 'The sign-in is accepted, but it may not read the data. It lacks a permission.' : undefined;
  }

  const field = form.fields.find((each) => each.name === issue.field);
  // A setting that is only missing says so at its field.
  if (field === undefined || issue.code === 'required') {
    return undefined;
  }

  if (field.type === 'url') {
    return accepted
      ? 'The server does not offer what Omniview asks for. It may be an older version.'
      : 'Something else answered at this address, such as a proxy or its sign-in page.';
  }

  return `The server has nothing under this \u201c${plain(field.display, BOUNDS.label)}\u201d.`;
}
