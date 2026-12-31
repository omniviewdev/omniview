import { Call } from '@wailsio/runtime';
import type { Cancellable } from '@omniviewdev/runtime/api';
import type { GraphHistoryInstant } from '@omniviewdev/runtime/models';

// The host window's ask for a connection to list the keys of its links again (`GraphQueryService.RefreshLinks`), for the Relationships section's refresh button and nothing else.
//
// Plugin code runs in the main window's realm and imports `@omniviewdev/runtime`, `/api`, `/runtime` and `/models`, so a call exported from any of them is a call every plugin can make. This one starts a list of a connection, which only the person's own window may
// ask, so it is made here, in the host's own tree, and never from the runtime package or any module shared through the loader's shared modules (`ui-next/plugins/loader/shared.ts`). It is not an access check: the Go service admits the caller. The call is made by name, as the
// generated binding makes it, so that no generated class of the hub's model reaches the window.

const SERVICE = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphQueryService';

/** The connection whose keys the window asks to be listed again: the types of it that no source of updates keeps current (the polled ones). */
export type RefreshLinksRequest = {
  readonly pluginID: string;
  readonly route: { readonly connection: string };
  /** The types to list again, of the ones that are polled. Absent: all of them. */
  readonly types?: readonly string[];
  /** An action of a person changed something of these types: the types that point at them are listed too. */
  readonly written?: boolean;
};

/**
 * What a request to list again did: `started`, a list was asked for; `joined`, a list that was asked for and has not begun answers it too; `scheduled`, the connection was asked to list less than an interval ago, or a list that began before is under way, so the request is
 * kept and runs at `retryAt`; `none`, there is nothing to list (the connection is not connected, or none of the types asked for is polled and bears keys).
 */
export type RefreshOutcome = 'started' | 'joined' | 'scheduled' | 'none';

/** What a request to list again answers. It says nothing of what the host holds of the keys of the connection: the change that a list makes when it lands is told as any change of what a window reads is. */
export type RefreshLinksResult = {
  readonly outcome: RefreshOutcome;
  readonly retryAt: GraphHistoryInstant;
};

/** Asks a connection to list again the keys that nothing keeps current. It never waits for a list. */
export function refreshLinks(request: RefreshLinksRequest): Cancellable<RefreshLinksResult> {
  return Call.ByName(`${SERVICE}.RefreshLinks`, request) as Cancellable<RefreshLinksResult>;
}
