import type { FormAction } from '@omniviewdev/kit';
import { createContext } from 'react';

/** Signs in to the connection that the page is read in. Given only while its login is refused. */
export const SignInContext = createContext<(() => void) | undefined>(undefined);

/** What a read that failed is offered. Asking again with a login that was refused does nothing, so the sign-in stands in the place of Retry then. */
export function failureAction(signIn: (() => void) | undefined, retry: (() => void) | undefined): { readonly onRetry?: (() => void) | undefined; readonly action?: FormAction | undefined } {
  return signIn === undefined ? { onRetry: retry } : { action: { label: 'Sign in', onSelect: signIn } };
}
