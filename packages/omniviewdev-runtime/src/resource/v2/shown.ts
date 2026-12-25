import { Call, type CancellablePromise } from '@wailsio/runtime';
import type { ResourceReference } from './reference';

// What a window asks about a resource it shows. It is a module of its own, called by name, so that the window's entry
// does not carry it: only an offer at a point of the host that is at a resource, or a `label` condition, calls it.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
const page = crypto.randomUUID();

/** The host's own reading of a resource it holds: nothing of it is what a page said. `scope` is `<dimension>=<value>` in the order of the type's identity dimensions, `null` where a fact could not carry it. */
export type ShownReading = { readonly reference: ResourceReference; readonly name?: string; readonly scope: readonly string[] | null; readonly version?: string };
/** The answers about one resource: one for each label test, and the reading, `null` while the host holds none of it in that connection. */
export type ShownAnswers = { readonly labels: ReadonlyArray<'yes' | 'no' | 'unknown'>; readonly resource: ShownReading | null };

/**
 * What the host says of the resource at `key`: its reading of it, and whether it has each label. The window is told when an answer changes (`resource/shown/changed`), until it releases the ask.
 * `number` is the window's count of the ask: a release ends the ask of its number and no later one, and an older ask never replaces a newer one, whatever order they arrive in.
 * The count is of this life of the page, which `page` names: a page that is loaded again counts from one.
 */
export const askShown = (pluginID: string, connectionID: string, key: string, number: number, tests: ReadonlyArray<{ label: string; equals?: string }>) =>
  Call.ByName(`${service}.ShownResource`, pluginID, connectionID, key, page, number, tests) as CancellablePromise<ShownAnswers>;
export const releaseShown = (pluginID: string, connectionID: string, key: string, number: number) =>
  Call.ByName(`${service}.ShownRelease`, pluginID, connectionID, key, page, number) as CancellablePromise<void>;
