// The plugin pin of the Pods cluster check (.github/workflows/ui-next-pods.yml): the check builds the Kubernetes plugin from its `feature/ui-next` branch at a pinned
// commit and runs it in THIS host. The plugin was built against a host: the exact versions of `@omniviewdev/kit`, `runtime` and `vite-plugin` in its `ui/package.json`,
// which npm's provenance ties to the host commit they were published from. Before anything is built, the pin is checked against the host under test, so a mismatch is
// one clear line and not a runtime that lacks a hook, or a bundle the loader refuses, twenty minutes later:
//
//   1. that commit is the host under test or one of its ancestors: the plugin was not built against a host that this one does not contain;
//   2. the names that commit shares with a plugin's bundle (ui-next/plugins/loader/specifiers.ts, which its packages carry) are the host's, name for name, in any order.
//
//   node scripts/ui-next-pods/pin.mjs <plugin checkout> [host ref, default HEAD]      exit 0 when the pin fits, 1 with one line per problem
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const HEX40 = /^[0-9a-f]{40}$/;
const EXACT = /^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/;
const PACKAGES = ['@omniviewdev/kit', '@omniviewdev/runtime', '@omniviewdev/vite-plugin'];
const HOST_REPOSITORY = 'https://github.com/omniviewdev/omniview';
const SPECIFIERS = 'ui-next/plugins/loader/specifiers.ts';
const here = path.dirname(fileURLToPath(import.meta.url));
const hostRoot = path.resolve(here, '../..');

/** Whether `commit` is `ref` or one of its ancestors in the repository at `repo`: 'yes', 'no', or 'unknown' when git cannot tell (a commit it does not have, a shallow clone). */
export function ancestry(repo, commit, ref) {
  const result = spawnSync('git', ['-C', repo, 'merge-base', '--is-ancestor', commit, ref], { encoding: 'utf8' });
  if (result.status === 0) return 'yes';
  return result.status === 1 ? 'no' : 'unknown';
}

/** The host commit a published version was built from, as the registry's provenance statement of it says. */
export async function sourceCommit(name, version, request = fetch) {
  const response = await request(`https://registry.npmjs.org/-/npm/v1/attestations/${name.replace('/', '%2f')}@${version}`, { signal: AbortSignal.timeout(30_000) });
  if (!response.ok) throw new Error(`the registry answered ${String(response.status)} for its provenance`);
  const { attestations } = await response.json();
  const provenance = attestations.find((attestation) => attestation.predicateType === 'https://slsa.dev/provenance/v1');
  if (provenance === undefined) throw new Error('it has no provenance statement');
  const { buildDefinition } = JSON.parse(Buffer.from(provenance.bundle.dsseEnvelope.payload, 'base64').toString('utf8')).predicate;
  const { repository } = buildDefinition.externalParameters.workflow;
  if (repository !== HOST_REPOSITORY) throw new Error(`it was published from ${repository}, not from ${HOST_REPOSITORY}`);
  const commit = buildDefinition.resolvedDependencies[0].digest.gitCommit;
  if (!HEX40.test(commit)) throw new Error(`its provenance names no full commit id: ${JSON.stringify(commit)}`);
  return commit;
}

/** The names the host at `commit` shares with a plugin's bundle. The file imports nothing, so it is read with Node as it was at that commit. */
async function sharedAt(repo, commit) {
  const shown = spawnSync('git', ['-C', repo, 'show', `${commit}:${SPECIFIERS}`], { encoding: 'utf8' });
  if (shown.status !== 0) throw new Error(shown.stderr.trim());
  const dir = mkdtempSync(path.join(tmpdir(), 'pin-shared-'));
  try {
    const file = path.join(dir, 'specifiers.ts');
    writeFileSync(file, shown.stdout);
    return [...(await import(pathToFileURL(file).href)).SHARED_SPECIFIERS_V1];
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

/** The problems of a plugin checkout as a pin for the host at `hostRepo`, as readable lines; empty when it fits. */
export async function checkPin({ pluginDir, hostNames, hostRepo = hostRoot, hostRef = 'HEAD', sourceOf = sourceCommit }) {
  const file = path.join(pluginDir, 'ui/package.json');
  let manifest;
  try {
    manifest = JSON.parse(readFileSync(file, 'utf8'));
  } catch (error) {
    return [`cannot read ${file}: ${error.message}`];
  }
  const taken = { ...manifest.dependencies, ...manifest.devDependencies };
  const inexact = PACKAGES.filter((name) => !EXACT.test(taken[name] ?? ''));
  if (inexact.length > 0) {
    return inexact.map((name) => `ui/package.json: ${name} is not an exact published version: ${JSON.stringify(taken[name])}`);
  }
  const versions = [...new Set(PACKAGES.map((name) => taken[name]))];
  if (versions.length > 1) {
    return [`ui/package.json: ${PACKAGES.join(', ')} are not one version (${versions.join(', ')}): they are published together from one host commit`];
  }

  const [version] = versions;
  let commit;
  try {
    commit = await sourceOf('@omniviewdev/runtime', version);
  } catch (error) {
    return [`cannot read where @omniviewdev/runtime@${version} was published from: ${error.message}`];
  }
  const published = `the packages ${version} (host ${commit})`;
  const found = ancestry(hostRepo, commit, hostRef);
  if (found === 'no') {
    return [`${published} are not of ${hostRef} or one of its ancestors: the plugin was built against a host this one does not contain; rebase this branch, or pin an older plugin commit`];
  }
  if (found === 'unknown') {
    return [`${published}: the commit is not known to this checkout of the host (a shallow clone has no history to look in: fetch it whole, \`fetch-depth: 0\`)`];
  }

  const names = await sharedAt(hostRepo, commit);
  const quoted = (list) => list.sort().map((name) => `"${name}"`).join(', ');
  const onlyPackages = names.filter((name) => !hostNames.includes(name));
  const onlyHost = hostNames.filter((name) => !names.includes(name));
  return [
    ...(onlyPackages.length > 0 ? [`${published} list ${quoted(onlyPackages)}, which the host does not share: bump the plugin's packages and the pin`] : []),
    ...(onlyHost.length > 0 ? [`the host shares ${quoted(onlyHost)}, which ${published} do not list: bump the plugin's packages and the pin`] : []),
  ];
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  const [pluginDir, hostRef = 'HEAD'] = process.argv.slice(2);
  if (pluginDir === undefined) {
    console.error('usage: node scripts/ui-next-pods/pin.mjs <plugin checkout> [host ref]');
    process.exit(2);
  }
  const { SHARED_SPECIFIERS_V1 } = await import(pathToFileURL(path.join(hostRoot, SPECIFIERS)).href);
  const problems = await checkPin({ pluginDir: path.resolve(pluginDir), hostNames: [...SHARED_SPECIFIERS_V1], hostRef });
  for (const problem of problems) console.error(`pin: ${problem}`);
  if (problems.length > 0) process.exit(1);
  console.log(`pin ok: ${path.resolve(pluginDir)} was built against host packages that ${hostRef} contains, with the host's ${String(SHARED_SPECIFIERS_V1.length)} shared names`);
}
