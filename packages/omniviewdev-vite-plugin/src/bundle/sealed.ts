import { existsSync, readFileSync, realpathSync } from 'node:fs';
import path from 'node:path';
import type { Plugin } from 'vite';
import { inside } from '../extensions/data';
import { inNodeModules } from '../paths';
import { SHARED_SPECIFIERS_V1 } from '../sharedSpecifiers.gen';

/** Compiled into the bundle, not shared: what a plugin declares its extensions with. */
const COMPILED = '@omniviewdev/runtime/ui/extensions/v2';
/** What the host serves one instance of, or keeps to itself: a plugin's bundle never holds a copy. */
const NEVER_BUNDLED = [
  'react',
  'react-dom',
  '@omniviewdev/kit',
  '@omniviewdev/runtime',
  '@wailsio/runtime',
  '@omniviewdev/base-ui',
  '@omniviewdev/ai-ui',
  '@omniviewdev/editors',
];

const shared: ReadonlySet<string> = new Set(SHARED_SPECIFIERS_V1);

/** What an author writes in place of an import of a package that no bundle may hold. */
function instead(name: string): string {
  if (shared.has(name)) {
    return `Import "${name}" instead.`;
  }

  return name === '@omniviewdev/runtime' || name === '@wailsio/runtime'
    ? 'Import "@omniviewdev/runtime/ui/v2" instead.'
    : 'The host shares no name for it: remove the import.';
}

const packageName = (source: string): string =>
  source.split('/', source.startsWith('@') ? 2 : 1).join('/');
const fileOf = (id: string): string => id.split('?', 1)[0] ?? id;

/** The package a file is part of, by the nearest package.json above it that has a name, and the file's path in it. */
function owner(file: string): { readonly name: string; readonly file: string } | undefined {
  for (
    let directory = path.dirname(file);
    directory !== path.dirname(directory);
    directory = path.dirname(directory)
  ) {
    const manifest = path.join(directory, 'package.json');
    if (existsSync(manifest)) {
      const { name } = JSON.parse(readFileSync(manifest, 'utf8')) as { name?: unknown };
      if (typeof name === 'string') {
        return { name, file: path.relative(directory, file).split(path.sep).join('/') };
      }
    }
  }
}

/**
 * A plugin's bundle imports its own files, the names the host shares and the libraries it names in `bundle`. These are
 * rules for an author, which say at build time what the host would refuse; they are not a security boundary.
 */
export function sealedImports(bundle: readonly string[]): Plugin {
  for (const entry of bundle) {
    if (NEVER_BUNDLED.includes(packageName(entry))) {
      throw new Error(
        `[omniview] bundle may not name "${entry}": the host serves or withholds it, and a plugin's bundle holds no copy. Remove it from \`bundle\`.`,
      );
    }
  }

  const bundled: ReadonlySet<string> = new Set(bundle);
  /** The modules the extension contract was resolved to: they, and what they import, are compiled in though the runtime's. */
  const contract = new Set<string>();
  let root = '';
  const real = (file: string): string => (existsSync(file) ? realpathSync(file) : file);
  const ownFile = (file: string): boolean => inside(root, file) && !inNodeModules(file);
  const shown = (file: string): string => path.relative(root, file);

  return {
    name: 'omniview-sealed-imports',
    apply: 'build',
    enforce: 'pre',
    configResolved(config) {
      root = real(path.resolve(config.root));
    },
    async resolveId(source, importer, options) {
      if (importer === undefined || source.startsWith('\0') || source.startsWith('virtual:')) {
        return null;
      }

      const from = real(fileOf(importer));
      // A package's `imports` field may point anywhere: what is judged is where the name lands.
      if (source.startsWith('#')) {
        const resolved = await this.resolve(source, importer, { ...options, skipSelf: true });
        if (!resolved || resolved.id.startsWith('\0')) {
          return null;
        }

        if (resolved.external) {
          if (!shared.has(resolved.id)) {
            this.error(
              `"${source}" in ${shown(from)} is "${resolved.id}", which the host does not share.`,
            );
          }

          return null;
        }

        const target = real(fileOf(resolved.id));
        const found = ownFile(target) ? undefined : owner(target);
        // The extension contract is compiled in by this name too.
        if (
          found?.name === '@omniviewdev/runtime' &&
          (await this.resolve(COMPILED, importer))?.id === resolved.id
        ) {
          contract.add(resolved.id);
          return resolved;
        }

        // What no bundle may hold is refused with every other module of it, in `buildEnd`.
        if (
          found &&
          !NEVER_BUNDLED.includes(found.name) &&
          !bundled.has(found.name) &&
          found.name !== owner(from)?.name
        ) {
          this.error(
            `"${source}" in ${shown(from)} is a file of "${found.name}". Name that package in \`bundle\` to compile it into the plugin, or remove the import.`,
          );
        }

        return null;
      }

      if (source.startsWith('.') || path.isAbsolute(source)) {
        if (!ownFile(from)) {
          return null;
        }

        const resolved = await this.resolve(source, importer, { ...options, skipSelf: true });
        if (resolved && !resolved.external && !resolved.id.startsWith('\0')) {
          const target = real(fileOf(resolved.id));
          // An installed package may lie outside the project: what is held in is the author's own files.
          if (!inside(root, target) && !inNodeModules(target)) {
            this.error(
              `"${source}" in ${shown(from)} leaves the project. Move the file under the project, or install it as a package and name it in \`bundle\`.`,
            );
          }
        }

        return null;
      }

      if (source === COMPILED) {
        const resolved = await this.resolve(source, importer, { ...options, skipSelf: true });
        if (resolved) {
          contract.add(resolved.id);
        }

        return resolved;
      }

      if (!shared.has(source) && !bundled.has(source) && !bundled.has(packageName(source))) {
        const name = packageName(source);
        this.error(
          NEVER_BUNDLED.includes(name)
            ? `"${source}" (imported by ${shown(from)}) cannot be compiled into a plugin: the host serves or withholds ${name}. ${instead(name)}`
            : `"${source}" (imported by ${shown(from)}) is not a name the host shares. Name its package in \`bundle\` to compile it into the plugin, or remove the import.`,
        );
      }

      return null;
    },
    buildEnd(error) {
      if (error) {
        return;
      }

      // A set visits what is added to it while it is walked, so this ends with everything the contract imports.
      for (const id of contract) {
        for (const imported of this.getModuleInfo(id)?.importedIds ?? []) {
          contract.add(imported);
        }
      }

      for (const id of this.getModuleIds()) {
        if (id.startsWith('\0') || !path.isAbsolute(id)) {
          continue;
        }

        const found = owner(real(fileOf(id)));
        if (
          found &&
          NEVER_BUNDLED.includes(found.name) &&
          !(found.name === '@omniviewdev/runtime' && contract.has(id))
        ) {
          this.error(
            `${found.name}/${found.file} is the host's own: a plugin's page holds no copy of ${found.name}. ${instead(found.name)}`,
          );
        }
      }
    },
  };
}
