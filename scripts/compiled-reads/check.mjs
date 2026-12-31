// Fails when the React Compiler keeps the answer of a store for good (reads.mjs), but for those in known.json. That list may only shrink: a read that is gone from the code has to leave it.
//
//   task local:compiled-reads      the same by hand; it runs at night (`Nightly validation`), never on a pull request
import { readFileSync } from 'node:fs';

import { appProgram, keptReads, problemsOf } from './reads.mjs';

const known = JSON.parse(readFileSync(new URL('known.json', import.meta.url), 'utf8'));
const { program, files } = appProgram();
const reads = keptReads(program, files);
const problems = problemsOf(reads, known);
for (const problem of problems) console.error(problem);
console.log(
  `${files.length} files, ${reads.length} kept reads of a store, ${problems.length} problems`,
);
process.exitCode = problems.length > 0 ? 1 : 0;
