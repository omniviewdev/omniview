#!/usr/bin/env node
// `omniview-requires [ui-project]`: writes `src/requires.gen.ts` from the `plugin.yaml` beside the project, for a checkout that has not run the dev server.
import path from 'node:path';
import { writeRequiresFile } from './extensions/requires';

writeRequiresFile(path.resolve(process.argv[2] ?? '.'));
