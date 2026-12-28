import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { parse } from 'yaml';
import { fail } from './data';

// The types that `requires` of `plugin.yaml` asks of other plugins, written as the TypeScript file an author imports (`ui/src/requires.gen.ts`): one constant for each plugin that is asked, with each exact type of it under its own name
// (`kubernetes.nodes`), for an offer and a hook, and `Requires`, which says which of them may be read one at a time (`get`) and which may be listed (`enumerate`). Literals only, since the build reads `extension.ts` and what it imports as data.

/** Where the file is, under the UI project. */
export const REQUIRES_FILE = 'src/requires.gen.ts';

/** The operations a hook reads by, in the order the file writes them. */
const READS = ['get', 'enumerate'] as const;
type Read = (typeof READS)[number];

type Asked = {
  readonly owner: string;
  readonly provider: string;
  readonly type: string;
  readonly reads: Set<Read>;
};

type Connection = {
  readonly plugin?: unknown;
  readonly provider?: unknown;
  readonly grants?: unknown;
  readonly operations?: unknown;
  readonly resource_types?: unknown;
};

const RESERVED = new Set(
  (
    'break case catch class const continue debugger default delete do else enum export extends false finally for function if import in instanceof new null return super switch this throw true try typeof var void while with yield let static ' +
    'implements interface package private protected public await any boolean declare number string symbol type from of as never object unknown undefined eval arguments'
  ).split(' '),
);

// A letter, a digit, `_` or `$`, and no digit first: what a dot can follow. A reserved word is a property as it is, and a constant with `_` after it.
const word = (text: string): string => {
  const out = text.replace(/[^A-Za-z0-9_$]+/gu, '_');
  return /^[0-9]/u.test(out) ? `_${out}` : out;
};

/** The parts of a type as it is written: `k8s:karpenter.sh/nodepools` is `k8s`, `karpenter.sh`, `nodepools`. */
const parts = (type: string): string[] => type.split(/[/:]+/u).filter((part) => part !== '');

/** The group of a type: what stands between the provider's mark (`k8s:`), which every type of it has, and the last part. */
const group = (type: string): string[] => parts(type).slice(type.includes(':') ? 1 : 0, -1);

const quoted = (text: string): string =>
  `'${text.replace(/[\\']/gu, '\\$&').replace(/[\u0000-\u001f\u2028\u2029]/gu, (one) => `\\u${one.charCodeAt(0).toString(16).padStart(4, '0')}`)}'`;

/** A group of types, `…/*`, as the type of every exact one in it. */
const template = (type: string): string =>
  type.includes('*')
    ? `\`${type.replace(/[\\`]|\$\{/gu, '\\$&').replaceAll('*', '${string}')}\``
    : quoted(type);

/** What `requires` asks, one entry for each owner and type, with the reads of all its grants. An operation of one grant never reaches a type of another. */
function asked(requires: unknown): Asked[] {
  const written = (requires as { readonly connections?: unknown } | null | undefined)?.connections;
  const found = new Map<string, Asked>();
  for (const one of (Array.isArray(written) ? written : []) as Array<Connection | null>) {
    if (typeof one?.plugin !== 'string') {
      continue;
    }

    const owner = one.plugin,
      provider = typeof one.provider === 'string' ? one.provider : owner;
    for (const grant of (Array.isArray(one.grants)
      ? one.grants
      : [one]) as Array<Connection | null>) {
      const operations = Array.isArray(grant?.operations) ? grant.operations : [];
      for (const type of (Array.isArray(grant?.resource_types)
        ? grant.resource_types
        : []) as unknown[]) {
        if (typeof type !== 'string' || type === '') {
          continue;
        }

        const key = JSON.stringify([owner, type]);
        const entry = found.get(key) ?? { owner, provider, type, reads: new Set<Read>() };
        for (const read of READS) {
          if (operations.includes(read)) {
            entry.reads.add(read);
          }
        }

        found.set(key, entry);
      }
    }
  }

  return [...found.values()];
}

/** The types whose name another has too. */
function clashing(out: ReadonlyMap<Asked, string>): Array<readonly [Asked, Asked, string]> {
  const first = new Map<string, Asked>();
  const found: Array<readonly [Asked, Asked, string]> = [];
  for (const [one, name] of out) {
    const other = first.get(name);
    if (other === undefined) {
      first.set(name, one);
    } else {
      found.push([other, one, name]);
    }
  }

  return found;
}

/**
 * The name of each exact type of one plugin: the last part of the type; where two have one last part, their group after it (a type with no group keeps the plain name, so that asking for a grouped one later does not rename it); and where two still have one
 * name, every part of each.
 */
function names(types: readonly Asked[]): Map<Asked, string> {
  const last = (one: Asked): string => parts(one.type).at(-1) ?? one.type;
  const plain = new Map(types.map((one) => [one, word(last(one))]));
  const shared = new Set(clashing(plain).map(([, , name]) => name));
  const out = new Map(
    types.map((one) => [
      one,
      shared.has(plain.get(one)!)
        ? word([last(one), ...group(one.type)].join('_'))
        : plain.get(one)!,
    ]),
  );
  for (const [first, second] of clashing(out)) {
    out.set(first, word(parts(first.type).join('_')));
    out.set(second, word(parts(second.type).join('_')));
  }

  const [still] = clashing(out);
  if (still) {
    fail(
      `requires of plugin.yaml: "${still[0].type}" and "${still[1].type}" of ${still[0].owner} would both be named ${still[2]}`,
    );
  }

  return out;
}

/** The text of `requires.gen.ts` for what `requires` of `plugin.yaml` asks, the same for the same requirement in any order it is written. */
export function requiresFile(requires: unknown): string {
  const types = asked(requires).sort((a, b) =>
    a.owner < b.owner ? -1 : a.owner > b.owner ? 1 : a.type < b.type ? -1 : a.type > b.type ? 1 : 0,
  );
  const constants = new Map<string, string>(),
    written = new Map<Asked, string>(),
    declarations: string[] = [];
  for (const owner of new Set(types.map((one) => one.owner))) {
    const exact = types.filter((one) => one.owner === owner && !one.type.includes('*'));
    const plain = word(owner);
    const constant = RESERVED.has(plain) ? `${plain}_` : plain;
    const other = constants.get(constant);
    if (other !== undefined) {
      fail(
        `requires of plugin.yaml: the plugins "${other}" and "${owner}" would both be named ${constant}`,
      );
    }

    constants.set(constant, owner);
    if (exact.length === 0) {
      continue;
    }

    const named = names(exact);
    declarations.push(`export const ${constant} = {`);
    for (const one of exact) {
      written.set(one, `typeof ${constant}.${named.get(one)!}`);
      declarations.push(
        `  ${named.get(one)!}: { owner: ${quoted(one.owner)}, provider: ${quoted(one.provider)}, type: ${quoted(one.type)} },`,
      );
    }

    declarations.push('} as const;');
  }

  // A group gives no constant: the type of every exact type in it, so that `types()` of one is accepted.
  const union = (read: Read) =>
    types
      .filter((one) => one.reads.has(read))
      .map(
        (one) =>
          written.get(one) ??
          `{ readonly owner: ${quoted(one.owner)}; readonly provider: ${quoted(one.provider)}; readonly type: ${template(one.type)} }`,
      )
      .join(' | ') || 'never';
  return [
    '// Written from plugin.yaml. Do not edit.',
    ...declarations,
    '',
    "declare module '@omniviewdev/runtime/ui/v2' {",
    '  interface Requires {',
    ...READS.map((read) => `    ${read}: ${union(read)};`),
    '  }',
    '}',
    // With no constant to export the file is still a module, and the block above adds to the runtime's rather than replacing it.
    ...(declarations.length ? [] : ['export {};']),
    '',
  ].join('\n');
}

/**
 * Holds `requires.gen.ts` of a UI project to `requires` of its `plugin.yaml`. A dev server and `omniview-requires` write it (`write`): the first where there is something to say or the file is there already. A build writes nothing, and refuses a file that says
 * something else; a project with no such file is none of its concern.
 */
export function holdRequiresFile(root: string, requires: unknown, write: boolean): void {
  const file = path.join(root, REQUIRES_FILE);
  const held = existsSync(file) ? readFileSync(file, 'utf8').replaceAll('\r\n', '\n') : undefined;
  if (held === undefined && (!write || asked(requires).length === 0)) {
    return;
  }

  const text = requiresFile(requires);
  if (held === text) {
    return;
  }

  if (!write) {
    fail(
      `ui/${REQUIRES_FILE} is not what plugin.yaml says: run \`omniview-requires\` in the UI project, or start the dev server, and commit the file`,
    );
  }

  writeFileSync(file, text);
}

/** Writes the file of a UI project from the `plugin.yaml` beside it. */
export function writeRequiresFile(root: string): void {
  const plugin = parse(readFileSync(path.resolve(root, '../plugin.yaml'), 'utf8'), {
    uniqueKeys: true,
  }) as { readonly requires?: unknown } | null;
  holdRequiresFile(root, plugin?.requires, true);
}
