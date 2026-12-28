import assert from 'node:assert/strict';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  statSync,
  symlinkSync,
  utimesSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import ts from 'typescript';
import { createLogger, createServer } from 'vite';
import { parse } from 'yaml';
import { writeViews } from '../src/extensions/viewfiles';
import { omniviewBundleV1 } from '../src/index';
import { compile, packOwnerContract, peerProject, write } from './fixtures/extension-pair';

// A build of a check writes nothing: each test that means a check says so, whatever shell runs them.
delete process.env.CI;
delete process.env.OMNIVIEW_VIEWS;

const base = mkdtempSync(path.join(tmpdir(), 'omniview view files '));
before(() => packOwnerContract(base, '1.4.0', 'original'));
after(() => rmSync(base, { recursive: true, force: true }));

const view = (title: string) => `import { defineView } from '@omniviewdev/runtime/ui/extensions/v2';
import { TYPE } from './shared';

export default defineView({
  type: TYPE,
  sections: [
    { id: 'spec', kind: 'facts', title: '${title}', rows: [
      { id: 'on', label: 'yes', value: '/spec/on', cell: 'status', roles: { True: 'healthy', '2024-01-01': 'info' } },
    ] },
  ],
});
`;

let count = 0;
/** A plugin folder with a UI project that has one view. */
function project(files: readonly string[] = ['views/pools.yaml']) {
  const plugin = path.join(base, `plugin-${count++}`),
    root = path.join(plugin, 'ui');
  mkdirSync(path.join(root, 'src/views'), { recursive: true });
  writeFileSync(
    path.join(plugin, 'plugin.yaml'),
    `id: example\ncapabilities: [ui, views]\nviews:\n  files: [${files.join(', ')}]\n`,
  );
  writeFileSync(
    path.join(root, 'src/views/shared.ts'),
    `export const TYPE = 'example:apps.example.com/pools';\n`,
  );
  const source = path.join(root, 'src/views/pools.view.ts');
  writeFileSync(source, view('Spec'));
  return { plugin, root, source, yaml: path.join(plugin, 'views/pools.yaml') };
}

const run = (root: string, check = false) => writeViews(root, check, () => {});

test('a view is written beside plugin.yaml, and every text of it is read as a text', () => {
  const { root, yaml } = project();
  run(root);
  const text = readFileSync(yaml, 'utf8');
  assert.equal(
    text.split('\n')[0],
    '# Written from ui/src/views/pools.view.ts. Change that file, not this one.',
  );
  // YAML 1.1 reads an unquoted `yes` as a boolean and a date as a time.
  for (const version of ['1.1', '1.2'] as const) {
    const data = parse(text, { version });
    assert.deepEqual(
      [data.format, data.kind, data.type],
      ['omniview.view/v1', 'detail', 'example:apps.example.com/pools'],
    );
    assert.equal(data.sections[0].rows[0].label, 'yes');
    assert.deepEqual(data.sections[0].rows[0].roles, { True: 'healthy', '2024-01-01': 'info' });
  }
});

test('a file that says what its source says is left alone, whatever its text looks like', () => {
  const { root, yaml } = project();
  run(root);
  const reformatted = readFileSync(yaml, 'utf8').replaceAll('"', "'").replaceAll('\n', '\r\n');
  writeFileSync(yaml, reformatted);
  const old = new Date(2000, 0, 1);
  utimesSync(yaml, old, old);
  run(root, true);
  run(root);
  assert.equal(statSync(yaml).mtime.getTime(), old.getTime());
});

test('a check writes nothing and fails where a file is behind its source or not there', () => {
  const { root, source, yaml } = project();
  assert.throws(
    () => run(root, true),
    /views\/pools\.yaml is not written yet from ui\/src\/views\/pools\.view\.ts: run pnpm run build without CI/,
  );
  assert.equal(existsSync(yaml), false);
  run(root);
  const held = readFileSync(yaml, 'utf8');
  writeFileSync(source, view('Other'));
  assert.throws(() => run(root, true), /is behind/);
  assert.equal(readFileSync(yaml, 'utf8'), held);
  run(root);
  assert.match(readFileSync(yaml, 'utf8'), /Other/);
});

test('a file written by hand is never written over', () => {
  const { plugin, root, yaml } = project();
  write(path.join(plugin, 'views/pools.yaml'), 'format: omniview.view/v1\n');
  assert.throws(() => run(root), /views\/pools\.yaml is written by hand/);
  assert.equal(readFileSync(yaml, 'utf8'), 'format: omniview.view/v1\n');
});

test('a file that only starts like a written one is a file written by hand', () => {
  const { plugin, root, yaml } = project();
  const taken = '# Written from pools.view.ts once, now kept by hand\nformat: omniview.view/v1\n';
  write(path.join(plugin, 'views/pools.yaml'), taken);
  assert.throws(() => run(root), /views\/pools\.yaml is written by hand/);
  assert.equal(readFileSync(yaml, 'utf8'), taken);
});

test('nothing is written through a link', () => {
  const file = project();
  mkdirSync(path.join(file.plugin, 'views'));
  const target = path.join(file.plugin, 'elsewhere.yaml');
  symlinkSync(target, file.yaml);
  assert.throws(() => run(file.root), /views\/pools\.yaml: expected a regular file/);
  assert.equal(existsSync(target), false);

  const folder = project();
  const other = path.join(folder.plugin, 'other');
  mkdirSync(other);
  symlinkSync(other, path.join(folder.plugin, 'views'));
  assert.throws(() => run(folder.root), /views: expected a folder/);
  assert.equal(existsSync(path.join(other, 'pools.yaml')), false);
});

test('a text that one reader of YAML takes for a number is quoted', () => {
  const { root, source, yaml } = project();
  write(
    source,
    view('Spec').replace(
      "True: 'healthy'",
      "True: 'healthy', '0o17': 'info', '0X1F': 'info', '0B1': 'info', '-.5': 'info'",
    ),
  );
  run(root);
  for (const word of ['0o17', '0X1F', '0B1', '-.5']) {
    assert.ok(readFileSync(yaml, 'utf8').includes(`"${word}": info`), word);
  }
});

test('a file whose source is gone is named and kept', () => {
  const { root, source, yaml } = project();
  run(root);
  rmSync(source);
  assert.throws(
    () => run(root),
    /views\/pools\.yaml was written from ui\/src\/views\/pools\.view\.ts, which is gone: delete it/,
  );
  assert.equal(existsSync(yaml), true);
});

test('a view that plugin.yaml does not list, and one that is not data, are refused before anything is written', () => {
  const unlisted = project(['views/other.yaml']);
  assert.throws(() => run(unlisted.root), /plugin\.yaml: add views\/pools\.yaml to views\.files/);
  assert.equal(existsSync(unlisted.yaml), false);

  const computed = project();
  write(computed.source, view('Spec').replace("title: 'Spec'", "title: 'spec'.toUpperCase()"));
  assert.throws(
    () => run(computed.root),
    /ui\/src\/views\/pools\.view\.ts:7: only text, numbers, lists and constants are read here/,
  );
  assert.equal(existsSync(computed.yaml), false);

  write(computed.source, view('Spec').replace('type: TYPE,', 'type: ({ pools: TYPE }).poool,'));
  assert.throws(() => run(computed.root), /pools\.view\.ts:5: the constant has no such member/);

  write(computed.source, "export const spec = 'Spec';\n");
  assert.throws(() => run(computed.root), /pools\.view\.ts: write export default defineView/);
});

test('a dev server writes a view again when it or what it reads changes, and says a mistake at each save', async () => {
  const { root, source, yaml } = project();
  const errors: string[] = [];
  const customLogger = createLogger('silent');
  customLogger.error = (message) => void errors.push(message);
  const server = await createServer({
    root,
    configFile: false,
    mode: 'development',
    customLogger,
    plugins: [omniviewBundleV1()],
    server: { middlewareMode: true, hmr: false },
  });
  // A watcher that is not ready yet misses a save, so it is made again until it is seen.
  const saving = async (file: string, text: string, seen: () => boolean) => {
    for (let turn = 0; turn === 0 || !seen(); turn++) {
      assert.ok(turn < 500, errors.join('\n'));
      if (turn % 25 === 0) {
        write(file, text);
      }

      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  };
  const says = (part: string) => () => readFileSync(yaml, 'utf8').includes(part);
  try {
    assert.equal(existsSync(yaml), true);
    await saving(source, view('Other'), says('Other'));
    await saving(
      path.join(root, 'src/views/shared.ts'),
      `export const TYPE = 'example:apps.example.com/nodes';\n`,
      says('nodes'),
    );

    const held = readFileSync(yaml, 'utf8');
    for (const title of ['First', 'Second']) {
      const count = errors.length;
      await saving(
        source,
        view(title).replace(`title: '${title}'`, `title: '${title}'.trim()`),
        () => errors.length > count,
      );
    }

    assert.equal(readFileSync(yaml, 'utf8'), held);
  } finally {
    await server.close();
  }
});

test('a dev server of a check writes nothing and says what is behind', async () => {
  const { root, yaml } = project();
  const errors: string[] = [];
  const customLogger = createLogger('silent');
  customLogger.error = (message) => void errors.push(message);
  const warnings: string[] = [];
  customLogger.warn = (message) => void warnings.push(message);
  // A view file anywhere else is read by nothing, and that is said.
  write(path.join(root, 'src/views/deeper/nodes.view.ts'), view('Nodes'));
  process.env.OMNIVIEW_VIEWS = 'check';
  try {
    const server = await createServer({
      root,
      configFile: false,
      mode: 'development',
      customLogger,
      plugins: [omniviewBundleV1()],
      server: { middlewareMode: true, hmr: false },
    });
    await server.close();
  } finally {
    delete process.env.OMNIVIEW_VIEWS;
  }

  assert.equal(existsSync(yaml), false);
  assert.match(errors.join('\n'), /is not written yet/);
  assert.match(warnings.join('\n'), /src\/views\/deeper\/nodes\.view\.ts is not read/);
});

test('a build writes the views of its project, and defineView is nothing that the plugin asks of the app', async () => {
  const root = peerProject(base);
  write(
    path.join(root, '../plugin.yaml'),
    `${readFileSync(path.join(root, '../plugin.yaml'), 'utf8')}\nviews:\n  files: [views/pools.yaml]\n`,
  );
  write(
    path.join(root, 'src/views/shared.ts'),
    `export const TYPE = 'example:apps.example.com/pools';\n`,
  );
  write(path.join(root, 'src/views/pools.view.ts'), view('Spec'));
  await compile(root, () => omniviewBundleV1());

  assert.equal(existsSync(path.join(root, '../views/pools.yaml')), true);
  assert.equal(
    readFileSync(path.join(root, 'package-output/ui-facts.json'), 'utf8').includes('defineView'),
    false,
  );
});

test('the types take what the format takes and refuse what it refuses, of the same samples as the SDK reads', () => {
  // backend/pkg/views gives these samples to the reader of the format.
  const samples = JSON.parse(
    readFileSync(path.join(import.meta.dirname, 'fixtures/view-samples.json'), 'utf8'),
  ) as Record<'good' | 'bad', Record<string, unknown>>;
  const types = path.resolve(
    import.meta.dirname,
    '../../omniviewdev-runtime/src/ui/extensions/viewFile',
  );
  const dir = mkdtempSync(path.join(base, 'types-'));
  const files = new Map<string, string>();
  for (const [kind, list] of Object.entries(samples)) {
    for (const [name, sample] of Object.entries(list)) {
      const file = path.join(dir, `${files.size}.ts`);
      write(
        file,
        `import type { ViewFileV1 } from '${types}';\nexport const sample: ViewFileV1 = ${JSON.stringify(sample)};\n`,
      );
      files.set(file, `${kind}: ${name}`);
    }
  }

  const program = ts.createProgram([...files.keys()], {
    strict: true,
    exactOptionalPropertyTypes: true,
    noEmit: true,
    types: [],
    module: ts.ModuleKind.ESNext,
    moduleResolution: ts.ModuleResolutionKind.Bundler,
  });
  for (const [file, name] of files) {
    const refused = program.getSemanticDiagnostics(program.getSourceFile(file)).length > 0;
    assert.equal(refused, name.startsWith('bad'), name);
  }
});
