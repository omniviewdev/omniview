/** The part of the package manifest that decides what the tarball holds. The examples are development-only: they never ship. */
export type PublishedManifest = {
  readonly exports: Readonly<Record<string, unknown>>;
  readonly files: readonly string[];
  readonly publishConfig: { readonly exports: Readonly<Record<string, unknown>> };
};

const EXCLUDED = [
  '!dist/examples.js',
  '!dist/types/src/examples.d.ts',
  '!dist/types/src/generated/examples.d.ts',
  '!dist/types/src/components/**/*.examples.d.ts',
] as const;

/** What is wrong with the published shape of the manifest: `publishConfig.exports` is `exports` without `./examples`, and `files` excludes the examples. */
export function checkPublished(manifest: PublishedManifest): string[] {
  const problems: string[] = [];
  const { './examples': _examples, ...published } = manifest.exports;
  if (JSON.stringify(manifest.publishConfig.exports) !== JSON.stringify(published)) {
    problems.push('publishConfig.exports must be exports without "./examples"');
  }

  for (const excluded of EXCLUDED) {
    if (!manifest.files.includes(excluded)) {
      problems.push(`files must exclude ${excluded.slice(1)}: examples are development-only`);
    }
  }

  return problems;
}
