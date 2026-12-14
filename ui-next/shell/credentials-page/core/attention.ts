import { failureNeedsPerson } from './leases';
import { offersReset } from './reset';
import { revocationFailedForGood, type RevocationFacts } from './revocations';
import type { CredentialFacts, StoreStatus } from './types';

// What needs a person, counted for the rail's entry of the page: the things only a person can end, and nothing that is work under way. A credential counts when the host cannot serve it and a person must act (a record it cannot read, one that is damaged,
// a credential the service rejected, an issued one the host stopped asking the issuer for, a failure of the issuer that needs a sign-in, an access or a new credential), a connection counts when the host refused it for a server that binding its credential again
// approves, a lease counts when the host gave up revoking it (the issuer may still hold it live), and a store counts once when only a reset ends its state. What clears by itself does not: a lease being made or renewed, an issuer that cannot be reached now, a read
// that failed and is tried again, a lease that ended and is made again at the next use, a revocation still owed. Pure: a function of what the host said, with each record counted once.

/** Whether a credential is something that needs a person. */
export function credentialNeedsPerson(credential: CredentialFacts): boolean {
  if (credential.status === 'unreadable' || credential.status === 'damaged') {
    return true;
  }

  const lease = credential.kind === 'issued' ? credential.issued?.lease : undefined;
  if (lease !== undefined) {
    return lease.state === 'needs-attention' || failureNeedsPerson(lease.failure);
  }

  return credential.status === 'needs-attention';
}

export type Attention = {
  /** The host's credentials, each record once (`ListCredentials` lists the host's, whichever plugin shows it). */
  readonly credentials: readonly CredentialFacts[];
  readonly revocations: readonly RevocationFacts[];
  readonly status: StoreStatus | undefined;
  /** The connections the host refused for a server that was not the one approved: binding the credential again approves them. */
  readonly approvals: number;
};

/** How many things need a person. A record is counted once, by its id, however many lists hold it. */
export function needingPerson({ credentials, revocations, status, approvals }: Attention): number {
  const seen = new Set<string>();
  let count = 0;
  for (const credential of credentials) {
    if (!seen.has(credential.id)) {
      seen.add(credential.id);
      count += credentialNeedsPerson(credential) ? 1 : 0;
    }
  }

  return count + revocations.filter(revocationFailedForGood).length + approvals + (offersReset(status) ? 1 : 0);
}

/** What the rail's entry says of the count, in words: read after the entry's own name and shown in its tip. */
export const needingWords = (count: number): string => `${String(count)} ${count === 1 ? 'needs' : 'need'} your action`;
