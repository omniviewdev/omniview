// Copies the host's contract index into the built package, as `dist/contract/{index.json,snapshots/}`: the revision that each thing a plugin's UI uses came in at, which the packager of
// `@omniviewdev/vite-plugin` reads of the runtime a project resolves. The index has one committed copy, in `backend/internal/contractindex/`.
//
// The copy also says which app it is, so that a plugin can be checked against it with nothing else: the release in `index.json`, `app.json`, and in `sdk/` the contract index of the plugin SDK that the app is built with, laid
// out as that module has it (`ov plugin verify --host dist/contract --host-sdk dist/contract/sdk`). Go is asked for the last two. Without it they are left out, and the publish workflow refuses such a package.
//
// The release is the one in OMNIVIEW_RUNTIME_VERSION, which only the publish workflow sets. A build from a checkout is of no release (`dev`), whatever `package.json` says, and compares itself as such an app does.
import { execFileSync } from 'node:child_process';
import {
  cpSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import path from 'node:path';

const repository = path.resolve(import.meta.dirname, '../../..');
const hostIndex = path.join(repository, 'backend/internal/contractindex');
const sdkModule = 'github.com/omniviewdev/plugin-sdk';
const versionPackage = 'github.com/omniviewdev/omniview/internal/version';
/** The release of a build that is of none. */
const unreleased = 'dev';

export interface App {
  /** The version of this package as published, or `dev`. */
  version: string;
  /** The release that an app built from this source compares itself as with a plugin's `min_ide_version`. */
  comparesAs: string;
  /** The version of the plugin SDK that it is built with. */
  sdk: string;
}

// A module proxy that never answers ends in the warning below and does not hold the build.
const go = (...args: string[]): string =>
  execFileSync('go', args, {
    cwd: repository,
    encoding: 'utf8',
    env: { ...process.env, GOWORK: 'off' },
    stdio: ['ignore', 'pipe', 'pipe'],
    timeout: 300_000,
  }).trim();

// The module cache is read only: what is copied out of it is written anew, so that the next build can remove it.
function copyFile(from: string, to: string): void {
  mkdirSync(path.dirname(to), { recursive: true });
  writeFileSync(to, readFileSync(from));
}

function askGo(version: string): { app: App; sdk: string } | undefined {
  try {
    const module = JSON.parse(go('mod', 'download', '-json', sdkModule)) as {
      Version: string;
      Dir: string;
    };
    const stamp =
      version === unreleased
        ? []
        : [
            `-ldflags=-X ${versionPackage}.Version=${version} -X ${versionPackage}.Development=false`,
          ];
    const comparesAs = go('run', ...stamp, './scripts/appinfo');
    return { app: { version, comparesAs, sdk: module.Version }, sdk: module.Dir };
  } catch (error) {
    console.warn(
      `contract: Go cannot say which app this is, so app.json and sdk/ are left out. ${error instanceof Error ? error.message : String(error)}`,
    );
    return undefined;
  }
}

/** Writes the contract of the app into `to`, as the release `version`. Nothing is returned when Go could not say which app it is. */
export function copyContract(to: string, version: string = unreleased): App | undefined {
  // It goes on a command line of Go.
  if (!/^[0-9A-Za-z.+-]+$/.test(version)) {
    throw new Error(`contract: "${version}" is no version`);
  }

  rmSync(to, { recursive: true, force: true });
  cpSync(path.join(hostIndex, 'snapshots'), path.join(to, 'snapshots'), { recursive: true });
  const index = JSON.parse(readFileSync(path.join(hostIndex, 'index.json'), 'utf8')) as {
    build: { version: string };
  };
  index.build.version = version;
  writeFileSync(path.join(to, 'index.json'), `${JSON.stringify(index, null, 2)}\n`);

  const said = askGo(version);
  if (!said) {
    return undefined;
  }

  const from = path.join(said.sdk, 'pkg/contract'),
    into = path.join(to, 'sdk/pkg/contract');
  copyFile(path.join(from, 'index.json'), path.join(into, 'index.json'));
  for (const name of readdirSync(path.join(from, 'snapshots'))) {
    copyFile(path.join(from, 'snapshots', name), path.join(into, 'snapshots', name));
  }

  writeFileSync(path.join(to, 'app.json'), `${JSON.stringify(said.app, null, 2)}\n`);
  return said.app;
}

// Node names the module by its real path, whatever link it was started by.
if (process.argv[1] && realpathSync(process.argv[1]) === import.meta.filename) {
  const output = path.resolve(
    import.meta.dirname,
    '..',
    process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist',
  );
  copyContract(path.join(output, 'contract'), process.env.OMNIVIEW_RUNTIME_VERSION || undefined);
}
