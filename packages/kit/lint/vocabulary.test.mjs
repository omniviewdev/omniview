// @vitest-environment node
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';
import {
  BRAND_KIND_ALLOWANCE,
  BRAND_MARK_ALLOWANCE,
  CATALOG_ALLOWANCE,
  formatFailures,
  isAllowed,
  RATCHET,
  ratchetFailures,
  scanText,
  scanTrees,
} from './vocabulary.mjs';

describe('the real trees', () => {
  it('hold no plugin vocabulary beyond the ratchet in the host, kit or page declarations', () => {
    const hits = scanTrees();
    const failures = ratchetFailures(hits);
    expect(failures, `${formatFailures(hits)}\n${failures.join('\n')}`).toEqual([]);
  });

  it('the ratchet lists only files that exist', () => {
    const files = new Set(scanTrees().map((hit) => hit.file));
    for (const file of Object.keys(RATCHET)) expect(files.has(file), file).toBe(true);
  });
});

describe('ratchetFailures', () => {
  const hit = (file) => ({ file, line: 1, word: 'Pod' });

  it('fails a file that is not listed, on its first word', () => {
    expect(ratchetFailures([hit('a.ts')], {})).toEqual(['a.ts: 1 plugin words, none allowed']);
  });

  it('fails a listed file that gains a word, and one that has none left', () => {
    expect(ratchetFailures([hit('a.ts'), hit('a.ts')], { 'a.ts': 1 })).toEqual([
      'a.ts: 2 plugin words, 1 allowed',
    ]);
    expect(ratchetFailures([], { 'a.ts': 1 })).toEqual([
      'a.ts: no plugin word left, remove it from RATCHET',
    ]);
  });

  it('passes a listed file at or under its allowance', () => {
    expect(ratchetFailures([hit('a.ts')], { 'a.ts': 2 })).toEqual([]);
  });
});

describe('scanText', () => {
  const words = [
    'Pods',
    'pod',
    'kubectl get',
    'namespace',
    'Namespaces',
    'KUBERNETES',
    'k8s',
    'kubeconfig',
    'kube',
  ];
  for (const word of words) {
    it(`flags "${word}"`, () => {
      const hits = scanText(`const a = 1;\n// ${word}\n`, 'x.ts');
      expect(hits).toHaveLength(1);
      expect(hits[0]).toMatchObject({ file: 'x.ts', line: 2 });
    });
  }

  for (const token of [
    'usePods',
    'PodsSkeleton',
    'isPod',
    'podName',
    'KubernetesClient',
    'namespaceName',
    'kubectlVersion',
    'HTMLPod',
  ]) {
    it(`flags the identifier ${token}, reporting the whole token`, () => {
      expect(scanText(`const a = 1;\nexport const x = ${token}(1);\n`, 'x.ts')).toEqual([
        { file: 'x.ts', line: 2, word: token },
      ]);
    });
  }

  it('does not flag ordinary words: cluster, podcast, spod, episode, namespacing, ThemeProvider, Stack', () => {
    expect(
      scanText('a cluster of items; podcast spod episode namespacing ThemeProvider Stack\n'),
    ).toEqual([]);
  });

  it('has no escape comment: the markers of the old scaffolding exempt nothing', () => {
    const text = [
      '// SCAFFOLDING(N19): begin',
      'Pods and kubectl',
      '// SCAFFOLDING(N19): end',
    ].join('\n');
    expect(scanText(text, 'x.ts').map((hit) => [hit.line, hit.word])).toEqual([
      [2, 'Pods'],
      [2, 'kubectl'],
    ]);
  });
});

describe('the brand mark allowance', () => {
  const hit = (file, word) => ({ file, line: 1, word });
  const mark = 'packages/kit/src/components/BrandMark/marks.ts';

  it('lets the brand name stand in the files of the brand marks, and in the page line that maps a kind to one', () => {
    for (const file of [
      mark,
      'packages/kit/src/components/BrandMark/artwork/index.ts',
      'packages/kit/api/kit.api.md',
      'ui-next/shell/credentials-page/core/brands.ts',
      'ui-next/shell/credentials-page/core/brands.test.ts',
    ]) {
      expect(isAllowed(hit(file, 'kubernetes')), file).toBe(true);
      expect(isAllowed(hit(file, 'Kubernetes')), file).toBe(true);
    }

    // The page's table names the id of a built-in kind, `k8s.token`: its first word is `k8s`.
    expect(isAllowed(hit('ui-next/shell/credentials-page/core/brands.ts', 'k8s'))).toBe(true);
    expect(isAllowed(hit(mark, 'k8s'))).toBe(false);
  });

  it('still refuses the word everywhere else, in a lookalike path, and every other plugin word in the same files', () => {
    for (const file of [
      'packages/kit/src/components/KindTile/KindTile.tsx',
      'packages/kit/src/components/BrandMarks/marks.ts',
      'packages/kit/src/components/BrandMark.ts',
      'ui-next/shell/credentials-page/core/catalog.ts',
      'ui-next/shell/Frame.tsx',
    ]) {
      expect(isAllowed(hit(file, 'kubernetes')), file).toBe(false);
    }

    for (const word of ['pods', 'kubectl', 'k8s', 'kubeconfig', 'namespace', 'kubernetesPods']) {
      expect(isAllowed(hit(mark, word)), word).toBe(false);
    }

    for (const word of ['pods', 'kubectl', 'kubeconfig', 'namespace', 'k8sPods']) {
      expect(isAllowed(hit('ui-next/shell/credentials-page/core/brands.ts', word)), word).toBe(
        false,
      );
    }
  });

  it('is what scanTrees applies: the word in a brand mark file passes, the same word one directory over fails', () => {
    const root = mkdtempSync(path.join(tmpdir(), 'vocabulary-brand-'));
    try {
      for (const [file, text] of [
        [mark, "export const id = 'kubernetes';\n"],
        ['packages/kit/src/components/BrandMark/other.ts', 'kubectl\n'],
        ['packages/kit/src/components/Other/other.ts', "export const id = 'kubernetes';\n"],
      ]) {
        mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
        writeFileSync(path.join(root, file), text);
      }

      expect(
        scanTrees(root)
          .map((found) => `${found.file}:${found.word}`)
          .sort(),
      ).toEqual([
        'packages/kit/src/components/BrandMark/other.ts:kubectl',
        'packages/kit/src/components/Other/other.ts:kubernetes',
      ]);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  it('names one word only', () => {
    expect(BRAND_MARK_ALLOWANCE.words).toEqual(['kubernetes']);
    expect(BRAND_KIND_ALLOWANCE.words).toEqual(['kubernetes', 'k8s']);
  });
});

describe('scanTrees on a temporary tree', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'vocabulary-'));
  afterAll(() => rmSync(root, { recursive: true, force: true }));
  const put = (file, text) => {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), text);
  };

  put('packages/kit/src/Probe.tsx', 'export const a = "Pods";\n');
  put('packages/kit/src/probe.css', '.pods { color: red; }\n');
  put('packages/kit/src/ok.ts', 'export const a = "cluster";\n');
  put('packages/kit/lint/probe.mjs', 'kubectl get pods\n');
  put('packages/kit/probes/mock-measure.mjs', "K8s.connections.defaultScope('prod-eu');\n");
  put('packages/kit/node_modules/x/index.js', 'kubectl\n');
  put('packages/kit/dist/x.js', 'kubectl\n');
  // What the API reports are built in, which a run of them leaves behind.
  put('packages/kit/.tool-cache/api-extractor/kit.api.md', 'kubectl\n');
  put('packages/kit/src/notes.txt', 'kubectl\n');
  put('packages/omniviewdev-runtime/pages-v1/index.d.ts', 'export type PodProperties = unknown;\n');
  put('packages/omniviewdev-runtime/src/api.ts', 'export type PodProperties = unknown;\n');
  put('ui-next/shell/Frame.tsx', 'const q = "kubectl get";\n');
  // The places that used to be exempt (the plugin scaffolding, the real-cluster check, the marked regions) are scanned like the rest.
  put('ui-next/k8s/usePods.ts', 'namespace pods kubectl\n');
  put('ui-next/pods/Page.tsx', 'Pods\n');
  put('ui-next/e2e/pods.spec.ts', 'Pods\n');
  put(
    'ui-next/shell/probes/targets.mjs',
    '// SCAFFOLDING(N19): begin\nconst open = "K8s.route.make(\'k8s-resources\')";\n// SCAFFOLDING(N19): end\n',
  );
  // The neutral fixture plugin is a plugin, not the host.
  put(
    'ui-next/plugins/fixture/src/entry.tsx',
    'export const note = "pods of a plugin of its own";\n',
  );
  put('ui-next/plugins/host/PluginHost.tsx', 'export const a = "namespace";\n');

  it('flags the new UI and page declarations, but not unrelated runtime code or exempt directories', () => {
    expect(
      scanTrees(root)
        .map((hit) => `${hit.file}:${hit.line}:${hit.word}`)
        .sort(),
    ).toEqual(
      [
        'packages/kit/src/Probe.tsx:1:Pods',
        'packages/kit/src/probe.css:1:pods',
        'packages/omniviewdev-runtime/pages-v1/index.d.ts:1:PodProperties',
        'ui-next/e2e/pods.spec.ts:1:Pods',
        'ui-next/k8s/usePods.ts:1:namespace',
        'ui-next/k8s/usePods.ts:1:pods',
        'ui-next/k8s/usePods.ts:1:kubectl',
        'ui-next/pods/Page.tsx:1:Pods',
        'ui-next/plugins/host/PluginHost.tsx:1:namespace',
        'ui-next/shell/Frame.tsx:1:kubectl',
        'ui-next/shell/probes/targets.mjs:2:K8s',
        'ui-next/shell/probes/targets.mjs:2:k8s',
      ].sort(),
    );
  });

  it('says where the vocabulary goes', () => {
    const message = formatFailures(scanTrees(root));
    expect(message).toContain('packages/kit/src/Probe.tsx:1:Pods');
    expect(message).toContain('decision A13');
    expect(message).toContain("the plugin's own repository");
  });

  it('a missing tree is skipped', () => {
    expect(scanTrees(path.join(root, 'nothing-here'))).toEqual([]);
  });
});

describe('the catalog of credential kinds', () => {
  const root = mkdtempSync(path.join(tmpdir(), 'vocabulary-catalog-'));
  afterAll(() => rmSync(root, { recursive: true, force: true }));
  const put = (file, text) => {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), text);
  };

  const WORDS = 'A Kubernetes bearer token, made with kubectl, from a kubeconfig.\n';
  for (const file of CATALOG_ALLOWANCE.files) put(file, WORDS);
  // The same words anywhere else are refused: beside the catalog, under another name or extension, in another page, in the kit.
  const REFUSED = [
    'ui-next/shell/credentials-page/core/words.ts',
    'ui-next/shell/credentials-page/core/kinds.tsx',
    'ui-next/shell/credentials-page/core/gallery.ts',
    'ui-next/shell/credentials-page/Gallery.tsx',
    'ui-next/shell/other-page/core/kinds.ts',
    'packages/kit/src/kinds.ts',
  ];
  for (const file of REFUSED) put(file, WORDS);

  it('lets the files of the catalog name the products, and refuses the same words in every other file', () => {
    const files = new Set(scanTrees(root).map((hit) => hit.file));
    expect([...files].sort()).toEqual([...REFUSED].sort());
    for (const file of CATALOG_ALLOWANCE.files) expect(files.has(file), file).toBe(false);
  });

  it('lets only the words of those products stand in the catalog, and no other plugin word', () => {
    const hit = (file, word) => ({ file, line: 1, word });
    for (const file of CATALOG_ALLOWANCE.files) {
      for (const word of ['Kubernetes', 'k8s', 'kubectl', 'kubeconfig'])
        expect(isAllowed(hit(file, word)), `${file} ${word}`).toBe(true);
      for (const word of ['pods', 'namespace', 'kube', 'kubernetesPods', 'k8sNamespace'])
        expect(isAllowed(hit(file, word)), `${file} ${word}`).toBe(false);
    }
  });

  it('names exact files of the credentials page, never a directory or a pattern', () => {
    for (const file of CATALOG_ALLOWANCE.files) {
      expect(file, file).toMatch(/^ui-next\/shell\/credentials-page\/core\/kinds(?:\.test)?\.ts$/);
    }
  });
});
