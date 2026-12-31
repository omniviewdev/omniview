// What the React Compiler keeps of a store. It keeps the answer of a call by what the call was given, and takes for granted that the same object answers the same: `places.here()` in a component is asked once, for as long as `places` is the same object, so
// for as long as the window lives, however often the component is drawn. No test of the component alone sees it where the test draws it once.
//
// The components and hooks are compiled as the app's build compiles them (vite.config.ts), and each call that the compiler keeps is looked up in the source with its types. A call is reported when it is made on an object that can be followed, or on a part of
// one: its type has a `subscribe`. What `useSyncExternalStore` reads is not kept this way, and a component with 'use no memo' is not compiled, so neither is reported.
//
// NOT SEEN: a function that reads the store and is called by its name, one of the component (`const at = () => places.here(); at()`) as well as one that is handed the store; a method taken off the store (`const { here } = places`,
// `ids.filter(places.has)`) or called through a cast (`(places.here as Read)()`); a template or a function that is called where it is written (places.here`…`, `(() => places.here())()`); and an object whose type does not say that it can be followed,
// by `subscribe` and no other name (`follow`, `onListed`), in every member where it is a union.
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import babel from '@babel/core';
import compiler from 'babel-plugin-react-compiler';
import ts from 'typescript';

export const REPO = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');

const KEPT = /\$\w*\[\d+\]/;
const inline = (text) => text.replaceAll(/\s+/g, ' ');

/** The innermost node that spans exactly `start` to `end`. */
function nodeAt(source, start, end) {
  let found;
  const visit = (node) => {
    if (node.getStart(source) <= start && node.end >= end) {
      if (node.getStart(source) === start && node.end === end) found = node;
      ts.forEachChild(node, visit);
    }
  };
  visit(source);
  return found;
}

/** What is called, without what only its type needs: `store.read` of `store.read!()` and `(store.read)()`. */
const calleeOf = (call) => ts.skipOuterExpressions(call.expression);
/** The name of the method that is called, also in brackets: undefined where the source does not spell it (`store[name]()`). */
const nameOf = (call) => {
  const callee = calleeOf(call);
  if (ts.isPropertyAccessExpression(callee)) return callee.name.text;
  return ts.isElementAccessExpression(callee) && ts.isStringLiteralLike(callee.argumentExpression)
    ? callee.argumentExpression.text
    : undefined;
};

const AT_ONCE = new Set(
  'map flatMap filter find findIndex findLast findLastIndex some every reduce reduceRight sort toSorted forEach'.split(
    ' ',
  ),
);
/** Whether a call calls the function it is given at once, for each item. */
const runsAtOnce = (call) =>
  AT_ONCE.has(nameOf(call)) || call.expression.getText() === 'Array.from';

/** The calls that `node` makes as it is evaluated: what a function in it does is made later, but for one that a list calls for each of its items. */
function callsOf(node) {
  const found = [];
  const visit = (at) => {
    if (ts.isFunctionLike(at) && !(ts.isCallExpression(at.parent) && runsAtOnce(at.parent))) return;
    if (ts.isCallExpression(at)) found.push(at);
    ts.forEachChild(at, visit);
  };
  visit(node);
  return found;
}

const isMember = (node) =>
  ts.isPropertyAccessExpression(node) || ts.isElementAccessExpression(node);
const placeOf = (source, node) =>
  source.getLineAndCharacterOfPosition(node.getStart(source)).line + 1;

/** Whether what a call is made on, or what holds that, can be followed. */
function isFollowed(checker, call) {
  let at = calleeOf(call);
  while (isMember(at)) {
    const type = checker.getNonNullableType(checker.getTypeAtLocation(at.expression));
    if (type.flags & ts.TypeFlags.Any) {
      const source = call.getSourceFile();
      throw new Error(
        `${path.basename(source.fileName)}:${placeOf(source, at.expression)} \`${inline(at.expression.getText(source))}\` is \`any\`, so nobody can tell whether it is a store: give it a type.`,
      );
    }

    if (type.getProperty('subscribe')) return true;
    at = ts.skipOuterExpressions(at.expression);
  }
  return false;
}

/** The reads of a store that the compiler keeps in `files`, whose types are those of `program`: `{ file, line, call }`, the file from `root`. */
export function keptReads(program, files, root = REPO) {
  const checker = program.getTypeChecker();
  const reads = [];
  for (const file of files) {
    const code = readFileSync(file, 'utf8');
    // Without JSX only a call of a hook makes a function one that the compiler takes.
    if (!file.endsWith('x') && !/\buse[A-Z]/.test(code)) continue;
    const { ast } = babel.transformSync(code, {
      filename: file,
      babelrc: false,
      configFile: false,
      parserOpts: { plugins: ['typescript', ...(file.endsWith('x') ? ['jsx'] : [])] },
      plugins: [[compiler, { target: '19' }]],
      ast: true,
      code: false,
    });
    const source = program.getSourceFile(file);
    const position = ({ line, column }) => source.getPositionOfLineAndCharacter(line - 1, column);
    const kept = new Set();
    babel.traverse(ast, {
      // `if ($[0] !== places) { t0 = places.here(); … }`: what is in it is kept.
      IfStatement(branch) {
        if (!KEPT.test(branch.get('test').toString())) return;
        branch.get('consequent').traverse({
          Function: (inner) => inner.skip(),
          'CallExpression|OptionalCallExpression'({ node }) {
            const { property, computed } = node.callee;
            if (property === undefined || !node.loc?.start?.line) return;
            const name = computed ? property.value : property.name;
            const at = nodeAt(source, position(node.loc.start), position(node.loc.end));
            if (at === undefined)
              throw new Error(
                `${file}:${node.loc.start.line} a call of \`${name ?? 'a member'}\` is not found in the source.`,
              );
            // A call in `a ? b : c` or `a ?? b` has the place of the whole expression. The compiler may know a name that the source does not spell.
            const calls = ts.isCallExpression(at)
              ? [at]
              : callsOf(at).filter((call) => [name, undefined].includes(nameOf(call)));
            for (const call of calls.flatMap((each) => [
              each,
              ...(runsAtOnce(each) ? each.arguments.flatMap(callsOf) : []),
            ]))
              if (isFollowed(checker, call)) kept.add(call);
          },
        });
      },
    });
    for (const call of [...kept].toSorted((a, b) => a.pos - b.pos))
      reads.push({
        file: path.relative(root, file).replaceAll('\\', '/'),
        line: placeOf(source, call),
        call: inline(call.getText(source)),
      });
  }
  return reads;
}

/** What is wrong with `reads` against the list of those that are known, one sentence each. */
export function problemsOf(reads, known) {
  const problems = [];
  const left = structuredClone(known);
  for (const { file, line, call } of reads) {
    if (left[file]?.[call] > 0) left[file][call] -= 1;
    else
      problems.push(
        `${file}:${line} \`${call}\` is kept by the React Compiler and may go stale: read it with useSyncExternalStore, or give the component 'use no memo' and let it subscribe; one that never changes goes on the list, scripts/compiled-reads/known.json.`,
      );
  }
  for (const [file, calls] of Object.entries(left))
    for (const [call, count] of Object.entries(calls))
      if (count > 0)
        problems.push(
          `${file} \`${call}\` is kept ${known[file][call] - count} times and listed with ${known[file][call]}: take it off the list, scripts/compiled-reads/known.json.`,
        );
  return problems;
}

/** The app's program and the files the app's build compiles: no tests, probes or fixtures, which nobody is shown. */
export function appProgram() {
  const { fileNames, options } = ts.getParsedCommandLineOfConfigFile(
    path.join(REPO, 'tsconfig.app.json'),
    { noEmit: true },
    {
      ...ts.sys,
      onUnRecoverableConfigFileDiagnostic({ messageText }) {
        throw new Error(ts.flattenDiagnosticMessageText(messageText, '\n'));
      },
    },
  );
  // Without the types of the packages every object of theirs is `any`, and nothing would be found.
  for (const name of ['@omniviewdev/kit', '@omniviewdev/runtime'])
    if (
      !ts.resolveModuleName(name, path.join(REPO, 'ui-next/main.tsx'), options, ts.sys)
        .resolvedModule
    )
      throw new Error(`${name} is not built: run \`task packages\` first.`);
  const packages = ['kit', 'omniviewdev-runtime'].flatMap((name) =>
    ts.sys.readDirectory(path.join(REPO, 'packages', name, 'src'), ['.ts', '.tsx']),
  );
  const program = ts.createProgram([...new Set([...fileNames, ...packages])], options);
  const compiled = /^(?:ui-next|consent-ui|packages\/(?:kit|omniviewdev-runtime)\/src)\//;
  const unseen =
    /\.(?:test|spec|examples)\.|\/(?:probes|e2e|fixture|testing|bindings)\/|testing\.tsx?$|\.d\.ts$/i;
  const files = program
    .getSourceFiles()
    .map(({ fileName }) => fileName)
    .filter((file) => {
      const from = path.relative(REPO, file).replaceAll('\\', '/');
      return compiled.test(from) && !unseen.test(from);
    });
  if (files.length === 0) throw new Error('tsconfig.app.json names no file of the app.');
  return { program, files };
}
