// The steps of `task dev:native-next` that a Taskfile line does not hold (docs/development-workspaces.md): the guard on the data directory, the install of
// plugins and of the app into it, and the launch. Its input is the environment the task sets, never the caller's own data.
//
//   node scripts/native-next.mjs guard|install|launch      NATIVE_NEXT_{DATA_DIR,NAME,PLUGIN_DIRS,KUBECONFIG,CLEAN} and NATIVE_NEXT_APP (the built .app)
//
// Layout of DATA_DIR: Omniview.app (a copy, with its own bundle id so WebKit's store is not the installed app's), home/ (the HOME the app runs under, holding the
// kubeconfig link and the channel's state root `.omniview-<channel>/plugins/<id>`), app.log. DATA_DIR is marked, and CLEAN removes only a marked one.
import { execFileSync, spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  cpSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  readdirSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const MARK = '.native-next';
// The app's own channel grammar (internal/releasechannel/channel.go): a feature channel is `feature-[a-z][a-z0-9-]{0,30}[a-z0-9]`.
const FEATURE = /^feature-[a-z][a-z0-9-]{0,30}[a-z0-9]$/;

// The channel of one NAME, which is the app's single-instance identity (`com.omniview.<channel>`) and the name of its state root (`~/.omniview-<channel>`): the
// installed app and every other NAME hold other channels, so they run side by side. A name that is not a valid slug, or is long, gets a hash so two names never meet.
export function channelFor(name, override = '') {
  if (override) {
    if (!FEATURE.test(override))
      throw new Error(
        `CHANNEL ${override} is not a feature channel (feature-<slug>, 2 to 32 of [a-z0-9-] after "feature-")`,
      );
    return override;
  }
  const slug = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-|-$/g, '');
  const plain = `feature-nn-${slug}`;
  if (slug === name && FEATURE.test(plain)) return plain;
  return `feature-nnh-${slug.slice(0, 18).replace(/-$/, '')}-${createHash('sha1').update(name).digest('hex').slice(0, 8)}`;
}

// The real application data of this machine: its home, what holds its home, and every state root of a release channel (`~/.omniview*` but the
// development profiles' `~/.omniview-dev`), `~/Library`. Returns why a directory is refused, or undefined.
export function refusal(dataDir, home) {
  const resolve = (p) => {
    const missing = [];
    for (let at = path.resolve(p); ; at = path.dirname(at)) {
      try {
        return path.join(realpathSync(at), ...missing.reverse());
      } catch {
        missing.push(path.basename(at));
      }
      if (at === path.dirname(at)) return path.resolve(p);
    }
  };
  const data = resolve(dataDir);
  const real = resolve(home);
  // `..cache` is a name inside the home, not its parent: only the `..` component escapes.
  const inside = (parent, child) => {
    const r = path.relative(parent, child);
    return r === '' || !(r === '..' || r.startsWith(`..${path.sep}`) || path.isAbsolute(r));
  };
  if (inside(real, data)) {
    const first = path.relative(real, data).split(path.sep)[0];
    // macOS volumes fold case: `.OMNIVIEW-DEV` is `.omniview-dev`, and `LIBRARY` is `Library`; only the exact development name is allowed.
    if (
      first === '' ||
      first.toLowerCase() === 'library' ||
      (/^\.omniview/i.test(first) && first !== '.omniview-dev')
    )
      return `${data} is the real application data (${path.join(real, first)}): choose another DATA_DIR`;
  } else if (inside(data, real))
    return `${data} holds the real home ${real}: choose another DATA_DIR`;
  return undefined;
}

const env = (name) => process.env[`NATIVE_NEXT_${name}`] ?? '';
const run = (...argv) => execFileSync(argv[0], argv.slice(1), { stdio: 'inherit' });
const dataDir = path.resolve(env('DATA_DIR'));
const channel = () => channelFor(env('NAME'), env('CHANNEL'));
const stateRoot = () => path.join(dataDir, 'home', `.omniview-${channel()}`);

// Before any build: refuses real application data, and, for a directory that exists, one this task did not make (CLEAN does not widen that). Removes nothing.
export function guard(dir, home, clean) {
  const why = refusal(dir, home);
  if (why) throw new Error(why);
  if (!existsSync(dir) || existsSync(path.join(dir, MARK))) return;
  if (clean)
    throw new Error(
      `${dir} exists and is not a native-next directory (no ${MARK}): not removing it`,
    );
  if (readdirSync(dir).length > 0)
    throw new Error(`${dir} is not empty and not a native-next directory (no ${MARK})`);
}

const prepare = () => {
  if (env('CLEAN') === 'true') rmSync(dataDir, { recursive: true, force: true });
  mkdirSync(path.join(dataDir, 'home', '.kube'), { recursive: true });
  writeFileSync(path.join(dataDir, MARK), `${env('NAME')}\n`);
};

// Everything that can fail is built first; DATA_DIR is only touched (and cleaned) once the builds, the bundle and every plugin archive exist.
const install = () => {
  const arch = os.arch() === 'arm64' ? 'arm64' : 'amd64';
  const plugins = env('PLUGIN_DIRS')
    .split(/[\s,]+/)
    .filter(Boolean)
    .map((p) => {
      const dir = path.resolve(p);
      const yaml = readFileSync(path.join(dir, 'plugin.yaml'), 'utf8');
      const version = /^version:\s*(\S+)/m.exec(yaml)?.[1];
      const id = /^id:\s*(\S+)/m.exec(yaml)?.[1];
      if (!version || !id) throw new Error(`${dir}/plugin.yaml has no id or version`);
      execFileSync(path.join(dir, 'hack/package.sh'), [version, `darwin_${arch}`], {
        cwd: dir,
        stdio: 'inherit',
      });
      return { id, version, archive: path.join(dir, 'dist', `${id}-darwin_${arch}.tar.gz`) };
    });
  prepare();
  for (const { id, version, archive } of plugins) {
    const target = path.join(stateRoot(), 'plugins', id);
    rmSync(target, { recursive: true, force: true });
    mkdirSync(target, { recursive: true });
    run('tar', '-xzf', archive, '-C', target);
    console.log(`installed ${id} ${version} into ${target}`);
  }
  const link = path.join(dataDir, 'home', '.kube', 'config');
  rmSync(link, { force: true });
  symlinkSync(path.resolve(env('KUBECONFIG')), link);
  const app = path.join(dataDir, 'Omniview.app');
  rmSync(app, { recursive: true, force: true });
  cpSync(env('APP'), app, { recursive: true, verbatimSymlinks: true });
  run(
    '/usr/libexec/PlistBuddy',
    '-c',
    `Set :CFBundleIdentifier dev.omniview.native-next.${env('NAME')}`,
    path.join(app, 'Contents/Info.plist'),
  );
  run('codesign', '--force', '--deep', '--sign', '-', app);
};

const launch = () => {
  const home = path.join(dataDir, 'home');
  console.log(
    `launching ${dataDir}/Omniview.app (HOME=${home}, channel ${channel()}, log ${dataDir}/app.log); quit the app to end`,
  );
  const log = openSync(path.join(dataDir, 'app.log'), 'a');
  const child = spawn(path.join(dataDir, 'Omniview.app/Contents/MacOS/Omniview'), [], {
    stdio: ['ignore', log, log],
    env: {
      ...process.env,
      HOME: home,
      OMNIVIEW_CHANNEL: channel(),
      NATIVE_NEXT_LAUNCH_CHANNEL: channel(),
      KUBECONFIG: path.resolve(env('KUBECONFIG')),
    },
  });
  child.on('error', (error) => {
    console.error(`native-next: ${error.message}`);
    process.exit(1);
  });
  child.on('exit', (code) => {
    if (code === 73) {
      console.error(
        `native-next: channel ${channel()} is already running; quit it or choose a different NAME and channel`,
      );
    } else if (code !== 0) {
      console.error(`native-next: ${channel()} exited unsuccessfully; see ${dataDir}/app.log`);
    }
    process.exit(code ?? 1);
  });
};

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    ({
      guard: () => {
        channel();
        guard(dataDir, os.userInfo().homedir, env('CLEAN') === 'true');
      },
      install,
      launch,
    })[process.argv[2]]();
  } catch (error) {
    console.error(`native-next: ${error.message}`);
    process.exit(1);
  }
}
