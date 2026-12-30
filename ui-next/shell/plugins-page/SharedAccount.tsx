import { Button, Text } from '@omniviewdev/kit';
import { useMutation } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import type { SharedRegistry } from '../registryDirectory';
import type { SharedSource } from './sharedRegistry';
import styles from './SharedAccount.module.css';
import { Question } from '../Question';

const FAILED = 'Could not start the sign-in. Try again.';

/** The sign-in to shared plugins, for the lane below the list and the places that ask for it. */
export function useSharedSignIn(source: SharedSource | undefined, signedInAs: string) {
  // The code that is looked at: a later sign-in, which another window may start, has another.
  const [open, setOpen] = useState('');
  const start = useMutation({
    mutationFn: async () => source?.start(),
    onSuccess: (begun) => {
      setOpen(begun?.code ?? '');
    },
  });
  // A failure is said until somebody signs in, or out, by another way.
  const { reset } = start;
  useEffect(() => reset, [reset, signedInAs]);
  return {
    open,
    show: setOpen,
    begin: () => {
      start.mutate();
    },
    starting: start.isPending,
    failure:
      start.error === null
        ? undefined
        : start.error instanceof Error && start.error.message !== ''
          ? start.error.message
          : FAILED,
  };
}

export type SharedSignInState = ReturnType<typeof useSharedSignIn>;

/** Who is signed in to the plugins shared with them, or the way in. */
export function SharedAccount({
  state,
  source,
  signIn,
  onOpenLink,
}: {
  readonly state: SharedRegistry;
  readonly source: SharedSource;
  readonly signIn: SharedSignInState;
  readonly onOpenLink: (url: string) => void;
}) {
  const signOut = useMutation({ mutationFn: source.signOut });
  const { signIn: waiting } = state;
  const signedIn = state.registry !== null;
  const message = signIn.failure ?? state.message;
  if (state.unavailable !== '') {
    return (
      <div className={styles.lane} data-pl-part="shared-account">
        <Text tone="muted">{`Invited to a private plugin? ${state.unavailable}`}</Text>
      </div>
    );
  }

  return (
    <div className={styles.lane} data-pl-part="shared-account">
      <div className={styles.words}>
        <span className={styles.name}>
          <Text>{signedIn ? state.username || 'Signed in' : 'Invited to a private plugin?'}</Text>
        </span>
        <div role="status">
          {waiting !== null || message === '' ? null : <Text tone="muted">{message}</Text>}
        </div>
      </div>
      {waiting !== null ? (
        <Button
          size="row"
          onClick={() => {
            signIn.show(waiting.code);
          }}
        >
          Show code
        </Button>
      ) : signedIn ? (
        <Button
          size="row"
          variant="ghost"
          busy={signOut.isPending}
          onClick={() => {
            signOut.mutate();
          }}
        >
          Sign out
        </Button>
      ) : (
        <Button size="row" busy={signIn.starting} onClick={signIn.begin}>
          Sign in
        </Button>
      )}
      {waiting === null || signIn.open !== waiting.code ? null : (
        <Question
          of="account"
          title="Sign in to Omniview"
          icon="external-link"
          message="Check that the browser shows this code, then approve it with the GitHub account that was invited."
          confirmLabel="Open the browser"
          details={
            <>
              <div className={styles.code} data-ov-selectable="" data-pl-part="shared-code">
                {waiting.code}
              </div>
              <Text tone="muted">
                Omniview can then see the plugins shared with you and nothing else in your account.
                The code works for 15 minutes.
              </Text>
            </>
          }
          onConfirm={() => {
            onOpenLink(waiting.url);
          }}
          onCancel={() => {
            signIn.show('');
            void source.cancel();
          }}
        />
      )}
    </div>
  );
}
