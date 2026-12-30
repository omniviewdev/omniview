/*
 * The vocabulary guard (decision A13): the host, kit and page contract are plugin-agnostic. The scan reads `ui-next/`, `packages/kit/` and the published
 * declarations in `packages/omniviewdev-runtime/pages-v1/`. It leaves out three places where plugin words are the subject and not a leak:
 *
 *   packages/kit/lint        this guard: it defines the words, and its tests spell them
 *   packages/kit/probes        the recordings of the design mock, whose sample data is Kubernetes
 *   ui-next/plugins/fixture    the neutral fixture plugin: a plugin is not the host, and the words of a plugin's domain are its own
 *
 * A plugin's code lives in the plugin's repository. Nothing in this one is marked, exempt or temporary: there is no escape comment.
 *
 * One kind of allowance exists: the name of a product where a brand's mark, or a built-in kind of credential, is the subject (`ALLOWANCES`, below), each for named files and named words only.
 */
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';

/** The repository root (this file is `packages/kit/lint/vocabulary.mjs`). */
export const REPO_ROOT = path.resolve(import.meta.dirname, '../../..');

/** Whole words that name a plugin's domain. Bare "cluster" is ordinary UI English (a cluster of items), so it is NOT matched. */
export const FORBIDDEN_VOCABULARY =
  /\b(?:pods?|namespaces?|kubectl|kubernetes|k8s|kubeconfig|kube)\b/gi;

export const TEXT_EXTENSIONS = new Set([
  '.ts',
  '.tsx',
  '.mts',
  '.cts',
  '.js',
  '.mjs',
  '.cjs',
  '.css',
  '.html',
  '.md',
  '.json',
  '.yaml',
]);
const SKIPPED_NAMES = new Set(['node_modules', 'dist', 'coverage', '.tool-cache']);

/** The trees the scan reads, each with the directories (repo-relative, posix) it leaves out. */
const TREES = [
  { dir: 'packages/kit', skipped: ['packages/kit/lint', 'packages/kit/probes'] },
  { dir: 'packages/omniviewdev-runtime/pages-v1', skipped: [] },
  { dir: 'ui-next', skipped: ['ui-next/plugins/fixture'] },
];

/**
 * The allowances: a brand's name where the brand's own mark is the subject and not a leak of a plugin's domain. Each lists the files it covers (a path ending in `/**` is a directory and everything below it) and the only
 * words it lets stand in them; any other plugin word in those files, and the same word anywhere else, still fails. An allowance is owned by the change that needs it: add yours as one more constant and one more line in `ALLOWANCES`.
 */

/**
 * The brand marks of the kit (`packages/kit/src/components/BrandMark/`): the owner's decision (2026-12-13) that the credential kinds built in to the host name the real products they are for, and each mark is under the brand's own
 * published guideline (`docs/ui-next/brand-marks/`). The id of the mark, its artwork's file name and its note carry the brand's name, so the files that hold the set may say it, and no other word.
 */
export const BRAND_MARK_ALLOWANCE = Object.freeze({
  files: ['packages/kit/src/components/BrandMark/**', 'packages/kit/api/kit.api.md'],
  words: ['kubernetes'],
});

/** The Credentials page's one table that says which kind of credential is which brand (`core/brands.ts`): the id of a built-in kind (`k8s.token`) and the id of the mark. */
export const BRAND_KIND_ALLOWANCE = Object.freeze({
  files: [
    'ui-next/shell/credentials-page/core/brands.ts',
    'ui-next/shell/credentials-page/core/brands.test.ts',
  ],
  words: ['kubernetes', 'k8s'],
});

/**
 * The Credentials page's catalog of kinds (`core/kinds.ts` and its test): the same decision of the owner's (2026-12-13), for the kinds themselves. A built-in kind of credential names the product it is for ("Kubernetes bearer token"),
 * its help says where the credential comes from (a service account token from `kubectl`, a client certificate from a `kubeconfig`) and its id says it again (`k8s.token`): a person looks for the kind by that name, and the catalog is
 * the one place the page says so, as data. The page's other files read the catalog like any plugin's declarations and stay neutral. The words of those products only: a pod or a namespace is not one.
 */
export const CATALOG_ALLOWANCE = Object.freeze({
  files: [
    'ui-next/shell/credentials-page/core/kinds.ts',
    'ui-next/shell/credentials-page/core/kinds.test.ts',
  ],
  words: ['kubernetes', 'k8s', 'kubectl', 'kubeconfig'],
});

/** The lists that may be drawn over several connections (`together/proven.ts`): the ids of the types whose records were proven, as data. The host reads the private member `records` of no other, and the code that draws the list stays neutral. */
export const PROVEN_LISTS_ALLOWANCE = Object.freeze({
  files: ['ui-next/plugins/host/together/proven.ts'],
  words: ['kubernetes', 'k8s', 'pods', 'namespaces'],
});

const ALLOWANCES = [
  BRAND_MARK_ALLOWANCE,
  BRAND_KIND_ALLOWANCE,
  CATALOG_ALLOWANCE,
  PROVEN_LISTS_ALLOWANCE,
];

/** `usePods` -> `use Pods`, `KubernetesClient` -> `Kubernetes Client`, `HTMLPod` -> `HTML Pod`: so `\b` sees the words inside identifiers. */
const splitCase = (token) =>
  token.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/([A-Z]+)([A-Z][a-z])/g, '$1 $2');

/** Scans one text. Returns the hits: `{ file, line, word }`, with `word` the whole original token (e.g. `usePods`). */
export function scanText(text, file = '<text>') {
  const hits = [];
  text.split('\n').forEach((content, index) => {
    for (const [token] of content.matchAll(/[A-Za-z0-9]+/g)) {
      if (splitCase(token).match(FORBIDDEN_VOCABULARY))
        hits.push({ file, line: index + 1, word: token });
    }
  });
  return hits;
}

const coversFile = (pattern, file) =>
  pattern.endsWith('/**') ? file.startsWith(pattern.slice(0, -2)) : file === pattern;

/** Whether an allowance lets this hit stand: its file is covered, and every plugin word of the token is one the allowance names (`KubernetesMark` is one word, `kubernetesPods` is two). */
export function isAllowed(hit, allowances = ALLOWANCES) {
  const found =
    splitCase(hit.word)
      .match(FORBIDDEN_VOCABULARY)
      ?.map((word) => word.toLowerCase()) ?? [];
  return allowances.some(
    ({ files, words }) =>
      files.some((pattern) => coversFile(pattern, hit.file)) &&
      found.every((word) => words.includes(word)),
  );
}

function* walk(directory, root, skipped) {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const absolute = path.join(directory, entry.name);
    const relative = path.relative(root, absolute).split(path.sep).join('/');
    if (SKIPPED_NAMES.has(entry.name) || skipped.includes(relative)) continue;
    if (entry.isDirectory()) yield* walk(absolute, root, skipped);
    else if (entry.isFile() && TEXT_EXTENSIONS.has(path.extname(entry.name))) yield relative;
  }
}

/** Scans the trees of `TREES` under `root`. A tree that does not exist is skipped. */
export function scanTrees(root = REPO_ROOT) {
  const hits = [];
  for (const { dir, skipped } of TREES) {
    let files;
    try {
      files = [...walk(path.join(root, dir), root, skipped)];
    } catch (error) {
      if (error.code === 'ENOENT') continue;
      throw error;
    }
    for (const file of files)
      hits.push(
        ...scanText(readFileSync(path.join(root, file), 'utf8'), file).filter(
          (hit) => !isAllowed(hit),
        ),
      );
  }
  return hits;
}

/**
 * The files that may still hold plugin words. A RATCHET, so it only goes down: a file that is not listed fails on its first word, a
 * listed file fails when it gains a word, and fails when it has none left (delete its line). It is empty: the six files that merged
 * with the kit atoms (#515) while decision A13 was being written (25 words) were rewritten with neutral sample words in 1a.4b/1a.4c.
 */
export const RATCHET = Object.freeze({});

/** What the ratchet objects to: a file over its allowance (none, when it is not listed), and a listed file that has none left. */
export function ratchetFailures(hits, allowed = RATCHET) {
  const counts = new Map();
  for (const { file } of hits) counts.set(file, (counts.get(file) ?? 0) + 1);
  const failures = [];
  for (const [file, count] of counts) {
    const allowance = allowed[file] ?? 0;
    if (count > allowance)
      failures.push(
        `${file}: ${count} plugin words, ${allowance === 0 ? 'none allowed' : `${allowance} allowed`}`,
      );
  }
  for (const file of Object.keys(allowed)) {
    if (!counts.has(file)) failures.push(`${file}: no plugin word left, remove it from RATCHET`);
  }
  return failures;
}

/** The failure message: every `file:line:word`, and where a plugin's words belong. */
export function formatFailures(hits) {
  return [
    "Plugin vocabulary in the host, kit or page contract (decision A13: all are plugin-agnostic; a plugin's code and its words live in the plugin's own repository).",
    'Name the thing neutrally. The only places these words may stand are the guard itself (packages/kit/lint), the mock recordings (packages/kit/probes) and the neutral fixture plugin (ui-next/plugins/fixture); the name of a brand in the files of an allowance (packages/kit/lint/vocabulary.mjs, ALLOWANCES) stands too.',
    ...hits.map(({ file, line, word }) => `  ${file}:${line}:${word}`),
  ].join('\n');
}
