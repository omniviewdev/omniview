// Keeps large files out of the repository, before the merge: Git never forgets a file, so deleting it later does not make a clone smaller.
// It reads only what a change adds or rewrites, from Git's own index of sizes: its time does not grow with the repository.
import { spawnSync } from 'node:child_process';

const KB = 1024;
/** Pictures and other binary files of one change together, one new text file or what is added to one, and all text that a change brings more than it takes away. */
export const LIMITS = { binary: 100 * KB, text: 512 * KB, texts: 2048 * KB };
// What is read at once. A file that does not fit is judged by its size.
const READ = 256 * KB * KB;

const PICTURE = /\.(?:png|jpe?g|gif|webp|avif|bmp|ico|icns|tiff?|woff2?|ttf|otf|pdf)$/i;
const PACKAGE =
  /\.(?:tgz|gz|zip|tar|7z|rar|dmg|exe|msi|dll|so|dylib|jar|whl|node|mp4|mov|webm|psd)$/i;
// A picture written as text: base64 has no spaces, and nothing a person writes goes on for this long.
const ENCODED = /[A-Za-z0-9+/]{20000}/;

const kb = (bytes) => `${Math.round(bytes / KB)} KB`;
/** A path as a shell takes it, on one line. */
export const quoted = (path) =>
  /^[\w@%+=:,./][\w@%+=:,./-]*$/.test(path)
    ? path
    : `'${path.replaceAll("'", `'\\''`).replace(/[\x00-\x1f]/g, '?')}'`;
/** Paths a line each. A release moves about a hundred files, and one missing commit names them all: the first ones say it. */
export const pathLines = (paths) => {
  const shown = paths.length > 12 ? paths.slice(0, 10) : paths;
  const rest = paths.length - shown.length;
  return [...shown, ...(rest > 0 ? [`and ${rest} more`] : [])]
    .map((line) => `  ${line}`)
    .join('\n');
};
const magic = (head, bytes) => head.length >= 4 && bytes.includes(head.readUInt32BE(0));
/** A compiled program: ELF, Mach-O or PE. It is found by its first bytes, because it often has no extension. */
export const isProgram = (head) =>
  magic(head, [0x7f454c46, 0xcffaedfe, 0xcefaedfe, 0xcafebabe, 0xfeedfacf]) ||
  (head.length > 64 && head.toString('latin1', 0, 2) === 'MZ');

function kindOf({ path, size, content }) {
  if (content !== undefined && isProgram(content)) return 'program';
  if (PACKAGE.test(path) && size > LIMITS.binary) return 'package';
  if (PICTURE.test(path) || PACKAGE.test(path) || content === undefined) return 'binary';
  if (content.subarray(0, 8 * KB).includes(0)) return 'binary';
  return content.length >= 20_000 && ENCODED.test(content.toString('latin1')) ? 'binary' : 'text';
}

/** `files`: `[{ path, size, was, content }]`, `was` is the size before, 0 for a new file. `gone`: the bytes of the files it deletes. `allowed`: `{ "<path>": "<why>" }`. One line for each problem. */
export function judge(files, allowed = {}, gone = 0) {
  const problems = [];
  const counted = [];
  let text = -gone;
  for (const file of files) {
    const { path, size, was = 0 } = file;
    if (Object.hasOwn(allowed, path)) continue;
    const kind = kindOf(file);
    if (kind === 'program' || kind === 'package')
      problems.push(
        `${quoted(path)} (${kb(size)}) is a ${kind === 'program' ? 'compiled program' : 'package or a video'}. Move it out of the repository, publish it as a release file or a package, and refer to it by version.`,
      );
    else if (kind === 'binary') counted.push({ path, size });
    else {
      text += size - was;
      if (size - was > LIMITS.text)
        problems.push(
          `${quoted(path)} is ${kb(size - was)} of new text: ${kb(LIMITS.text)} at most. Generate it when it is needed, or split it.`,
        );
    }
  }
  const total = counted.reduce((sum, { size }) => sum + size, 0);
  if (total > LIMITS.binary) {
    const largest = counted.sort((a, b) => b.size - a.size).slice(0, 3);
    problems.push(
      [
        `This change adds ${kb(total)} of pictures and other binary files: ${kb(LIMITS.binary)} at most. Largest: ${largest.map(({ path, size }) => `${quoted(path)} (${kb(size)})`).join(', ')}.`,
        `  Proof for a reviewer: move it out of the repository (mv ${quoted(largest[0].path)} ~/) and commit that, and say in the description what it shows and how to see it. A person can drop the file into the description.`,
        '  Release notes and docs: WebP, 1600 pixels wide at most (cwebp -q 80 -resize 1600 0 in.png -o out.webp).',
      ].join('\n'),
    );
  }
  if (text > LIMITS.texts)
    problems.push(
      `This change adds ${kb(text)} of text in all: ${kb(LIMITS.texts)} at most. Generate what a tool can write again, or split the change.`,
    );
  return problems;
}

/** What `head` adds or rewrites since `base`, with sizes and content, and the bytes of what it deletes. A file that is only moved, or put back, adds nothing: its bytes are in the repository. */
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
    '--diff-filter=AMTD',
    '-z',
    base,
    head,
  ]);
  const fields = raw.toString().split('\0');
  const touched = [];
  for (let i = 0; i + 1 < fields.length; i += 2) {
    const [before, after, old, blob, status] = fields[i].slice(1).split(' ');
    // Not a submodule or a link: those have no bytes of their own.
    const file = (mode) => mode.startsWith('100');
    touched.push({
      path: fields[i + 1],
      blob: file(after) ? blob : undefined,
      old: file(before) ? old : undefined,
      status,
    });
  }
  if (touched.length === 0) return { files: [], gone: 0 };

  const known = new Set(
    git(['ls-tree', '-r', base])
      .toString()
      .split('\n')
      .map((line) => line.split(/\s/, 3)[2]),
  );
  const blobs = [...new Set(touched.flatMap(({ blob, old }) => [blob, old]).filter(Boolean))];
  const sizes = new Map(
    git(['cat-file', '--batch-check=%(objectname) %(objectsize)'], blobs.join('\n'))
      .toString()
      .trim()
      .split('\n')
      .map((line) => line.split(' '))
      .map(([name, size]) => [name, Number(size)]),
  );
  const files = touched
    .filter(({ blob }) => blob !== undefined && !known.has(blob))
    .map(({ path, blob, old }) => ({
      path,
      blob,
      size: sizes.get(blob),
      was: old === undefined ? 0 : sizes.get(old),
    }));
  const moved = new Set(touched.map(({ blob }) => blob).filter((blob) => known.has(blob)));
  const gone = touched
    .filter(
      ({ path, status, old }) => status === 'D' && old && !moved.has(old) && !PICTURE.test(path),
    )
    .reduce((sum, { old }) => sum + sizes.get(old), 0);

  let room = READ;
  const readable = files.filter(({ size }) => (room -= size) >= 0);
  const output = git(['cat-file', '--batch'], readable.map(({ blob }) => blob).join('\n'));
  let at = 0;
  for (const file of readable) {
    at = output.indexOf(10, at) + 1;
    file.content = output.subarray(at, at + file.size);
    at += file.size + 1;
  }
  return { files, gone };
}
