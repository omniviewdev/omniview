// Builds the fixture plugin the way a plugin's own repository builds its UI, and writes it as an installed plugin directory (`plugin.yaml`, `assets/`).
//
//   node ui-next/plugins/fixture/build.mjs <plugins-directory>
//
// It is a separate Vite build with its own config, outside the host's bundle: SystemJS output, `assets/entry.js`, the React Compiler (every first-party
// plugin compiles with it, so the bundle imports `react/compiler-runtime`), unhashed chunk names and the CSS folded into the entry, as the five plugin
// repositories do (docs/ui-next/slices/n19-plugin-seam.md, 1.2). What differs is the list of externals: exactly the host's shared list for contract v1
// (`../loader/specifiers.ts`, read here by Node), and a build that imports anything else fails, so a bundle cannot quietly carry its own React.
//
// A plugin written by this build may also have a PROCESS (`writePlugin(root, id, binary)`): the Go program of `./process`, built once by `buildProcess` and installed as `bin/plugin` with the `settings`
// capability, which the SDK serves to every plugin. The seam check uses it to end a plugin's process from outside (scenario n); no plugin of `PLUGINS` has one unless a check asks.
//
// Four plugins come out of it, one per thing the host must handle:
//   fixture-a-ok       the healthy plugin: React and the kit are the host's
//   fixture-b-dup      the negative control: the same plugin with its OWN copy of the kit, whose `useTheme` has no provider and throws
//   fixture-c-old      a bundle of the old shell: it imports the old UI library, which the new shell does not serve, and must be refused unrun
//   fixture-d-missing  a plugin whose `assets/` holds no bundle
// A fifth plugin, `fixture-f-conn` (Seam Connections), is written only on request (`writeConnectionsPlugin`, see below): it has a process of its own, with a `resource` capability and two connections.
// `writeConnectionsPlugin(root, binary, { landing: true })` writes it with a landing (KL2): its bundle is `src/entry-landing.tsx`, the same plugin and the same process with two custom pages that are read in no connection, so that a plugin that declares a landing
// opens at it. It is a variant of the fifth plugin and not a plugin of its own, and the default is the plugin as it was, so that no scenario of the seam that opens `fixture-f-conn` sees a plugin whose open means anything else than what it meant.
// A sixth, `fixture-g-ports` (Seam Ports), is written only on request too (`writePortsPlugin`): its process (`./ports-process`) has the `resource` capability, for the one connection the host needs to start a forward in, and the
// `networker` capability, a real forwarder to a TCP server of its own (`./portforward`), and its page has seven buttons: three that ask the host to forward that port, to stop what was forwarded and to forward the same port again, and four that drive the host's rules of a forward (a thousand asked at once, the stop of all of them, an id of a mebibyte, and an ask made after the action has lapsed) (`src/ports.ts` says what it is).
// A seventh and an eighth, `fixture-x-owner` and `fixture-y-peer`, are the extension pair (`writeExtensionPair`): an owner that places five extension points, and a route-less contributor that binds an offer of each kind to them and has a backend of its own to read, built by the real packager from the sources of
// `packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts`, which the packager's own test builds too. The owner is written as an installed plugin and the contributor as archives, for the seam's phase `extensions`.
import { execFile } from 'node:child_process';
import { chmod, copyFile, mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { gzipSync } from 'node:zlib';
import react from '@vitejs/plugin-react';
import { build, transformWithEsbuild } from 'vite';
import { omniviewBundleV1 } from '../../../packages/omniviewdev-vite-plugin/dist/index.js';
import { foldCssIntoLayer } from '../../../packages/omniviewdev-vite-plugin/src/bundle/css.ts';
import {
  compile,
  OWNER,
  OWNER_CONNECTION,
  ownerProject,
  packOwnerContract,
  PEER,
  peerProject,
} from '../../../packages/omniviewdev-vite-plugin/scripts/fixtures/extension-pair.ts';
import { readDependencies } from '../../../packages/omniviewdev-runtime/src/ui/bundle/imports.ts';
import { SHARED_SPECIFIERS_V1 } from '../loader/specifiers.ts';
import { manifestOf } from './src/manifest.ts';
import { PORTS_ID, PORTS_NAME } from './src/ports.ts';

const here = path.dirname(fileURLToPath(import.meta.url));
const repository = path.resolve(here, '../../..');
const OLD_ENTRY = 'virtual:fixture-old-entry';

// What an old-shell bundle does: it imports the old UI library and acts the moment it is evaluated. The check reads the global to prove the host refused it first.
const OLD_SOURCE = `import { Button } from '@omniviewdev/base-ui';
window.__fixtureOldBundleRan = true;
export const plugin = { Button };
`;

// `rail` is what each plugin's entry in the window's rail says (the build writes it into the bundle, `define` below): its name and its place, so the two plugins that contribute can be told
// apart in the rail and are listed in the order they declare; `tool` is the label of the tool each brings to the bottom panel, so the two are told apart in its strip too.
export const PLUGINS = {
  'fixture-a-ok': {
    variant: 'ok',
    name: 'Seam Fixture',
    rail: { label: 'Seam Fixture', order: 10, tool: 'Streams' },
  },
  'fixture-b-dup': {
    variant: 'duplicate',
    name: 'Seam Fixture Copy',
    rail: { label: 'Seam Fixture Copy', order: 20, tool: 'Streams copy' },
  },
  'fixture-c-old': { variant: 'old', name: 'Seam Fixture Old' },
  'fixture-d-missing': { variant: 'missing', name: 'Seam Fixture Missing' },
};

// The connections plugin is NOT in `PLUGINS`, and `writeAll` does not write it: the seam check installs every plugin of `PLUGINS` in most scenarios and counts rail entries, palette sections and plugins, so a
// plugin added there would change what they see. It has a process (`./connections-process`, built by `buildConnectionsProcess`) with a `resource` capability and two connections (`north` and `south`), and a
// check that wants it writes it itself with `writeConnectionsPlugin(root, binary)` (scenario u of the seam check, `checkConnectionsAndHome`, does). Its bundle is `src/entry-connections.tsx`: an overview, the page a connection lands on (HM3: the plugin's home and the first entry of its sidebar), and a list of items whose row names open that item's Logs session in the host's panel.
export const CONNECTIONS_ID = 'fixture-f-conn';
const CONNECTIONS = {
  variant: 'connections',
  name: 'Seam Connections',
  rail: { label: 'Seam Connections', order: 30 },
};

// The signals plugin is NOT in `PLUGINS` either; a check that wants it writes it with `writeSignalsPlugin(root, binary)`. Its process (`./signals-process`) serves signals of two stations of one connection.
const SIGNALS = {
  variant: 'signals',
  name: 'Seam Signals',
  rail: { label: 'Seam Signals', order: 40 },
};

// The ports plugin is NOT in `PLUGINS` either, for the same reason, and a check that wants it writes it with `writePortsPlugin(root, binary)`. It has one connection, `harbor`, because the host starts a forward in a connection
// it knows, and a `networker` capability whose forwarder relays to a TCP server of the plugin's own (`./ports-process`, built by `buildPortsProcess`, and `./portforward`, the Go package it is made of). Its bundle is
// `src/entry-ports.tsx`: one page, `targets`, whose one row has the seven buttons. Everything the check needs to name of it is exported here, from the one file that says it (`src/ports.ts`).
export {
  AGAIN_LABEL,
  ASKED,
  FORWARD_LABEL,
  LAPSED_LABEL,
  LAPSE_MS,
  LAPSE_WORDS,
  LONG_ID_LABEL,
  MANY_LABEL,
  NO_CONNECTION_WORDS,
  NO_FORWARD_WORDS,
  NO_PORTS_WORDS,
  PORTS_CONNECTION_KEY,
  PORTS_CONNECTION_NAME,
  PORTS_ID,
  PORTS_NAME,
  STOP_ALL_LABEL,
  STOP_LABEL,
  TARGET_GREETING,
  TARGET_ID,
  TARGET_PORT,
} from './src/ports.ts';
const PORTS = { variant: 'ports', name: PORTS_NAME };

/**
 * The one file the fixture takes from outside its own directory: the kit's synthetic feed (`src/logs.ts`), which gives its Logs sessions their lines. No entry of the kit exports it (it is development and
 * documentation only), so a plugin cannot import it by name; the fixture bundles the file itself, named here by path as the import writes it (no extension). At run time it imports the kit's `shared/listen` alone, which imports nothing.
 */
const SYNTHETIC_FEED = path.resolve(
  here,
  '../../../packages/kit/src/components/LogView/syntheticFeed',
);
const LISTEN = path.resolve(here, '../../../packages/kit/src/shared/listen');

/**
 * The synthetic feed and what it imports lie outside the fixture's project and are files of the kit, and the build helper refuses both: the bundle takes their text as modules of the fixture's own, which no file of a package is.
 */
function syntheticFeed() {
  const feed = '\0fixture:synthetic-feed';
  const listen = '\0fixture:listen';
  const files = new Map([
    [feed, `${SYNTHETIC_FEED}.ts`],
    [listen, `${LISTEN}.ts`],
  ]);
  return {
    name: 'fixture-synthetic-feed',
    enforce: 'pre',
    resolveId(source, importer) {
      if (importer === undefined || !source.startsWith('.')) {
        return null;
      }

      const file = path.resolve(path.dirname(files.get(importer) ?? importer), source);
      return file === SYNTHETIC_FEED ? feed : file === LISTEN ? listen : null;
    },
    async load(id) {
      const file = files.get(id);
      return file === undefined ? null : transformWithEsbuild(await readFile(file, 'utf8'), file);
    },
  };
}

function virtualOldEntry() {
  return {
    name: 'fixture-old-entry',
    resolveId: (source) => (source === OLD_ENTRY ? OLD_ENTRY : null),
    load: (id) => (id === OLD_ENTRY ? OLD_SOURCE : null),
  };
}

/** The entry of the bundle of each variant that has one of its own; every other variant builds `src/entry.tsx`. */
const ENTRIES = {
  connections: 'src/entry-connections.tsx',
  connectionSettings: 'src/entry-connection-settings.tsx',
  extensionOwner: 'src/entry-extension-owner.tsx',
  landing: 'src/entry-landing.tsx',
  together: 'src/entry-together.tsx',
  panes: 'src/entry-panes.tsx',
  ports: 'src/entry-ports.tsx',
  scopes: 'src/entry-scopes.tsx',
  signals: 'src/entry-signals.tsx',
};

async function buildBundle(id, variant, directory, rail) {
  const old = variant === 'old';
  // Two variants are wrong on purpose and so cannot use the helper: the old shell's bundle, and the one with its own kit
  // (which resolves the kit's ReactDOM peer; React stays external).
  const wrong = old || variant === 'duplicate';
  const external = old
    ? [...SHARED_SPECIFIERS_V1, '@omniviewdev/base-ui']
    : SHARED_SPECIFIERS_V1.filter((specifier) => specifier !== '@omniviewdev/kit');
  const entry = ENTRIES[variant] ?? 'src/entry.tsx';
  await build({
    root: here,
    configFile: false,
    logLevel: 'warn',
    define: { FIXTURE_PLUGIN_ID: JSON.stringify(id), FIXTURE_RAIL: JSON.stringify(rail ?? null) },
    plugins: [
      virtualOldEntry(),
      syntheticFeed(),
      react({ babel: { plugins: [['babel-plugin-react-compiler', { target: '19' }]] } }),
      ...(wrong ? [foldCssIntoLayer(() => id)] : omniviewBundleV1({ pluginId: id, entry })),
    ],
    build: {
      outDir: directory,
      emptyOutDir: false,
      sourcemap: false,
      ...(wrong
        ? {
            cssCodeSplit: false,
            rollupOptions: {
              input: old ? OLD_ENTRY : path.join(here, entry),
              external,
              output: {
                entryFileNames: 'assets/entry.js',
                chunkFileNames: 'assets/[name].js',
                assetFileNames: 'assets/[name].[ext]',
                format: 'system',
                // Keep the duplicate-kit control a single file even when the kit loads a document lazily.
                inlineDynamicImports: variant === 'duplicate',
              },
              preserveEntrySignatures: 'exports-only',
            },
          }
        : {}),
    },
  });
  return readDependencies(await readFile(path.join(directory, 'assets/entry.js'), 'utf8')) ?? [];
}

/**
 * Builds a Go program of this directory (`program` is its folder: `process`, `connections-process`, `ports-process`) to `<directory>/plugin` and answers its ABSOLUTE path. `go build` runs in the repository, so a relative
 * `directory` is resolved here, against where the caller is, before anything is made: the file Go writes and the path that is answered are then one file, whatever directory the caller is in.
 *
 * It is a program of the host's own module, so it has no `go.mod` of its own and is built with the host's, which the build never changes (`GOFLAGS` is cleared, so no ambient `-mod=mod` can rewrite it). That does not make the build
 * offline: `go build` downloads each module it imports that the machine does not hold yet. Every module these programs import is one the host's own server build imports too (`go list -deps -tags production,server .`), so a
 * machine that has built the host holds them all in its Go module cache and builds these with `GOPROXY=off`; a machine that has not needs the network once (`go mod download`). `GOTOOLCHAIN=local` makes a Go older than the `go`
 * line of `go.mod` fail the build, where the default would fetch the toolchain it names.
 */
async function buildGo(directory, program) {
  const output = path.resolve(directory);
  await mkdir(output, { recursive: true });
  const binary = path.join(output, 'plugin');
  await promisify(execFile)('go', ['build', '-o', binary, `./ui-next/plugins/fixture/${program}`], {
    cwd: repository,
    env: { ...process.env, GOWORK: 'off', GOTOOLCHAIN: 'local', GOFLAGS: '' },
  });
  return binary;
}

/**
 * Builds the fixture's process (`./process`) to `<directory>/plugin` and answers its path. One build serves every plugin that is given it, in every host a check starts: the process registers no capability of its own, and
 * the manifest of the plugin that is given it declares what the host needs to start it.
 */
export async function buildProcess(directory) {
  return buildGo(directory, 'process');
}

/** Builds the signals fixture's process (`./signals-process`) to `<directory>/plugin` and answers its path, as `buildProcess` does for the fixture's own. `resource` and `signals` are the capabilities it serves itself. */
export async function buildSignalsProcess(directory) {
  return buildGo(directory, 'signals-process');
}

/** Builds the connections fixture's process (`./connections-process`) to `<directory>/plugin` and answers its path, as `buildProcess` does for the fixture's own. `resource` is the capability it serves itself. */
export async function buildConnectionsProcess(directory) {
  return buildGo(directory, 'connections-process');
}

/** Builds the ports fixture's process (`./ports-process`) to `<directory>/plugin` and answers its path, as `buildProcess` does for the fixture's own. `resource` and `networker` are the capabilities it serves itself. */
export async function buildPortsProcess(directory) {
  return buildGo(directory, 'ports-process');
}

/**
 * Builds one plugin into `<root>/<id>/` and answers the dependencies its bundle declares (empty when it has none). With `binary` (the path `buildProcess` answered) the plugin has a process: `bin/plugin`
 * and the capability that makes the host start it.
 */
export async function writePlugin(root, id, binary = undefined) {
  return install(root, id, PLUGINS[id], binary, []);
}

/**
 * Builds the connections plugin (`fixture-f-conn`) into `<root>/fixture-f-conn/`: its bundle, and with `binary` (the path `buildConnectionsProcess` answered) `bin/plugin` and the capabilities `resource`, `settings`
 * and `ui`. Without a binary it is a plugin with no process, which lists no connections. Its `connection-mode` file (next to `bin/`) is the check's to write. With `landing` its bundle declares a landing (KL2: `src/entry-landing.tsx`),
 * the page it is opened at when no connection is named; without it the plugin is what it always was. With `scopes` its bundle declares one scope dimension, zones, whose face its list of items places and whose rows depend on what is chosen (SC1: `src/entry-scopes.tsx`); the process is the same,
 * and implements no `ScopeValues`, so the picker of the face takes a typed zone. Another variant of the fifth plugin, never combined with `landing`. With `connectionSettings` its bundle has one page more, `connection-settings`, that reads, writes and subscribes to the one setting the process declares for its connection north
 * (LH5, `src/connection-settings-pages.tsx`); the process is the same, and its setting is one that each connection may hold (`ConnectionOverridable`). Another variant, never combined with `landing` or `scopes`.
 * With `together` its bundle has one page more, `records`, whose list the host can draw over both connections (`src/entry-together.tsx`).
 * With `panes` it has its landing and two more trees in its sidebar (`src/entry-panes.tsx`), for a look at the panes in a real host.
 */
export async function writeConnectionsPlugin(
  root,
  binary = undefined,
  {
    landing = false,
    panes = false,
    scopes = false,
    connectionSettings = false,
    together = false,
  } = {},
) {
  const variant = panes
    ? 'panes'
    : landing
      ? 'landing'
      : scopes
        ? 'scopes'
        : connectionSettings
          ? 'connectionSettings'
          : together
            ? 'together'
            : undefined;
  return install(
    root,
    CONNECTIONS_ID,
    variant === undefined ? CONNECTIONS : { ...CONNECTIONS, variant },
    binary,
    ['resource'],
  );
}

/**
 * Builds the signals plugin (`fixture-h-signals`) into `<root>/fixture-h-signals/`: the fixture's page, and with `binary` (the path `buildSignalsProcess` answered) `bin/plugin` and the capabilities `resource`, `signals`, `settings` and
 * `ui`. It is written on request only, and no shipped build holds it.
 */
export async function writeSignalsPlugin(root, binary = undefined) {
  return install(root, 'fixture-h-signals', SIGNALS, binary, ['resource', 'signals']);
}

/**
 * Builds the ports plugin (`fixture-g-ports`) into `<root>/fixture-g-ports/`: its bundle, and with `binary` (the path `buildPortsProcess` answered) `bin/plugin` and the capabilities `resource`, `networker`, `settings` and
 * `ui`. Without a binary it is a plugin with no process, which has no connection to forward in.
 *
 * What a check does with it: the process starts its target server when it starts, so a forward needs nothing but a connection that is STARTED (the host's `StartConnection` of `PORTS_ID` and `PORTS_CONNECTION_KEY`, which a
 * person's press on Home makes; a forward on one that was not started is refused by the plugin's SDK, and the page shows the refusal) and the press of the button `FORWARD_LABEL` on the page
 * `#/fixture-g-ports/targets?connection=harbor-9c41e07ab2`, which says `Forward session <id> on <host>:<port>` (the address the host's answer states, else the loopback its own forwarder listens on, `FORWARD_HOST`). The button `STOP_LABEL` stops the forward the page was last answered and says
 * `Stopped forward <id>`; the button `AGAIN_LABEL` asks for the local port of that answer again, and says `Forward session ...` or, when the host refuses it, `Refused <CODE>: <message>` with the code and the words of the host's
 * error (a stop that is refused says `Stop refused <CODE>: <message>`). The four that drive the host's rules of a forward have one press each. `MANY_LABEL` asks `ASKED` forwards in one synchronous loop, every call made in the press and all in flight at once,
 * holds the answers that started and says `Asked 1000 forwards: <n> started, <m> refused (<CODE> <count>[, <CODE> <count>...][, limit <limit>]). The host said: <the first refusal's words>` (the codes in the order first seen, the limit only when a
 * refusal carries one; with none refused it says `Asked 1000 forwards: 1000 started, 0 refused.`). `STOP_ALL_LABEL` stops every forward the page holds, each stop asked at once, and says `Stopped <n> forwards.` or `Stopped <k> of <n> forwards; <r> were refused.`.
 * `LONG_ID_LABEL` asks one forward whose id is 1,048,576 characters long and says what it was refused with, `Refused <CODE>: <words>`. `LAPSED_LABEL` says `LAPSE_WORDS` and, when `LAPSE_MS` have passed, asks one forward from a timer of the page,
 * which the host refuses `FORBIDDEN` for want of a user action (a forward the host unexpectedly starts is said and held as any other is). The buttons that stop and the one that asks again have nothing to act on until the host has answered a forward
 * (`NO_FORWARD_WORDS`), and while the host answers a press the buttons that were not pressed are unavailable (`aria-disabled`, with the words `The host has not answered the last press yet.`), so that a press of one of them waits for the answer. A page
 * read in no connection (no `connection` in its route) is given no handle to forward with and says `NO_CONNECTION_WORDS`, where a host with no such member says `NO_PORTS_WORDS`. The Ports tool shows `port <local> → :8080/TCP` (`TARGET_PORT`), and a client of that local port reads
 * the line `TARGET_GREETING` and then gets back what it sends. Stopping the forward, stopping the connection (`StopConnection`) or ending the plugin closes the local port and every client of it. The plugin is ended from outside as the
 * checks of the other fixture processes do it: the pid the host reports for the process keyed `plugin:fixture-g-ports` (`processinfo` `GetSnapshot`), `SIGKILL`, and `bin/plugin` made not executable first so that the host's
 * recovery cannot start it again.
 */
export async function writePortsPlugin(root, binary = undefined) {
  return install(root, PORTS_ID, PORTS, binary, ['resource', 'networker']);
}

export {
  OWNER as EXTENSION_OWNER_ID,
  PEER as EXTENSION_PEER_ID,
  OWNER_CONNECTION as EXTENSION_OWNER_CONNECTION,
};
/** The one connection that the contributor's own backend serves, in the place of north and south (its file `connections`, which `../connections-process` reads). Its id is not the owner's north, so the owner's connection is one that the contributor's backend does not have. */
export const EXTENSION_PEER_CONNECTION = {
  id: 'tarn-2b8f6a4c19',
  name: 'tarn',
  description: 'The contributor\u2019s own backend',
};
const EXTENSION_OWNER = { variant: 'extensionOwner', name: 'Seam Extension Owner' };

/** A gzipped ustar archive of the regular files `[name, content, mode]` (mode 0644 unless given, 0755 for a program): the form of a plugin package that a person installs from a file. Written here, so that no tool of the machine (an extended attribute on macOS, another tar on Linux) adds to it. */
function tarGz(files) {
  const blocks = [];
  for (const [name, content, mode = 0o644] of files) {
    if (Buffer.byteLength(name) > 100)
      throw new Error(`"${name}" is longer than the 100 bytes that a ustar name holds`);
    const data = Buffer.isBuffer(content) ? content : Buffer.from(content);
    const header = Buffer.alloc(512);
    header.write(name, 0, 100);
    header.write(`${mode.toString(8).padStart(7, '0')}\0`, 100);
    header.write(`${data.length.toString(8).padStart(11, '0')}\0`, 124);
    header.write('        ', 148);
    header.write('0', 156);
    header.write('ustar\x0000', 257);
    header.write(
      `${header
        .reduce((sum, byte) => sum + byte, 0)
        .toString(8)
        .padStart(6, '0')}\0 `,
      148,
    );
    blocks.push(header, data, Buffer.alloc((512 - (data.length % 512)) % 512));
  }

  blocks.push(Buffer.alloc(1024));
  return gzipSync(Buffer.concat(blocks), { level: 1 }); // The program of a plugin is 29 MB and is in three of the archives: speed, not size.
}

/**
 * Builds the extension pair for the seam's phase `extensions`, with `scratch` for what it builds in and the connections fixture's `binary` for the owner's process (the owner places its points in a connected connection, so it needs one).
 *
 * THE OWNER, `fixture-x-owner`, is written into `<root>/fixture-x-owner/` as an installed plugin: its page (`src/entry-extension-owner.tsx`) built as every bundle here is, and `assets/extensions.v2.json` from the packager (the BUILT `@omniviewdev/vite-plugin`,
 * as an author's own build uses it) over its contract, `@fixture/owner-points` at 1.1.0, whose `legacy` point has one field more than the 1.0.0 that the contributor is built against.
 *
 * THE CONTRIBUTOR, `fixture-y-peer`, is route-less and is not installed: it is packed, as the file a person installs from, and the paths of the archives are answered. It has a backend of its own, `binary` installed as it (`bin/plugin`, capabilities `resource`, `settings` and `ui`), which serves the one connection of
 * `EXTENSION_PEER_CONNECTION` in the place of north and south. `first` and `second` are built against 1.0.0, so every offer of them is compatible with the owner but `stale` (its protocol ID is the owner's and its definition is not), and their modules say `one` and `two`: `second` is an update of
 * `first`. `compatible` is built against 1.1.0 and says `one`, so its `stale` offer is compatible too: the control that proves `stale` is refused for its contract puts it where `first` was. `bare` is `first` with no backend (capability `ui` alone, no program): the contributor that a call of
 * its own backend is refused for.
 */
export async function writeExtensionPair(root, binary, scratch) {
  const sides = {
    first: path.join(scratch, 'contract-1.0.0'),
    next: path.join(scratch, 'contract-1.1.0'),
  };
  for (const [side, version, legacy] of [
    [sides.first, '1.0.0', 'original'],
    [sides.next, '1.1.0', 'widened'],
  ]) {
    await mkdir(side, { recursive: true });
    packOwnerContract(side, version, legacy);
  }

  const packaged = async (project) => {
    await compile(project, omniviewBundleV1);
    return path.join(project, 'package-output/assets');
  };

  const owner = await install(root, OWNER, EXTENSION_OWNER, binary, ['resource']);
  await copyFile(
    path.join(await packaged(ownerProject(sides.next)), 'extensions.v2.json'),
    path.join(owner.directory, 'assets/extensions.v2.json'),
  );
  const program = await readFile(binary);
  const archive = async (name, project, backend) => {
    const assets = await packaged(project);
    const files = [['plugin.yaml', manifestOf(PEER, 'Seam Extension Peer', backend, ['resource'])]];
    if (backend)
      files.push(
        ['bin/plugin', program, 0o755],
        ['connections', JSON.stringify([EXTENSION_PEER_CONNECTION])],
      );
    for (const file of await readdir(assets))
      files.push([`assets/${file}`, await readFile(path.join(assets, file))]);
    const target = path.join(scratch, `${name}.tar.gz`);
    await writeFile(target, tarGz(files));
    return target;
  };

  return {
    owner,
    archives: {
      first: await archive('first', peerProject(sides.first, 'one'), true),
      second: await archive('second', peerProject(sides.first, 'two'), true),
      compatible: await archive('compatible', peerProject(sides.next, 'one'), true),
      bare: await archive('bare', peerProject(sides.first, 'one'), false),
    },
  };
}

async function install(root, id, { variant, name, rail }, binary, served) {
  const directory = path.join(root, id);
  await rm(directory, { recursive: true, force: true });
  await mkdir(path.join(directory, 'assets'), { recursive: true });
  await writeFile(
    path.join(directory, 'plugin.yaml'),
    manifestOf(id, name, binary !== undefined, served, variant === 'ok' || variant === 'duplicate'),
  );
  if (binary !== undefined) {
    await mkdir(path.join(directory, 'bin'), { recursive: true });
    await copyFile(binary, path.join(directory, 'bin', 'plugin'));
    await chmod(path.join(directory, 'bin', 'plugin'), 0o755);
  }

  return {
    id,
    directory,
    dependencies: variant === 'missing' ? [] : await buildBundle(id, variant, directory, rail),
  };
}

export async function writeAll(root) {
  const written = [];
  for (const id of Object.keys(PLUGINS)) {
    written.push(await writePlugin(root, id));
  }

  return written;
}

if (
  process.argv[1] !== undefined &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  const root = process.argv[2];
  if (root === undefined) {
    throw new Error('Usage: node ui-next/plugins/fixture/build.mjs <plugins-directory>');
  }

  for (const { id, directory, dependencies } of await writeAll(path.resolve(root))) {
    console.log(`${id}: ${directory} imports [${dependencies.join(', ')}]`);
  }
}
