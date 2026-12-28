import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import { BOUNDS, plain } from '../credentials-page/core/text';
import { wantsSignIn } from './model';
import type { Form, TestResult } from './types';

/**
 * What the host said of a call that failed, where it is a sentence for a person; its other words ("the signal request is invalid") are for a log, and one
 * plain sentence stands for them.
 */
export function sentenceOf(error: unknown): string {
  const { detail } = parseAppError(error);
  if (!detail) {
    return 'Omniview did not answer.';
  }

  return /^[A-Z].*\.$/s.test(detail)
    ? detail
    : 'Omniview could not do that. Check the settings and try again.';
}

/** The sentence for each reason that a step gives. A reason of a later version of the SDK has none here and says nothing. */
const REASONS = new Map([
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
  ['noPermission', 'The sign-in is accepted, but it may not read the data. It lacks a permission.'],
  [
    'addressNotFound',
    'The name in this address cannot be found. Check its spelling, and the network or VPN that it needs.',
  ],
  [
    'connectionRefused',
    'The machine at this address refused the connection. Check the port, and that the server is running.',
  ],
  ['limitReached', 'The server says that a limit is reached. Try again later.'],
]);

const REFUSED_ADDRESS = 'The plugin does not accept this address.';

/** What is said at each setting that a test's answer names as not accepted, by the setting's name. No plugin sends a sentence: the field of an issue places it. */
export function refusedFields(
  form: Form,
  result: TestResult | undefined,
): ReadonlyMap<string, string> {
  const named = (result?.issues ?? []).flatMap((issue) => {
    const field =
      issue.code === 'invalid' ? form.fields.find((each) => each.name === issue.field) : undefined;
    return field === undefined ? [] : [field];
  });
  const address = named.some((field) => field.type === 'url');
  // Where a switch lets the address through, the switch alone is pointed at.
  const switched = address && named.some((field) => field.type === 'boolean');
  return new Map(
    named
      .filter((field) => !switched || field.type !== 'url')
      .map((field) => [
        field.name,
        field.type === 'url'
          ? REFUSED_ADDRESS
          : field.type === 'boolean' && address
            ? 'Turn this on for this address, or change the address.'
            : 'The plugin does not accept this value.',
      ]),
  );
}

/**
 * What the steps of a test say of it beyond its issue, in the host's words, and `undefined` where they say no more. No plugin sends a sentence: a step's
 * reason, the steps and the field of the issue place the failure.
 */
export function verdictOf(form: Form, result: TestResult, sent = true): string | undefined {
  // The step says it, and nothing that the server refused of a sign-in that it was not sent.
  if (wantsSignIn(result, sent)) {
    return undefined;
  }

  const state = (step: string): string | undefined =>
    result.checks?.find((check) => check.step === step)?.result;
  // The reason of a step that passed explains nothing that failed.
  const because = result.checks?.find(
    (check) => check.result !== 'passed' && REASONS.has(check.reason ?? ''),
  )?.reason;
  if (because !== undefined) {
    // A permission may be lacking with no sign-in at all, as of a file.
    return because === 'noPermission' && state('signedIn') !== 'passed'
      ? 'It may not be read: a permission is missing.'
      : REASONS.get(because);
  }

  if (result.ok) {
    if (state('hasData') === 'failed') {
      return 'The test passed. There is no data to read yet.';
    }

    return state('hasData') === 'skipped'
      ? 'The address answered. Reading its data was not checked.'
      : undefined;
  }

  if (state('answered') === 'failed') {
    return 'Nothing answered at this address.';
  }

  if (state('signedIn') === 'failed') {
    return 'The server refused the sign-in.';
  }

  const [issue] = result.issues;
  const field = form.fields.find((each) => each.name === issue?.field);
  // Nothing was tried: the plugin refused a setting as it is written.
  const refusal = refusedFields(form, result);
  if (state('answered') !== 'passed' && state('answered') !== 'failed' && refusal.size > 0) {
    const address = form.fields.find(
      (each) =>
        each.type === 'url' &&
        result.issues.some((named) => named.field === each.name && named.code === 'invalid'),
    );
    const toggle = form.fields.find((each) => each.type === 'boolean' && refusal.has(each.name));
    if (address === undefined) {
      return 'The plugin does not accept these settings.';
    }

    return toggle === undefined
      ? REFUSED_ADDRESS
      : `The plugin does not accept this address as it is. Change it, or turn on \u201c${plain(toggle.display, BOUNDS.label)}\u201d.`;
  }

  // A value that the server does not have. An address is no such value, and one that is only missing says so at its field.
  if (
    state('hasData') !== 'failed' ||
    field === undefined ||
    field.type === 'url' ||
    issue?.code === 'required'
  ) {
    return undefined;
  }

  return `The server has nothing under this \u201c${plain(field.display, BOUNDS.label)}\u201d.`;
}

/** What sharing tells a source, said where the person's press shares it. `source` is what a person knows it by ([toldOf]): the name of a built-in that serves it says nothing to them. */
export const sharedWords = (source: string, whose: string, until = ''): string =>
  `${source} is told the names, kinds and scopes of what is in ${whose}, and runs the queries of its charts${until}.`;
