import { DATA_COLORS, type DataColor, type StatusRole } from '@omniviewdev/kit';
import type { ShellRowStatus, SidebarNodeV1, SidebarV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { isVisualKey } from './visualRef.js';

// What a sidebar leaf opens, which leaf is the page on screen, and what of its row the shell draws (KL5). A node is plugin data, and so is every answer of the sidebar's hook: the host's gate for those answers (`openable`, `admit.ts`), the admission of the
// skeleton (`checkNodes`), the palette's rows (`host/palette.ts`) and what a press does (`host/PluginHost.tsx`) all read a leaf's members through these functions, so that they cannot disagree about what a leaf is. Nothing here trusts a type or throws: a
// member that is not valid is a problem that names it. Pure: no React, no registry, no I/O.

/** The page id, in every plugin's route space, of the host's list of a type: the one page of the host's that a leaf of a plugin's sidebar opens, with `params: { type }`. */
export const SCHEMA_LIST_PAGE = 'omniview.schema';

/** The route parameters of a place, as text. */
export type Params = Readonly<Record<string, string>>;

/** What a leaf opens: a page with the parameters it opens with (a place of the plugin, in a connection it may name), or one of the plugin's connections. */
export type LeafTarget =
  | {
      readonly kind: 'page';
      readonly page: string;
      readonly params: Params;
      /** The connection the page is opened in, when the leaf names it. */ readonly connection?: string;
    }
  | { readonly kind: 'connection'; readonly key: string };

/** What a leaf opens, or the problem with how it says so (a sentence that starts with the member, as admission's do). */
export type TargetRead = { readonly target: LeafTarget } | { readonly problem: string };

const NO_PARAMS: Params = Object.freeze({});

/** What a node is read for: every member is `unknown` until this module has read it, whatever the contract's types say. */
type Fields = {
  readonly id?: unknown;
  readonly page?: unknown;
  readonly params?: unknown;
  readonly connection?: unknown;
  readonly status?: unknown;
  readonly tone?: unknown;
};

const isText = (value: unknown): value is string =>
  typeof value === 'string' && value.trim() !== '';

/** The roles of the kit's `Status`, as a table the compiler holds complete: a role the kit gains is a type error here until it is listed. */
const ROLES: Readonly<Record<StatusRole, true>> = {
  healthy: true,
  running: true,
  progress: true,
  attention: true,
  error: true,
  stopped: true,
  info: true,
};

const BAD_PARAMS = 'params is not an object of text values';

/** The parameters a leaf opens its page with: text, with the empty ones left out (an empty parameter names nothing, as the tab model has it), or the problem. The object the plugin gave when there is nothing to leave out. */
function paramsOf(params: unknown): Params | string {
  if (params === undefined) {
    return NO_PARAMS;
  }

  if (typeof params !== 'object' || params === null || Array.isArray(params)) {
    return BAD_PARAMS;
  }

  const entries = Object.entries(params);
  const kept: Array<readonly [string, string]> = [];
  for (const [name, value] of entries) {
    if (typeof value !== 'string') {
      return BAD_PARAMS;
    }

    if (name === 'connection') {
      return 'params holds "connection", which is not a parameter: a leaf opens a connection with its connection member';
    }

    if (value !== '') {
      kept.push([name, value]);
    }
  }

  return kept.length === entries.length
    ? (params as Params)
    : Object.freeze(Object.fromEntries(kept));
}

/**
 * What a leaf opens. A leaf that names no new member opens the page its `id` names, with no parameters, as it always did; `page` names another page, `params` the parameters it opens with, and `connection` one of the plugin's connections: alone,
 * the leaf opens it, and with `page` it is the connection that page is opened in. Parameters with a connection and no page are a problem. The node is read as plugin data and never throws.
 */
export function readTarget(node: SidebarNodeV1): TargetRead {
  const { id, page, params, connection } = node as Fields;
  if (connection !== undefined) {
    if (!isText(connection)) {
      return { problem: 'connection is not a non-empty string' };
    }

    if (page === undefined) {
      return params === undefined
        ? { target: { kind: 'connection', key: connection } }
        : {
            problem:
              "connection is given with params and no page: a leaf opens the plugin's home in a connection, or a page it names",
          };
    }
  }

  if (page !== undefined && !isText(page)) {
    return { problem: 'page is not a non-empty string' };
  }

  const read = paramsOf(params);
  if (typeof read === 'string') {
    return { problem: read };
  }

  return {
    target: {
      kind: 'page',
      page: typeof page === 'string' ? page : String(id),
      params: read,
      ...(connection === undefined ? {} : { connection }),
    },
  };
}

/** Whether a badge is one the shell can draw: a role of the kit's `Status` and the words for it. */
export function validStatus(status: unknown): status is ShellRowStatus {
  if (typeof status !== 'object' || status === null) {
    return false;
  }

  const { role, label } = status as { readonly role?: unknown; readonly label?: unknown };
  return typeof role === 'string' && Object.hasOwn(ROLES, role) && isText(label);
}

/** Whether a colour is one of the kit's data palette. */
export const validTone = (tone: unknown): tone is DataColor =>
  typeof tone === 'string' && (DATA_COLORS as readonly string[]).includes(tone);

/** What is not valid in how a row is dressed (its `status` and its `tone`), in the sentences admission uses: each starts with the member. */
export function dressProblems(node: SidebarNodeV1): readonly string[] {
  const { status, tone } = node as Fields;
  return [
    ...(status === undefined || validStatus(status)
      ? []
      : ["status is not { role, label }: a role of the kit's Status and a label"]),
    ...(tone === undefined || validTone(tone)
      ? []
      : [`tone is not a colour of the kit's data palette: ${DATA_COLORS.join(', ')}`]),
  ];
}

/** The node as the shell may draw it: without a `status` or a `tone` that is not valid, which cost the row that member and nothing else (the shell draws only what it can). The node itself when both are fine. */
export function dressed(node: SidebarNodeV1): SidebarNodeV1 {
  const { status, tone } = node as Fields;
  const { visual } = node as { readonly visual?: unknown };
  const badStatus = status !== undefined && !validStatus(status);
  const badTone = tone !== undefined && !validTone(tone);
  // A visual that is no key of the window's store is dropped, as admission refuses one in the static skeleton: the entry keeps its glyph.
  if (visual !== undefined && !isVisualKey(visual)) {
    const { visual: _dropped, ...rest } = node;
    return dressed(rest);
  }

  if (!badStatus && !badTone) {
    return node;
  }

  const copy = { ...node };
  if (badStatus) {
    Reflect.deleteProperty(copy, 'status');
  }

  if (badTone) {
    Reflect.deleteProperty(copy, 'tone');
  }

  return copy;
}

/** The static nodes of every tree of a sidebar: its main tree's, then each pane's. */
export const skeletonOf = ({
  nodes,
  panes,
}: Pick<SidebarV1, 'nodes' | 'panes'>): readonly SidebarNodeV1[] =>
  panes === undefined ? nodes : [...nodes, ...panes.flatMap((pane) => pane.nodes ?? [])];

/** The leaf of a tree with this id: `undefined` for a group and for an id the tree does not hold. */
export function leafOf(nodes: readonly SidebarNodeV1[], id: string): SidebarNodeV1 | undefined {
  for (const node of nodes) {
    if (node.children === undefined) {
      if (node.id === id) {
        return node;
      }
    } else {
      const inside = leafOf(node.children, id);
      if (inside !== undefined) {
        return inside;
      }
    }
  }

  return undefined;
}

const sameParams = (a: Params, b: Params): boolean => {
  const names = Object.keys(a);
  return (
    names.length === Object.keys(b).length &&
    names.every((name) => Object.hasOwn(b, name) && a[name] === b[name])
  );
};

/** The leaf of one tree that fits a page, and whether it has the page's very parameters (`exact`) or names none. The first of each in the order the tree draws them. */
function fitOf(
  nodes: readonly SidebarNodeV1[],
  page: string,
  params: Params,
  connection: string | undefined,
): { readonly id: string; readonly exact: boolean } | undefined {
  let plain: string | undefined;
  const visit = (siblings: readonly SidebarNodeV1[]): string | undefined => {
    for (const node of siblings) {
      if (node.children !== undefined) {
        const inside = visit(node.children);
        if (inside !== undefined) {
          return inside;
        }

        continue;
      }

      const read = readTarget(node);
      if (
        !('target' in read) ||
        read.target.kind !== 'page' ||
        read.target.page !== page ||
        (read.target.connection !== undefined && read.target.connection !== connection)
      ) {
        continue;
      }

      if (sameParams(read.target.params, params)) {
        return node.id;
      }

      if (plain === undefined && Object.keys(read.target.params).length === 0) {
        plain = node.id;
      }
    }

    return undefined;
  };

  const exact = visit(nodes);
  return exact === undefined
    ? plain === undefined
      ? undefined
      : { id: plain, exact: false }
    : { id: exact, exact: true };
}

/**
 * The leaf that is the page on screen, by its id: the leaf that opens this page with these very parameters; where none does, the leaf of the page that names no parameters (a page opened with a parameter nobody listed, and a list under an
 * object's page, whose own parameters are the object's); else none. A leaf that opens a connection is never the page on screen, and neither is one that opens nothing. A leaf that names the connection of its page is it in that `connection` alone. The first of the leaves that fit, in the order the tree draws them.
 */
export const currentOf = (
  nodes: readonly SidebarNodeV1[],
  page: string,
  params: Params,
  connection?: string,
): string | undefined => fitOf(nodes, page, params, connection)?.id;

/** The one current leaf of several trees, by the place of its tree: the first that opens the page with its very parameters, else the first of the page that names none. An id is unique in its own tree alone. */
export function currentIn(
  trees: ReadonlyArray<readonly SidebarNodeV1[]>,
  page: string,
  params: Params,
  connection?: string,
): { readonly at: number; readonly id: string } | undefined {
  const fits = trees.flatMap((nodes, at) => {
    const fit = fitOf(nodes, page, params, connection);
    return fit === undefined ? [] : [{ at, ...fit }];
  });
  const found = fits.find((fit) => fit.exact) ?? fits[0];
  return found && { at: found.at, id: found.id };
}
