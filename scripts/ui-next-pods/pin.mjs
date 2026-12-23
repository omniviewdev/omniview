// The plugin pin of the Pods cluster check (.github/workflows/ui-next-pods.yml): the check builds the Kubernetes plugin from its `feature/ui-next` branch at a pinned
// commit and runs it in THIS host. The plugin was built against a host: its `ui/vendor/` holds the packed kit, runtime and Vite plugin and the host commit all of it
// was packed from (`HOST_COMMIT`). Before anything is built, the pin is checked against the host under test, so a mismatch is one clear line and not a runtime that
// lacks a hook, twenty minutes later: `HOST_COMMIT` is the host under test or one of its ancestors, so the plugin was not packed from a host that this one does not
// contain. The names a bundle may import are held by the plugin's build (`omniviewBundleV1()`), and the host's loader refuses any other.
//
//   node scripts/ui-next-pods/pin.mjs <plugin checkout> [host ref, default HEAD]      exit 0 when the pin fits, 1 with one line per problem
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const HEX40 = /^[0-9a-f]{40}$/;
const here = path.dirname(fileURLToPath(import.meta.url));
const hostRoot = path.resolve(here, '../..');

/** Whether `commit` is `ref` or one of its ancestors in the repository at `repo`: 'yes', 'no', or 'unknown' when git cannot tell (a commit it does not have, a shallow clone). */
export function ancestry(repo, commit, ref) {
  const result = spawnSync('git', ['-C', repo, 'merge-base', '--is-ancestor', commit, ref], { encoding: 'utf8' });
  if (result.status === 0) return 'yes';
  return result.status === 1 ? 'no' : 'unknown';
}

/** The problems of a plugin checkout as a pin for the host at `hostRepo`, as readable lines; empty when it fits. */
export function checkPin({ pluginDir, hostRepo = hostRoot, hostRef = 'HEAD' }) {
  const file = path.join(pluginDir, 'ui/vendor/HOST_COMMIT');

  let commit;
  try {
    commit = readFileSync(file, 'utf8').trim();
  } catch (error) {
    return [`cannot read ${file}: ${error.message}`];
  }

  if (!HEX40.test(commit)) {
    return [`ui/vendor/HOST_COMMIT is not a full commit id: ${JSON.stringify(commit)}`];
  }

  const found = ancestry(hostRepo, commit, hostRef);
  if (found === 'no') {
    return [`ui/vendor/HOST_COMMIT ${commit} is not ${hostRef} or one of its ancestors: the plugin was packed from a host this one does not contain; rebase this branch, or pin an older plugin commit`];
  }
  if (found === 'unknown') {
    return [`ui/vendor/HOST_COMMIT ${commit} is not known to this checkout of the host (a shallow clone has no history to look in: fetch it whole, \`fetch-depth: 0\`)`];
  }

  return [];
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  const [pluginDir, hostRef = 'HEAD'] = process.argv.slice(2);
  if (pluginDir === undefined) {
    console.error('usage: node scripts/ui-next-pods/pin.mjs <plugin checkout> [host ref]');
    process.exit(2);
  }
  const problems = checkPin({ pluginDir: path.resolve(pluginDir), hostRef });
  for (const problem of problems) console.error(`pin: ${problem}`);
  if (problems.length > 0) process.exit(1);
  console.log(`pin ok: ${path.resolve(pluginDir)} was packed from a host commit that ${hostRef} contains`);
}
