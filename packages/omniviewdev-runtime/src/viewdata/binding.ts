import type { QueryScope, TypeActionTarget, Value } from '../resource/v2/domain';
import type { AccessRoute, ResourceReference } from '../resource/v2/reference';

/** The version of the binding format: the value of the `binding` member of every binding. */
export const BINDING_VERSION = 'omniview.binding/v1';

/**
 * A collection of resources of one type of one connection. The host resolves the plugin's target itself, so the binding names neither a provider nor an authority. A dimension that `scope` leaves out means any
 * value of it; `representation` left out asks for the plugin's catalog default; `updates` left out is `ifSupported`, which follows the source when the plugin can and reads one snapshot when it cannot.
 */
export interface ResourcesBinding {
  readonly source: 'resources';
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly scope?: QueryScope;
  readonly representation?: string;
  readonly updates?: 'ifSupported' | 'none';
}

/**
 * One resource, named by its route and its reference. A reference that names an incarnation reads that one: another object at the same address answers `replaced`, and an address that holds nothing answers
 * `not-found`. The host serves it from the collection that already holds it when one does, and opens a watch of its own when none does.
 */
export interface ObjectBinding {
  readonly source: 'object';
  readonly plugin: string;
  readonly subject: { readonly route: AccessRoute; readonly reference: ResourceReference };
  readonly representation?: string;
}

/** What a read action runs on: a route and a reference for an instance action, a route and a type target for a type action, a route for a connection action and nothing for a plugin action. */
export interface ReadActionTarget {
  readonly route?: AccessRoute;
  readonly reference?: ResourceReference;
  readonly typeTarget?: TypeActionTarget;
}

/**
 * The answer of one read action: its output, as the tagged resource value that every action output is. The host runs the action once when the first reader of the binding attaches, and again only when something the
 * action follows changes (the action's own `follows` and `minIntervalMs`), when a reader asks for a refresh (`refresh`, at most once in 5 s), or never: it runs nothing on a timer, and shares one run with every reader of
 * the binding. A failed run retains the last answer, except that `not-found` clears it. Loss of access also clears the answer. Extension views cannot open these bindings.
 * The host refuses non-read, streaming and confirmation actions (`UNSUPPORTED`, naming `action`). `params` is the action's input, and the null value when left out.
 */
export interface ReadBinding {
  readonly source: 'read';
  readonly plugin: string;
  /** The id of the action. */
  readonly action: string;
  readonly target: ReadActionTarget;
  readonly params?: Value;
}

/**
 * The schema of a type of a connection, or of one field of it. The host reads the type's default representation, as a list does, and resolves the schema through the resource catalog once for every reader of the
 * binding, and again when the plugin's catalog changes revision. With no `path` the answer is the document of the whole type; with a `path`, an RFC 6901 pointer into the body of a record of the type, it is the field that the
 * pointer names and the fields one tier below it. A list never opens one: a panel opens a schema binding when it needs a schema, as an editor does when it opens.
 */
export interface SchemaBinding {
  readonly source: 'schema';
  readonly plugin: string;
  readonly connection: string;
  readonly type: string;
  readonly path?: string;
}

/**
 * What a panel reads, as a plain value (`omniview.binding/v1`). It never holds a URL, a script or an expression. The host refuses a field that its source does not define, and a source that no arm
 * reads yet, and says which field; the runtime writes the version of the format itself.
 */
export type Binding = ResourcesBinding | ObjectBinding | SchemaBinding | ReadBinding;

/**
 * What a reader takes of each record that its binding delivers: the fields of the body that it draws, as JSON pointers, the facts it draws and whether it draws the display name. It belongs to the reader, and never
 * changes which upstream the binding shares. A reader that names nothing takes whole records.
 */
export interface BindingProjection {
  readonly fields?: readonly string[];
  readonly facts?: readonly string[];
  readonly displayName?: boolean;
}
