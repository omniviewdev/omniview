import { existsSync, lstatSync, mkdirSync, readdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import ts from 'typescript';
import type { ViteDevServer } from 'vite';
import { parse, stringify } from 'yaml';
import { slashed } from '../paths';
import { equal, inside, type Data, type Watch } from './data';
import { StaticGraph } from './static';

/*
 * A view file written in TypeScript (`src/views/<name>.view.ts`) is written out as `views/<name>.yaml` beside
 * `plugin.yaml`, which is the one format that anything reads. The module is read as data by the reader of the extension
 * descriptor: nothing of the author's runs.
 */

const folder = 'src/views';
const suffix = '.view.ts';
/** The first words of a written file. A YAML without them is the author's own, which is never written over. */
const written = '# Written from ';
const headerEnd = '. Change that file, not this one.';

/** The clean settings that the reader resolves imports with: a view imports by relative path or a package's name. */
const resolution: ts.CompilerOptions = { module: ts.ModuleKind.ESNext, moduleResolution: ts.ModuleResolutionKind.Bundler };

function refuse(message: string): never {
  throw new Error(`Omniview views: ${message}`);
}

type Output = { readonly file: string; readonly name: string; readonly source: string; readonly text: string; readonly data: Data };

function sources(root: string): string[] {
  const dir = path.join(root, folder);
  return existsSync(dir) ? readdirSync(dir).filter(name => name.endsWith(suffix)).sort().map(name => path.join(dir, name)) : [];
}

/** A file is an orphan where its first line names a source of this project that is gone: after a rename, say. */
function holdOrphans(root: string, plugin: string): void {
  const dir = path.join(plugin, 'views');
  if (!existsSync(dir)) {
    return;
  }

  for (const name of readdirSync(dir)) {
    const file = path.join(dir, name);
    if (!/\.ya?ml$/u.test(name) || !lstatSync(file).isFile()) {
      continue;
    }

    const first = readFileSync(file, 'utf8').split(/\r?\n/u, 1)[0];
    if (!first.startsWith(written) || !first.endsWith(headerEnd)) {
      continue;
    }

    const source = path.resolve(plugin, first.slice(written.length, -headerEnd.length));
    if (inside(path.join(root, folder), source) && !existsSync(source)) {
      refuse(`views/${name} was written from ${slashed(path.relative(plugin, source))}, which is gone: delete it, and take it out of views.files in plugin.yaml`);
    }
  }
}

function read(graph: StaticGraph, plugin: string, file: string): Output {
  const source = slashed(path.relative(plugin, file));
  const name = `views/${path.basename(file, suffix)}.yaml`;
  let view;
  try {
    view = graph.view(file);
  } catch (error) {
    const message = error instanceof Error ? error.message.replace(/^Omniview extensions v2: /u, '') : String(error);
    refuse(`${source}: ${message}`);
  }

  // The members in the order that a view file is read in.
  const { provider, type, representations, sections } = view;
  const data = JSON.parse(JSON.stringify({ format: 'omniview.view/v1', kind: 'detail', provider, type, representations, sections })) as Data;
  // The quoting of YAML 1.1, under which `yes` and a date are not text: every text stays a text to every reader.
  const text = `${written}${source}${headerEnd}\n${stringify(data, { version: '1.1', lineWidth: 0 })}`;
  return { file: path.join(plugin, name), name, source, text, data };
}

/** Whether the file on disk says what the source says now, whatever a formatter or a checkout did to its text. */
function current({ file, name, source, text, data }: Output): boolean {
  if (!existsSync(file)) {
    return false;
  }

  if (!lstatSync(file).isFile()) {
    refuse(`${name}: expected a regular file`);
  }

  const held = readFileSync(file, 'utf8');
  if (!held.startsWith(written)) {
    refuse(`${name} is written by hand and ${source} would replace it: delete one of the two`);
  }

  if (held.split(/\r?\n/u, 1)[0] !== text.slice(0, text.indexOf('\n'))) {
    return false;
  }

  try {
    return equal(parse(held, { version: '1.1' }) as Data, data);
  } catch {
    return false;
  }
}

/**
 * Write out the views of a UI project. `check` writes nothing and fails where a file is behind its source: it is what a
 * check of the committed files asks. `watch` is told of every module that was read.
 */
export function writeViews(projectRoot: string, check: boolean, watch: Watch): void {
  const root = realpathSync(projectRoot);
  const plugin = path.dirname(root);
  holdOrphans(root, plugin);
  const files = sources(root);
  if (!files.length) {
    return;
  }

  const manifest = path.join(plugin, 'plugin.yaml');
  watch(manifest);
  const listed = (parse(readFileSync(manifest, 'utf8'), { uniqueKeys: true }) as { views?: { files?: unknown } } | null)?.views?.files;
  const graph = new StaticGraph(root, resolution, watch);
  // All are read before one is written, so that a mistake in one leaves every file as it was.
  const outputs = files.map(file => read(graph, plugin, file));
  for (const output of outputs) {
    if (!Array.isArray(listed) || !listed.includes(output.name)) {
      refuse(`plugin.yaml: add ${output.name} to views.files, for ${output.source}`);
    }
  }

  const behind = outputs.filter(output => !current(output));
  if (check && behind.length) {
    refuse(behind.map(output => `${output.name} is behind ${output.source}`).join('; ') + ': run pnpm run build');
  }

  for (const { file, text } of behind) {
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, text);
  }
}

/**
 * Keep the views written while a dev server runs: a change of a view, of what one reads or of `plugin.yaml` writes them
 * again, and a mistake is said at each.
 */
export function watchViews(server: ViteDevServer): void {
  const root = realpathSync(server.config.root);
  // The watcher names a file as the server's root is written, which may be through a link.
  const dirs = [path.join(server.config.root, folder), path.join(root, folder)];
  const read = new Set<string>();
  const run = (): void => {
    try {
      writeViews(root, false, file => {
        read.add(path.resolve(file));
        server.watcher.add(file);
      });
    } catch (error) {
      server.config.logger.error(`[omniview] ${error instanceof Error ? error.message : String(error)}`, { timestamp: true });
    }
  };

  server.watcher.on('all', (_event, file) => {
    if (dirs.some(dir => inside(dir, file)) || read.has(existsSync(file) ? realpathSync(file) : path.resolve(file))) {
      run();
    }
  });
  run();
}
