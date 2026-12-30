import { createHash, randomUUID } from 'node:crypto';
import { readFile, realpath, rename, unlink, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { normalizePath, type Plugin, type ResolvedConfig } from 'vite';

function digest(input: string | Buffer) {
  return createHash('sha256').update(input).digest('hex');
}

// The host uses static Babel options in vite.config.ts, without babelrc or configFile.
// The managed install checks the locked dependency tree before starting Vite.
async function fingerprint(config: ResolvedConfig, owned: string) {
  if (
    !config.configFile ||
    config.command !== 'serve' ||
    config.isProduction ||
    config.isWorker ||
    config.server.hmr === false ||
    ('bundledDev' in config.experimental && config.experimental.bundledDev) ||
    config.plugins.some((p) => p.api?.reactBabel) ||
    config.cacheDir !== normalizePath(path.join(owned, 'node_modules', '.vite'))
  )
    return;
  const files = new Set([
    config.configFile,
    ...config.configFileDependencies,
    path.join(path.dirname(config.configFile), 'pnpm-lock.yaml'),
  ]);
  try {
    if ((await realpath(owned)) !== owned) return;
    const inputs = await Promise.all(
      [...files].sort().map(async (file) => [file, digest(await readFile(file))]),
    );
    return digest(
      JSON.stringify([
        1,
        inputs,
        config.root,
        config.mode,
        process.version,
        process.env.NODE_ENV,
        process.env.BABEL_ENV,
      ]),
    );
  } catch {
    // Missing compiler inputs make reuse unsafe, not a reason to stop serving.
    return;
  }
}

// One slot per module in the supervisor's existing private Vite cache. Bind the
// checksum to both inputs and output so a torn or stale entry is just a miss.
async function lookup(file: string, key: string) {
  try {
    const entry = await readFile(file, 'utf8');
    const body = entry.slice(64);
    if (entry.slice(0, 64) !== digest(key + body)) return;
    const result = JSON.parse(body);
    if (typeof result?.code === 'string' && result.map?.version === 3) return result;
  } catch {
    return;
  }
}

async function store(file: string, key: string, result: object) {
  const temp = `${file}.${randomUUID()}`;
  try {
    const body = JSON.stringify(result);
    await writeFile(temp, digest(key + body) + body, { flag: 'wx', mode: 0o600 });
    await rename(temp, file);
  } catch {
    // A failed cache write must never replace a successful compiler result.
    await unlink(temp).catch(() => {});
  }
}

// Cache only plugin-react's pre-transform, including its Refresh wrapper and
// original map. Vite still resolves imports, timestamps, and HMR on every load.
export function cacheHostReact(plugins: Plugin[], owned: string | undefined): Plugin[] {
  if (!owned) return plugins;
  const hook = plugins.find((plugin) => plugin.name === 'vite:react-babel')?.transform;
  if (!hook || typeof hook === 'function') return plugins;
  const transform = hook.handler;
  let prefix: string | undefined;
  let root: string;
  hook.handler = async function (code, id, options) {
    if (
      !prefix ||
      options?.ssr ||
      this.environment.name !== 'client' ||
      !id.startsWith(root) ||
      !/^[^?\0]+\.tsx?$/.test(id) ||
      code.includes('sourceMappingURL')
    ) {
      return transform.call(this, code, id, options);
    }
    const slot = digest(id);
    const file = path.join(owned, `react-${slot}`);
    const key = prefix + slot + digest(code);
    const cached = await lookup(file, key);
    if (cached) return cached;
    const result = await transform.call(this, code, id, options);
    if (result && typeof result === 'object' && result.code && result.map)
      await store(file, key, result);
    return result;
  };
  return [
    ...plugins,
    {
      name: 'managed-host-react-cache',
      async configResolved(config) {
        root = `${config.root}/`;
        prefix = await fingerprint(config, owned);
      },
    },
  ];
}
