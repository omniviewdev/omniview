import { realpathSync, statSync } from 'node:fs';
import path from 'node:path';
import type { UserConfig } from 'vite';
import { inside } from './extensions/data';
import { inNodeModules } from './paths';

/**
 * Whether a module is one of the project's own: a file under it that is no installed package. A module is named from the root as it was typed (the extension files) or as the disk writes it (the page, which Vite resolves), so both
 * forms of the root are accepted, whatever link the project is reached by; on Windows `inside` also takes a drive letter or folder in another case.
 */
export function ownModules(root: string): (id: string) => boolean {
  const bases = [realpathSync(root), onDisk(root)];
  return id => path.isAbsolute(id) && !inNodeModules(id) && bases.some(base => inside(base, id));
}

/** The real path as the disk writes it, where the system can say: some Windows RAM disks cannot, and Vite then does without too. */
function onDisk(root: string): string {
  try {
    return realpathSync.native(root);
  } catch {
    return realpathSync(root);
  }
}

export function configureWorkspaceOutput(config: UserConfig): void {
  const output = process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY;
  if (!output) {
    return;
  }

  const root = path.resolve(config.root ?? process.cwd());
  const configured = config.build?.outDir && path.resolve(root, config.build.outDir);
  if (configured && configured !== path.join(root, 'dist') && configured !== path.resolve(output)) {
    throw new Error('Plugin distribution path conflicts with controlled workspace output');
  }

  config.build = { ...config.build, outDir: output };
}

/** Explicit feature directories, never a filesystem wildcard or guessed sibling. */
export function workspaceViteRoots(raw: string | undefined): string[] | undefined {
  if (raw === undefined) {
    return undefined;
  }

  const roots: unknown = JSON.parse(raw);
  if (!Array.isArray(roots) || roots.length === 0) {
    throw new Error('OMNIVIEW_VITE_ALLOWED_ROOTS must be a nonempty JSON array');
  }

  return [...new Set(roots.map((root: unknown) => {
    if (typeof root !== 'string' || !path.isAbsolute(root)
      || root.includes('*') || root.includes('\0') || path.parse(root).root === root) {
      throw new Error('Vite workspace roots must be explicit absolute repository directories');
    }

    const canonical = realpathSync(root);
    if (canonical !== path.resolve(root) || !statSync(canonical).isDirectory()) {
      throw new Error('Vite workspace roots must be canonical repository directories');
    }

    return canonical;
  }))];
}

export function workspaceVitePort(raw: string | undefined): number | undefined {
  if (raw === undefined) {
    return undefined;
  }

  if (!/^[0-9]+$/.test(raw)) {
    throw new Error('Owned Vite port must be an integer');
  }

  const port = Number(raw);
  if (port < 1 || port > 65535) {
    throw new Error('Owned Vite port is outside 1..65535');
  }

  return port;
}

export function workspaceViteCacheDirectory(raw: string | undefined): string | undefined {
  if (raw === undefined) {
    return undefined;
  }

  if (!path.isAbsolute(raw) || raw.includes('\0') || path.parse(raw).root === raw) {
    throw new Error('Managed Vite cache must be an explicit absolute directory');
  }

  const canonical = realpathSync(raw);
  if (canonical !== path.resolve(raw) || !statSync(canonical).isDirectory()) {
    throw new Error('Managed Vite cache must be an existing canonical owned directory');
  }

  return canonical;
}
