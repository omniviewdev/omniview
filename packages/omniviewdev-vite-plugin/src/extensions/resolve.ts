import { existsSync, readFileSync, realpathSync } from 'node:fs';
import path from 'node:path';
import ts from 'typescript';
import { inNodeModules } from '../paths';
import { fail, inside, type Watch } from './data';

export type ContractPackage = {
  root: string;
  name: string;
  version: string;
  types: string;
  script: string;
};
export const packageName = /^(?:@[a-z0-9-][a-z0-9._-]*\/)?[a-z0-9-][a-z0-9._-]*$/;

export function localFile(
  specifier: string,
  importer: string,
  base: string,
  options: ts.CompilerOptions,
  packed: boolean,
): string {
  if (!/^\.\.?\//.test(specifier) || /[?%#\\\0]/.test(specifier)) {
    fail(`imports must name local source or an allowed public package; '${specifier}' is neither`);
  }

  const file = packed
    ? path.resolve(path.dirname(importer), specifier)
    : ts.resolveModuleName(specifier, importer, options, ts.sys).resolvedModule?.resolvedFileName;
  if (!file || !existsSync(file)) {
    fail(
      `expected a readable local module for '${specifier}'${/requires\.gen(\.[jt]s)?$/u.test(specifier) ? ': write it with `omniview-requires` in the UI project, or start the dev server' : ''}`,
    );
  }

  const canonical = realpathSync(file);
  if (
    !inside(base, canonical) ||
    inNodeModules(path.relative(base, canonical)) ||
    !/\.[cm]?[jt]sx?$/.test(canonical) ||
    /\.d\.[cm]?ts$/.test(canonical) ||
    (packed && !/\.[cm]?js$/.test(canonical))
  ) {
    fail(
      `expected '${specifier}' to be a local code module inside its own package, not an asset, declaration or dependency`,
    );
  }

  return canonical;
}

/** Resolve the installation independently of author tsconfig paths; never load a package entry. */
export function publishedTypes(
  specifier: string,
  importer: string,
  options: ts.CompilerOptions,
): ts.ResolvedModuleFull {
  const clean: ts.CompilerOptions = {
    module: ts.ModuleKind.ESNext,
    moduleResolution: ts.ModuleResolutionKind.Bundler,
  };
  const installed = ts.resolveModuleName(specifier, importer, clean, ts.sys).resolvedModule;
  const author = ts.resolveModuleName(specifier, importer, options, ts.sys).resolvedModule;
  if (
    !installed?.packageId ||
    !author ||
    !/\.d\.[cm]?ts$/.test(installed.resolvedFileName) ||
    realpathSync(installed.resolvedFileName) !== realpathSync(author.resolvedFileName)
  ) {
    fail(`expected installed declaration for ${specifier}, not a source alias`);
  }

  return installed;
}

function runtimeEntry(exports: unknown): string | undefined {
  if (typeof exports === 'string') {
    return exports;
  }

  if (!exports || typeof exports !== 'object') {
    return;
  }

  if (Array.isArray(exports)) {
    for (const item of exports) {
      const target = runtimeEntry(item);
      if (target) {
        return target;
      }
    }

    return;
  }

  for (const [condition, item] of Object.entries(exports)) {
    if (
      condition === 'import' ||
      condition === 'default' ||
      condition === 'browser' ||
      condition === 'production'
    ) {
      const target = runtimeEntry(item);
      if (target) {
        return target;
      }
    }
  }
}

export function contractPackage(
  name: string,
  importer: string,
  consumingRoot: string,
  options: ts.CompilerOptions,
  watch: Watch,
): ContractPackage {
  if (!packageName.test(name) || name.length > 214) {
    fail('point imports must name a public npm package root');
  }

  const manifest = path.join(consumingRoot, 'package.json');
  watch(manifest);
  const pinned = `${name} in "dependencies" at the exact version that is installed ("1.2.3", not a range)`;
  let ui: { dependencies?: Record<string, unknown>; devDependencies?: Record<string, unknown> };
  try {
    const parsed: unknown = JSON.parse(readFileSync(manifest, 'utf8'));
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
      throw new TypeError('it is not a JSON object');
    }

    ui = parsed;
  } catch (error) {
    // A file that is not there is told what to hold. One that is there and cannot be used says why, in the file's own words, so that its author is not sent to write what exists.
    const reason = error instanceof Error ? error.message : String(error);
    return fail(
      error instanceof Error && 'code' in error && error.code === 'ENOENT'
        ? `${name}: expected ${manifest}, the package.json of this UI project, to exist and to list ${pinned}`
        : `${name}: could not read ${manifest}, the package.json of this UI project (${reason}), which must be valid JSON that lists ${pinned}`,
    );
  }

  const pin = ui.dependencies?.[name] ?? ui.devDependencies?.[name];
  const installed = publishedTypes(name, importer, options);
  const types = realpathSync(installed.resolvedFileName);
  for (let dir = path.dirname(types); ; dir = path.dirname(dir)) {
    const meta = path.join(dir, 'package.json');
    if (existsSync(meta)) {
      const pkg = JSON.parse(readFileSync(meta, 'utf8'));
      if (pkg.name === name) {
        watch(meta);
        if (
          installed.packageId?.name !== name ||
          typeof pin !== 'string' ||
          pin !== pkg.version ||
          pin !== installed.packageId.version
        ) {
          fail(`${name}: expected a direct dependency pinned to the installed exact version`);
        }

        const entry =
          pkg.exports && typeof pkg.exports === 'object' && Object.hasOwn(pkg.exports, '.')
            ? pkg.exports['.']
            : pkg.exports;
        const target = runtimeEntry(entry);
        if (!target?.startsWith('./') || !/\.(?:mjs|js)$/.test(target)) {
          fail(`${name}: expected a public ESM root export`);
        }

        const script = realpathSync(path.resolve(dir, target));
        if (!inside(dir, script) || inNodeModules(path.relative(dir, script))) {
          fail(`${name}: root export leaves its package`);
        }

        return { root: dir, name, version: pin, types, script };
      }
    }

    if (path.dirname(dir) === dir) {
      break;
    }
  }

  return fail('could not verify the point package root');
}
