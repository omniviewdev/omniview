import type { ConnectionActions } from './actions';
import type { Cards } from '../organization/cards';
import type { OrganizationStore } from '../organization/store';
import type { IdentityEdits } from './identityEdits';
import type { SignInsStore } from './signIn';
import type { ConnectionsStore } from './store';

export { createConnectionActions, PAGE_SOURCE } from './actions';
export type { ActionResult, ConnectionActions } from './actions';
export { productionApi } from './api';
export type { ConnectionsApi } from './api';
export { ConnectionQuestion } from './ConnectionQuestion';
export { createSignIns } from './signIn';
export type { SignInsStore } from './signIn';
export { createIdentityEdits } from './identityEdits';
export type { ConnectionLooksApi, IdentityEdits } from './identityEdits';
export { IdentityEditing } from './IdentityEditing';
export { SignInPrompt } from './SignInPrompt';
export { editIdentityItem, pickerOf } from './picker';
export { createConnectionsStore } from './store';
export type { ConnectionsStore } from './store';
export type { ConnectionsState } from './types';
export type {
  ConnectOutcome,
  ConnectionBusy,
  ConnectionState,
  HostConnection,
  StateFace,
} from './types';
export { createConnectionVerbs } from './verbs';
export type { ConnectionVerbs } from './verbs';
export { faceOf, isCredentialRefusal, loginActOf } from './words';

/** What the window has to know and do about the connections of its plugins: the store (what they are and where they stand), the organization (what a person said of them, and which were opened last: the host's) and the actions (what choosing one does). Absent from a window with no connection API (a test of another part). */
export type HostConnections = {
  readonly store: ConnectionsStore;
  /** Absent: the host has none (a test of another part). */
  readonly organization?: OrganizationStore | undefined;
  /** Takes a connection that is not listed off Home, and tells the person, who can undo it. */
  readonly removeFromHome?: ((plugin: string, key: string, name: string) => void) | undefined;
  /** What the person says of each connection, and where it is edited. Absent: nothing can be said. */
  readonly cards?: Cards | undefined;
  readonly actions: ConnectionActions;
  /** The sign-ins the host runs for the connections, which the window's dialog shows (`SignInPrompt`). */
  readonly signIns?: SignInsStore | undefined;
  /** The editor of how a connection looks. Absent: the host keeps no looks. */
  readonly identity?: IdentityEdits | undefined;
};
