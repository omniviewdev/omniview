import type { StoreStatus } from './types';

// When the page offers to reset the credential store, and how a reset ended. The reset erases every stored credential and binding of every plugin on this installation, so it is offered for exactly the states that nothing else ends: the ones the
// host says only a person ends (`recovery: user`), which include a build with no keychain, where the host's own sentences offer it too. Never for a state that clears by itself (a locked keychain, a file system that failed), and never for a store
// that can be used. Pure: a function of what the host said.

/** How a reset the person confirmed ended, until the page reads again for a person. */
export type ResetOutcome = 'done' | 'failed';

/** Whether the status is one that only a reset ends. */
export const offersReset = (status: StoreStatus | undefined): boolean =>
  status !== undefined && !status.usable && status.recovery === 'user';

/**
 * Whether a person may reset now: the status is one that only a reset ends, or the reset they confirmed failed. A reset that failed may have erased the store's files and left the rest undone, so that the status says the store is usable and the reset is
 * still owed; the host says it is made again, which finishes it. The failure is the page's only sign of that (the status cannot say it), and it lasts until a person reads again or a reset ends.
 */
export const canReset = (
  status: StoreStatus | undefined,
  outcome: ResetOutcome | undefined,
): boolean => outcome === 'failed' || offersReset(status);
