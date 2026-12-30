import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  mkdtempDisposableSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  realpathSync,
  writeFileSync,
} from 'node:fs';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { once } from 'node:events';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import { quantileSorted } from '../../app/stats.mjs';

const here = import.meta.dirname;
const { values: args } = parseArgs({
  options: {
    host: { type: 'string' },
    plugin: { type: 'string' },
    label: { type: 'string' },
    header: { type: 'boolean', default: false },
    trials: { type: 'string', default: '2' },
    repeats: { type: 'string', default: '24' },
    out: { type: 'string' },
  },
});
if (process.platform !== 'darwin' || !args.host || !args.plugin || !args.label?.match(/^[\w-]+$/)) {
  throw new Error(
    'On macOS: node bench/table/selection-native/run.mjs --host <checkout> --plugin <checkout> --label <name> [--header]',
  );
}
const trials = Number(args.trials);
const repeats = Number(args.repeats);
if (
  !Number.isInteger(trials) ||
  trials < 1 ||
  trials > 4 ||
  !Number.isInteger(repeats) ||
  repeats < 8 ||
  repeats > 36
) {
  throw new Error('Keep this probe short: 1–4 trials of 8–36 repeats');
}
const host = path.resolve(args.host);
const plugin = path.resolve(args.plugin, 'ui');
const out = path.resolve(args.out ?? path.join(here, '../results/selection-native'), args.label);
using stage = mkdtempDisposableSync(path.join(tmpdir(), 'ov-selection-native-'));
const scratch = realpathSync(stage.path);
const dist = path.join(scratch, 'dist');
const kitDir = path.join(host, 'packages/kit');
const kitDist = path.join(scratch, 'kit');
const corpus = path.join(host, 'bench/table/corpus/pods-table.golden.json');
const runtime = path.join(host, 'packages/omniviewdev-runtime/src');
const swift = path.join(scratch, 'native');
const probe = path.join(here, 'native.swift');
const req = createRequire(path.join(host, 'package.json'));
const load = async (name) => import(pathToFileURL(req.resolve(name)).href);
const digest = (file) => createHash('sha256').update(readFileSync(file)).digest('hex');
const command = (bin, argv, cwd) => execFileSync(bin, argv, { cwd, encoding: 'utf8' }).trim();
const commit = (checkout) => command('git', ['rev-parse', 'HEAD'], checkout);
mkdirSync(out, { recursive: true });

execFileSync(process.execPath, ['node_modules/vite/bin/vite.js', 'build'], {
  cwd: kitDir,
  env: {
    ...process.env,
    OMNIVIEW_BUILD_OUTPUT_DIRECTORY: kitDist,
    OMNIVIEW_VITE_CACHE_DIRECTORY: path.join(scratch, 'kit-cache'),
  },
  stdio: 'inherit',
});
execFileSync('swiftc', ['-O', probe, '-o', swift], { stdio: 'inherit' });

const { build } = await load('vite');
const { default: react } = await load('@vitejs/plugin-react');
const roots = { fixture: here, plugin, host };
const inputs = {};
const alias = [
  { find: '#host', replacement: path.join(host, 'ui-next') },
  { find: '#host-runtime', replacement: runtime },
  { find: '#kube', replacement: path.join(plugin, 'src') },
  { find: '#corpus', replacement: corpus },
  { find: '@omniviewdev/kit/styles.css', replacement: path.join(kitDist, 'styles.css') },
  { find: /^@omniviewdev\/kit$/, replacement: path.join(kitDist, 'index.js') },
  { find: /^@omniviewdev\/runtime\/ui\/v2$/, replacement: path.join(here, 'source.ts') },
  { find: /^@omniviewdev\/runtime$/, replacement: path.join(runtime, 'index.ts') },
  { find: /^@wailsio\/runtime$/, replacement: path.join(host, 'ui-next/wails-runtime.mock.mjs') },
  ...Object.entries({
    api: 'api',
    models: 'models',
    runtime: 'runtime',
    'ui/extensions/v2': 'ui/extensions/v2',
    'internal/extensions-v2': 'ui/extensions/wire',
  }).map(([specifier, source]) => ({
    find: `@omniviewdev/runtime/${specifier}`,
    replacement: path.join(runtime, `${source}.ts`),
  })),
  ...Object.entries({
    react: 'react',
    'react-dom': 'react-dom',
    '@tanstack/react-query': '@tanstack/react-query',
  }).map(([name, folder]) => ({
    find: name,
    replacement: path.join(host, 'node_modules', folder),
  })),
];

await build({
  configFile: false,
  root: here,
  base: './',
  cacheDir: path.join(scratch, 'vite-cache'),
  resolve: { alias },
  plugins: [
    react({
      include: [here, path.join(host, 'ui-next'), runtime, path.join(plugin, 'src')].map((root) =>
        path.join(root, '**/*.{ts,tsx}'),
      ),
      babel: { plugins: [['babel-plugin-react-compiler', { target: '19' }]] },
    }),
    {
      name: 'selection-native-inputs',
      moduleParsed({ id }) {
        if (
          !path.isAbsolute(id) ||
          id.includes('?') ||
          id.includes('/node_modules/') ||
          id.startsWith(`${scratch}/`)
        )
          return;
        for (const [name, root] of Object.entries(roots)) {
          if (!id.startsWith(`${root}/`)) continue;
          inputs[`${name}/${path.relative(root, id)}`] = digest(id);
          break;
        }
      },
    },
  ],
  build: {
    outDir: dist,
    emptyOutDir: true,
    minify: 'esbuild',
    sourcemap: false,
    reportCompressedSize: false,
  },
});

const types = {
  '.html': 'text/html',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.woff2': 'font/woff2',
};
const server = createServer((request, response) => {
  const url = new URL(request.url, 'http://127.0.0.1');
  const filename = path.join(dist, url.pathname === '/' ? 'index.html' : url.pathname);
  if (!filename.startsWith(`${dist}/`)) {
    response.writeHead(404).end();
    return;
  }
  try {
    const body = readFileSync(filename);
    response
      .writeHead(200, {
        'Content-Type': types[path.extname(filename)] ?? 'application/octet-stream',
      })
      .end(body);
  } catch {
    response.writeHead(404).end();
  }
});
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const url = `http://127.0.0.1:${server.address().port}/?header=${Number(args.header)}&repeats=${repeats}`;
const nativeTrial = async () => {
  const process = spawn(swift, [url], { stdio: ['ignore', 'pipe', 'inherit'] });
  process.stdout.setEncoding('utf8');
  let raw = '';
  process.stdout.on('data', (data) => {
    raw += data;
  });
  const [code] = await once(process, 'close');
  if (code !== 0) throw new Error(`WKWebView process exited ${code}`);
  const result = JSON.parse(raw);
  if (result.error)
    throw new Error([result.error, result.stack, result.text].filter(Boolean).join('\n'));
  return result;
};

const results = [];
try {
  for (let i = 0; i < trials; i += 1) {
    const result = await nativeTrial();
    results.push(result);
    writeFileSync(path.join(out, `trial-${i + 1}.json`), JSON.stringify(result, null, 2) + '\n');
  }
} finally {
  server.close();
}

const metadata = {
  label: args.label,
  capturedAt: new Date().toISOString(),
  host: commit(host),
  plugin: commit(plugin),
  node: process.version,
  os: command('sw_vers', []),
  model: command('sysctl', ['-n', 'hw.model']),
  cpu: command('sysctl', ['-n', 'machdep.cpu.brand_string']),
  corpusSha256: digest(corpus),
  kitSha256: digest(path.join(kitDist, 'index.js')),
  probeSha256: digest(probe),
  runnerSha256: digest(path.join(here, 'run.mjs')),
  inputs,
  assets: Object.fromEntries(
    readdirSync(dist, { recursive: true, withFileTypes: true })
      .filter((file) => file.isFile())
      .map((file) => {
        const asset = path.join(file.parentPath, file.name);
        return [path.relative(dist, asset), digest(asset)];
      }),
  ),
};
const stats = (values) => {
  const sorted = values.toSorted((a, b) => a - b);
  return {
    n: sorted.length,
    p50: quantileSorted(sorted, 0.5),
    p95: quantileSorted(sorted, 0.95),
    max: sorted.at(-1),
  };
};
const samples = results.flatMap((result) => result.samples);
const summary = Object.fromEntries(
  [...new Set(samples.map((sample) => sample.kind))].map((kind) => {
    const own = samples.filter((sample) => sample.kind === kind);
    return [
      kind,
      Object.fromEntries(
        ['dispatchMs', 'wallMs', 'frameWorkMs', 'target', 'validTarget', 'rowKey', 'domRows'].map(
          (key) => [key, stats(own.map((sample) => sample[key]))],
        ),
      ),
    ];
  }),
);
writeFileSync(
  path.join(out, 'summary.json'),
  JSON.stringify({ metadata, summary }, null, 2) + '\n',
);
console.log(out);
console.table(
  Object.fromEntries(
    Object.entries(summary).map(([kind, result]) => [
      kind,
      {
        n: result.wallMs.n,
        wallP50: result.wallMs.p50,
        wallP95: result.wallMs.p95,
        frameWorkP95: result.frameWorkMs.p95,
        targetMax: result.target.max,
        rowKeyP95: result.rowKey.p95,
        domRowsMax: result.domRows.max,
      },
    ]),
  ),
);
