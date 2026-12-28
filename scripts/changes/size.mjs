// Keeps large files out of the repository, before the merge: Git never forgets a file, so deleting it later does not make a clone smaller.
// It reads only what a change adds or rewrites, from Git's own index of sizes: its time does not grow with the repository.
import { spawnSync } from 'node:child_process';

const KB = 1024;
/** Pictures and other binary files of one change together, and one new text file. */
export const LIMITS = { binary: 100 * KB, text: 512 * KB };
// Below this a file is judged by its name alone.
const PEEK = 32 * KB;

const PICTURE = /\.(?:png|jpe?g|gif|webp|avif|bmp|ico|icns|tiff?|woff2?|ttf|otf|pdf)$/i;
const PACKAGE =
  /\.(?:tgz|gz|zip|tar|7z|rar|dmg|exe|msi|dll|so|dylib|jar|whl|node|mp4|mov|webm|psd)$/i;

const kb = (bytes) => `${Math.round(bytes / KB)} KB`;
const magic = (head, bytes) => head.length >= 4 && bytes.includes(head.readUInt32BE(0));
/** A compiled program: ELF, Mach-O or PE. It is found by its first bytes, because it often has no extension. */
export const isProgram = (head) =>
  magic(head, [0x7f454c46, 0xcffaedfe, 0xcefaedfe, 0xcafebabe, 0xfeedfacf]) ||
  (head.length > 64 && head.toString('latin1', 0, 2) === 'MZ');

/** `files`: `[{ path, size, added, head }]`. `allowed`: `{ "<path>": "<why>" }`. One line for each problem. */
export function judge(files, allowed = {}) {
  const problems = [];
  const counted = [];
  for (const { path, size, added, head } of files) {
    if (Object.hasOwn(allowed, path)) continue;
    const program = head !== undefined && isProgram(head);
    if (program || (PACKAGE.test(path) && size > LIMITS.binary))
      problems.push(
        `${path} (${kb(size)}) is a ${program ? 'compiled program' : 'package or a video'}. Take it out with \`git rm --cached ${path}\`, publish it as a release file or a package, and refer to it by version.`,
      );
    else if (PICTURE.test(path) || PACKAGE.test(path) || (head?.includes(0) ?? false))
      counted.push({ path, size });
    else if (added && size > LIMITS.text)
      problems.push(
        `${path} is ${kb(size)} of new text: ${kb(LIMITS.text)} at most. Generate it when it is needed, or split it.`,
      );
  }
  const total = counted.reduce((sum, { size }) => sum + size, 0);
  if (total > LIMITS.binary) {
    const largest = counted.sort((a, b) => b.size - a.size).slice(0, 3);
    problems.push(
      [
        `This change adds ${kb(total)} of pictures and other binary files: ${kb(LIMITS.binary)} at most. Largest: ${largest.map(({ path, size }) => `${path} (${kb(size)})`).join(', ')}.`,
        '  Proof for a reviewer: keep it out of the commit (git rm --cached <file>), and say in the description what it shows and how to see it. A person can drop the file into the description.',
        '  Release notes and docs: WebP, 1600 pixels wide at most (cwebp -q 80 -resize 1600 0 in.png -o out.webp).',
      ].join('\n'),
    );
  }
  return problems;
}

/** What `head` adds or rewrites since `base`, with sizes, and the first bytes of what is large. */
export function changedFiles(root, base, head = 'HEAD') {
  const git = (args, input) => {
    const result = spawnSync('git', ['-C', root, ...args], { input, maxBuffer: 1 << 30 });
    if (result.status !== 0) throw new Error(`git ${args[0]}: ${result.stderr}`.trim());
    return result.stdout;
  };
  const raw = git([
    'diff',
    '--raw',
    '--no-abbrev',
    '--no-renames',
    '--diff-filter=AM',
    '-z',
    base,
    head,
  ]);
  const fields = raw.toString().split('\0');
  const files = [];
  for (let i = 0; i + 1 < fields.length; i += 2) {
    const [, mode, , blob, status] = fields[i].split(' ');
    // Not a submodule or a link: those have no bytes of their own.
    if (mode.startsWith('100')) files.push({ path: fields[i + 1], blob, added: status === 'A' });
  }
  if (files.length === 0) return files;
  const sizes = git(
    ['cat-file', '--batch-check=%(objectsize)'],
    files.map(({ blob }) => blob).join('\n'),
  );
  sizes
    .toString()
    .trim()
    .split('\n')
    .forEach((size, i) => (files[i].size = Number(size)));
  for (const file of files)
    if (file.size > PEEK && file.size < 1 << 28)
      file.head = git(['cat-file', 'blob', file.blob]).subarray(0, 8 * KB);
  return files;
}
