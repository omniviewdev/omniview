import type { DataViewState, FormAction } from '@omniviewdev/kit';
import type { DetailState, ListSourceState } from '@omniviewdev/runtime/ui/pages/v1';
import { createContext, useContext, useEffect, useRef } from 'react';

/** What a person can do about the login of the connection that the page is read in, given only while it needs them. `title`: the login is not done yet, and that is what the page says in the place of what does not come. `hint`: why what the person asked last was not done. */
export type PageSignIn = Pick<FormAction, 'label' | 'onSelect'> & {
  readonly title?: string | undefined;
  readonly hint?: string | undefined;
};

export const SignInContext = createContext<PageSignIn | undefined>(undefined);

/** What a read that failed is offered. Asking again with a login that was refused does nothing, so the sign-in stands in the place of Retry then. */
export function failureAction(
  signIn: PageSignIn | undefined,
  retry: (() => void) | undefined,
): { readonly onRetry?: (() => void) | undefined; readonly action?: FormAction | undefined } {
  return signIn === undefined
    ? { onRetry: retry }
    : { action: { label: signIn.label, onSelect: signIn.onSelect } };
}

/** The state of a list, with what a person can do about the login. Rows that are there stay. */
export function withSignIn(state: DataViewState, signIn: PageSignIn | undefined): DataViewState {
  if (signIn?.title !== undefined && (state.kind === 'loading' || state.kind === 'error')) {
    return {
      kind: 'empty',
      busy: true,
      title: signIn.title,
      hint: signIn.hint,
      action: { label: signIn.label, onSelect: signIn.onSelect },
    };
  }

  return state.kind === 'error' && state.action === undefined
    ? { ...state, ...failureAction(signIn, state.onRetry) }
    : state;
}

/** Whether the connection that the page is read in is up. */
export const ConnectedContext = createContext(false);

/**
 * Reads once more what failed while the login of its connection was not done: the page said that in the place of the failure, and nobody was offered to try again. It waits until the connection is up. The Retry of a source is a
 * person's press and may start the connection, and so a login: only a source that has no `reread`, whose plugin is older than that, has its Retry called here.
 */
export function useReadAfterLogin(
  signIn: PageSignIn | undefined,
  state: ListSourceState | DetailState,
  refresh: () => unknown,
): void {
  const waited = useRef(false);
  const connected = useContext(ConnectedContext);
  const waits = signIn?.title !== undefined;
  const { kind } = state;
  const read = (state.kind === 'failed' ? (state.reread ?? state.retry) : undefined) ?? refresh;
  useEffect(() => {
    if (waits) {
      waited.current = true;
    } else if (waited.current && connected && kind !== 'loading') {
      waited.current = false;
      if (kind === 'failed') {
        read();
      }
    }
  }, [waits, connected, kind, read]);
}
