#!/usr/bin/env node
// `omniview-requires [ui-project]`: writes `src/requires.gen.ts` from the `plugin.yaml` beside the project, for a checkout that has not run the dev server.
import path from 'node:path';
import { writeRequiresFile } from './extensions/requires';

try {
  writeRequiresFile(path.resolve(process.argv[2] ?? '.'));
} catch (error) {
  // One line: what is wrong is in the file it names, and no stack of this command says more.
  process.stderr.write(
    `omniview-requires: ${(error instanceof Error ? error.message : String(error)).split('\n')[0]}\n`,
  );
  process.exitCode = 1;
}
