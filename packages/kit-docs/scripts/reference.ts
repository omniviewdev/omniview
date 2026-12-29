/**
 * The two indexes of the reference as data: every prop of every component, and every export of the package. Pure: `generate.ts`
 * hands over what it has read (the props of each part, the exports with their declarations) and writes `reference/props.json` and
 * `reference/api.json`, which the index pages load.
 */
import { withoutUndefined } from '../src/propType.ts';
import type { PropGroup } from './props.ts';
import type { ExportKind, SearchExport } from './searchIndex.ts';

export type PropRow = {
  name: string;
  /** The part's public name: the page and the sidebar know it by its slug and label. */
  part: string;
  /** What the checker calls the variant of the props type the prop belongs to (`StaticChip`, `variant 1`); empty when the part has one. */
  variant: string;
  type: string;
  required: boolean;
  default?: string;
};

export type PropsFile = { revision: string; rows: PropRow[] };

/** The row that says a part takes any `data-*` attribute: the component pages put it in a footnote, and an index has no use for it in a hundred tables. */
const isIndexSignature = (name: string) => name.startsWith('[');

export function buildProps(
  revision: string,
  parts: readonly { part: string; propGroups: readonly PropGroup[] }[],
): PropsFile {
  return {
    revision,
    rows: parts.flatMap(({ part, propGroups }) =>
      propGroups.flatMap(({ name: group, props }) => {
        const variant = group.split(' — ')[1] ?? '';
        return props
          .filter((prop) => !isIndexSignature(prop.name))
          .map((prop): PropRow => ({
            name: prop.name,
            part,
            variant,
            // An optional prop is `T | undefined` to the compiler, and the table says it is optional.
            type: (prop.required ? prop.type : withoutUndefined(prop.type)).replace(/\s+/g, ' '),
            required: prop.required,
            ...(prop.defaultValue ? { default: prop.defaultValue } : {}),
          }));
      }),
    ),
  };
}

export type ApiExport = {
  name: string;
  kind: ExportKind;
  /** What the row says the export belongs to: a part's label, `Theming`, `Shared`. */
  owner: string;
  /** The part whose page shows it; absent for an export of the theme or shared barrels. */
  part?: string;
  /** How it is called, for a hook, a function or a constant; a type or a class is its name. */
  signature?: string;
  /** A hook that provides something to the tree below it, or a host that draws what the parts above it ask for. */
  provider?: true;
};

export type ApiFile = { revision: string; exports: ApiExport[] };

const SIGNATURE_MAX = 220;

const PROVIDER = /(?:Provider|Host)$/;

/** The first declaration of a callable or a constant, on one line and without `export`: `useTheme(): ThemeState`. */
function signatureOf(kind: ExportKind, declaration: string | undefined): string | undefined {
  if (!declaration || (kind !== 'function' && kind !== 'hook' && kind !== 'const'))
    return undefined;
  const line = declaration
    .replace(/\s+/g, ' ')
    .replace(/^export\s+(?:declare\s+)?/, '')
    .replace(/^function\s+/, '')
    .replace(/;$/, '')
    .trim();
  return line.length > SIGNATURE_MAX ? `${line.slice(0, SIGNATURE_MAX - 1).trimEnd()}…` : line;
}

export function buildApi(
  revision: string,
  exports: readonly SearchExport[],
  declarations: ReadonlyMap<string, readonly string[]>,
): ApiFile {
  return {
    revision,
    exports: exports.map(({ name, kind, owner, part }): ApiExport => {
      const signature = signatureOf(kind, declarations.get(name)?.[0]);
      return {
        name,
        kind,
        owner,
        ...(part ? { part } : {}),
        ...(signature ? { signature } : {}),
        ...((kind === 'function' || kind === 'const') && PROVIDER.test(name)
          ? { provider: true as const }
          : {}),
      };
    }),
  };
}
