// Many random walks through the window, as the nightly probe: the rail, the sidebar, its connection and the scope lane are of one page after every step. The unit suite has one short walk of the same test (ui-next/plugins/host/PluginHost.onePlace.test.tsx).
//
//   env -i HOME="$HOME" PATH="$PATH" node ui-next/shell/probes/one-place-probe.mjs      WALKS=<n>   how many seeds, from 1 (default 40, each of 60 steps)
//
// Each walk is a test of its own. No time is judged here: the limit only ends a walk that hangs. It reads the built workspace packages (`task packages`) and needs no browser.
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

try {
  execFileSync(
    process.execPath,
    [
      'node_modules/vitest/vitest.mjs',
      'run',
      '--configLoader',
      'runner',
      'ui-next/plugins/host/PluginHost.onePlace.test.tsx',
      '-t',
      'random steps',
      '--testTimeout=60000',
    ],
    {
      cwd: fileURLToPath(new URL('../../../', import.meta.url)),
      env: { ...process.env, ONE_PLACE_WALKS: process.env.WALKS ?? '40' },
      stdio: 'inherit',
    },
  );
} catch {
  // What failed is in the report above, with the seed of its walk.
  process.exitCode = 1;
}
