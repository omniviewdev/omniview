// The steps of `task dev:native-next` that a Taskfile line does not hold (docs/development-native-next.md): the guard on the data directory, the install of
// plugins and of the app into it, and the launch. Its input is the environment the task sets, never the caller's own data.
//
//   node scripts/native-next.mjs guard|install|launch      NATIVE_NEXT_{DATA_DIR,NAME,PLUGIN_DIRS,KUBECONFIG,CLEAN} and NATIVE_NEXT_APP (the built .app)
//
// Layout of DATA_DIR: Omniview.app (a copy, with its own bundle id so WebKit's store is not the installed app's), home/ (the HOME the app runs under, holding the
// kubeconfig link and the channel's state root `.omniview-feature-ui-next/plugins/<id>`), app.log. DATA_DIR is marked, and CLEAN removes only a marked one.
import { execFileSync, spawn } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, openSync, readFileSync, readdirSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const MARK = '.native-next';
const CHANNEL = 'feature-ui-next';

// The real application data of this machine: its home, what holds its home, and every state root of a release channel (`~/.omniview*` but the
// development profiles' `~/.omniview-dev`), `~/Library`. Returns why a directory is refused, or undefined.
export function refusal(dataDir, home) {
  const resolve = (p) => {
    const missing = [];
    for (let at = path.resolve(p); ; at = path.dirname(at)) {
      try { return path.join(realpathSync(at), ...missing.reverse()); } catch { missing.push(path.basename(at)); }
      if (at === path.dirname(at)) return path.resolve(p);
    }
  };
  const data = resolve(dataDir);
  const real = resolve(home);
  const rel = path.relative(real, data);
  if (rel === '' || !rel.startsWith('..')) {
    const first = rel.split(path.sep)[0];
    if (rel === '' || first === 'Library' || (/^\.omniview/i.test(first) && first !== '.omniview-dev')) return `${data} is the real application data (${path.join(real, first)}): choose another DATA_DIR`;
  } else if (path.relative(data, real).startsWith('..') === false) return `${data} holds the real home ${real}: choose another DATA_DIR`;
  return undefined;
}

const env = (name) => process.env[`NATIVE_NEXT_${name}`] ?? '';
const run = (...argv) => execFileSync(argv[0], argv.slice(1), { stdio: 'inherit' });
const dataDir = path.resolve(env('DATA_DIR'));
const stateRoot = path.join(dataDir, 'home', `.omniview-${CHANNEL}`);

const guard = () => {
  const why = refusal(dataDir, os.userInfo().homedir);
  if (why) throw new Error(why);
  if (env('CLEAN') === 'true' && existsSync(dataDir)) {
    if (!existsSync(path.join(dataDir, MARK))) throw new Error(`${dataDir} exists and is not a native-next directory (no ${MARK}): not removing it`);
    rmSync(dataDir, { recursive: true, force: true });
  }
  if (existsSync(dataDir) && readdirSync(dataDir).length > 0 && !existsSync(path.join(dataDir, MARK))) throw new Error(`${dataDir} is not empty and not a native-next directory (no ${MARK})`);
  mkdirSync(path.join(dataDir, 'home', '.kube'), { recursive: true });
  writeFileSync(path.join(dataDir, MARK), `${env('NAME')}\n`);
};

const install = () => {
  const arch = os.arch() === 'arm64' ? 'arm64' : 'amd64';
  for (const dir of env('PLUGIN_DIRS').split(/[\s,]+/).filter(Boolean).map((p) => path.resolve(p))) {
    const version = /^version:\s*(\S+)/m.exec(readFileSync(path.join(dir, 'plugin.yaml'), 'utf8'))?.[1];
    const id = /^id:\s*(\S+)/m.exec(readFileSync(path.join(dir, 'plugin.yaml'), 'utf8'))?.[1];
    if (!version || !id) throw new Error(`${dir}/plugin.yaml has no id or version`);
    execFileSync(path.join(dir, 'hack/package.sh'), [version, `darwin_${arch}`], { cwd: dir, stdio: 'inherit' });
    const target = path.join(stateRoot, 'plugins', id);
    rmSync(target, { recursive: true, force: true });
    mkdirSync(target, { recursive: true });
    run('tar', '-xzf', path.join(dir, 'dist', `${id}-darwin_${arch}.tar.gz`), '-C', target);
    console.log(`installed ${id} ${version} into ${target}`);
  }
  const link = path.join(dataDir, 'home', '.kube', 'config');
  rmSync(link, { force: true });
  symlinkSync(path.resolve(env('KUBECONFIG')), link);
  const app = path.join(dataDir, 'Omniview.app');
  rmSync(app, { recursive: true, force: true });
  cpSync(env('APP'), app, { recursive: true, verbatimSymlinks: true });
  run('/usr/libexec/PlistBuddy', '-c', `Set :CFBundleIdentifier dev.omniview.native-next.${env('NAME')}`, path.join(app, 'Contents/Info.plist'));
  run('codesign', '--force', '--deep', '--sign', '-', app);
};

const launch = () => {
  const home = path.join(dataDir, 'home');
  console.log(`launching ${dataDir}/Omniview.app (HOME=${home}, log ${dataDir}/app.log); quit the app to end`);
  const log = openSync(path.join(dataDir, 'app.log'), 'a');
  const child = spawn(path.join(dataDir, 'Omniview.app/Contents/MacOS/Omniview'), [], {
    stdio: ['ignore', log, log],
    env: { ...process.env, HOME: home, OMNIVIEW_CHANNEL: CHANNEL, KUBECONFIG: path.resolve(env('KUBECONFIG')) },
  });
  child.on('exit', (code) => process.exit(code ?? 1));
};

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  try {
    ({ guard, install, launch })[process.argv[2]]();
  } catch (error) {
    console.error(`native-next: ${error.message}`);
    process.exit(1);
  }
}
