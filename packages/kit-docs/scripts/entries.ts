/**
 * The entries of the Kit, from the `exports` of its package.json: the root and every subpath that is a module. A part is a directory of
 * `src/components` that an entry re-exports, and its import line names that entry, so a new subpath is known here without a list to keep.
 */
import { readFileSync } from 'node:fs';
import { basename, join } from 'node:path';
import ts from 'typescript';

export const ROOT = '@omniviewdev/kit';

export type KitEntry = {
  /** As a consumer imports it: `@omniviewdev/kit/cells`. */
  specifier: string;
  /** The entry's source, from the Kit's root. */
  source: string;
  /** Its API report, from the Kit's root. */
  report: string;
};

/** Every name a consumer may import from: the modules, and the stylesheet. */
export function kitSpecifiers(kit: string): string[] {
  const manifest: { exports: Record<string, unknown> } = JSON.parse(
    readFileSync(join(kit, 'package.json'), 'utf8'),
  );
  return Object.keys(manifest.exports).map((key) => `${ROOT}${key.slice(1)}`);
}

export function kitEntries(kit: string): KitEntry[] {
  const manifest: { exports: Record<string, string | { types?: string }> } = JSON.parse(
    readFileSync(join(kit, 'package.json'), 'utf8'),
  );
  return Object.entries(manifest.exports).flatMap(([key, target]) => {
    const types =
      typeof target === 'string'
        ? undefined
        : /^\.\/dist\/types\/(src\/.+)\.d\.ts$/.exec(target.types ?? '')?.[1];
    if (!types) return [];
    const name = key.slice(2);
    return [
      {
        specifier: `${ROOT}${key.slice(1)}`,
        source: `${types}.ts`,
        report: `api/kit${name ? `-${name}` : ''}.api.md`,
      },
    ];
  });
}

/** The parts an entry re-exports, by the directory each is in, in the order of the source. */
export function entryParts(kit: string, { source }: KitEntry): string[] {
  const ast = ts.createSourceFile(
    source,
    readFileSync(join(kit, source), 'utf8'),
    ts.ScriptTarget.Latest,
    true,
  );
  return ast.statements.flatMap((statement) => {
    if (
      !ts.isExportDeclaration(statement) ||
      !statement.moduleSpecifier ||
      !ts.isStringLiteral(statement.moduleSpecifier)
    )
      return [];
    const path = statement.moduleSpecifier.text;
    return /^\.\.?\/components\/\w+$/.test(path) ? [basename(path)] : [];
  });
}

/** Which entry each part is imported from. A part that two entries hold is a fault of the Kit. */
export function partEntries(kit: string): Map<string, KitEntry> {
  const found = new Map<string, KitEntry>();
  for (const entry of kitEntries(kit)) {
    for (const part of entryParts(kit, entry)) {
      const other = found.get(part);
      if (other)
        throw new Error(`${part} is exported by ${other.specifier} and by ${entry.specifier}`);
      found.set(part, entry);
    }
  }
  return found;
}
