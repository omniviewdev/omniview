import { existsSync, readFileSync, realpathSync } from 'node:fs';
import path from 'node:path';
import type { Plugin } from 'vite';
import { inside } from '../extensions/data';
import { SHARED_SPECIFIERS_V1 } from '../sharedSpecifiers.gen';

/** Compiled into the bundle, not shared: what a plugin declares its extensions with. */
const COMPILED = '@omniviewdev/runtime/ui/extensions/v1';
/** What the host serves one instance of, or keeps to itself: a plugin's bundle never holds a copy. */
const NEVER_BUNDLED = ['react', 'react-dom', '@omniviewdev/kit', '@omniviewdev/runtime', '@wailsio/runtime', '@omniviewdev/base-ui', '@omniviewdev/ai-ui', '@omniviewdev/editors'];
/** The files of the runtime package that call the host's backend or boot its window. */
const HOST_ONLY_RUNTIME = /^(?:dist|src)\/(?:bindings\/|(?:index|api|runtime|models)(?:\/|\.[cm]?[jt]sx?$))/;

const shared: ReadonlySet<string> = new Set(SHARED_SPECIFIERS_V1);
const packageName = (source: string): string => source.split('/', source.startsWith('@') ? 2 : 1).join('/');
const fileOf = (id: string): string => id.split('?', 1)[0] ?? id;

/** The package a file is part of, by the nearest package.json above it that has a name, and the file's path in it. */
function owner(file: string): { readonly name: string; readonly file: string } | undefined {
  for (let directory = path.dirname(file); directory !== path.dirname(directory); directory = path.dirname(directory)) {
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
      throw new Error(`[omniview] bundle may not name "${entry}": the host serves or withholds it, and a plugin's bundle holds no copy. Remove it from \`bundle\`.`);
    }
  }

  const bundled: ReadonlySet<string> = new Set(bundle);
  let root = '';
  const real = (file: string): string => (existsSync(file) ? realpathSync(file) : file);
  const ownFile = (file: string): boolean => inside(root, file) && !file.split(path.sep).includes('node_modules');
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
      if (source.startsWith('.') || path.isAbsolute(source)) {
        if (!ownFile(from)) {
          return null;
        }

        const resolved = await this.resolve(source, importer, { ...options, skipSelf: true });
        if (resolved && !resolved.external && !resolved.id.startsWith('\0')) {
          const target = real(fileOf(resolved.id));
          // An installed package may lie outside the project: what is held in is the author's own files.
          if (!inside(root, target) && !target.split(path.sep).includes('node_modules')) {
            this.error(`"${source}" in ${shown(from)} leaves the project. Move the file under the project, or install it as a package and name it in \`bundle\`.`);
          }
        }

        return null;
      }

      if (!shared.has(source) && source !== COMPILED && !bundled.has(source) && !bundled.has(packageName(source))) {
        this.error(`"${source}" (imported by ${shown(from)}) is not a name the host shares. Name its package in \`bundle\` to compile it into the plugin, or remove the import.`);
      }

      return null;
    },
    buildEnd(error) {
      if (error) {
        return;
      }

      for (const id of this.getModuleIds()) {
        if (id.startsWith('\0') || !path.isAbsolute(id)) {
          continue;
        }

        const found = owner(real(fileOf(id)));
        if (found && (found.name === '@wailsio/runtime' || (found.name === '@omniviewdev/runtime' && HOST_ONLY_RUNTIME.test(found.file)))) {
          this.error(`${found.name}/${found.file} is the host's own: it calls the host's backend, which a plugin's page may not. Import from "@omniviewdev/runtime/ui/v2" instead.`);
        }
      }
    },
  };
}
