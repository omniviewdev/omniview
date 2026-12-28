import { Status, type PageHeaderState } from '@omniviewdev/kit';
import { createContext, useContext } from 'react';
import type { Face } from './core/types';

// A reconnect can leave the last known lease words on screen until the user refreshes the snapshot.
export const CredentialMotion = createContext<'auto' | 'still'>('still');

export function CredentialState({ face }: { readonly face: Face }) {
  const motion = useContext(CredentialMotion);
  return (
    <Status role={face.role} motion={motion}>
      {face.word}
    </Status>
  );
}

export function useCredentialHeader(face: Face | undefined): PageHeaderState | undefined {
  const motion = useContext(CredentialMotion);
  if (!face) {
    return undefined;
  }

  return face.role === 'progress'
    ? { role: 'progress', label: face.word, motion }
    : { role: face.role, label: face.word };
}
