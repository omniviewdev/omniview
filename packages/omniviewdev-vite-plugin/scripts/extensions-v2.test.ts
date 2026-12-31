import assert from 'node:assert/strict';
import {
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  realpathSync,
  rmSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import { factSetFits } from '../../omniviewdev-runtime/src/ui/extensions/outletTests';
import { prepareExtensions } from '../src/extensions/build';
import { omniviewBundleV1 } from '../src/index';
import {
  OWNER,
  PEER,
  POINTS,
  RUNTIME,
  SDK,
  compile as compileWith,
  features,
  json,
  modulesOf,
  owner,
  ownerProject,
  packOwnerContract,
  peerDescriptor,
  peerProject,
  read,
  views,
  tenThings,
  write,
} from './fixtures/extension-pair';
import { lowerLinked, lowerValue, lowerWhen } from '../src/extensions/lower';

const version = '1.4.0-rc.1+packed';
const base = mkdtempSync(path.join(tmpdir(), 'omniview packed extensions '));
const modules = modulesOf(base);
const compile = (root: string) => compileWith(root, () => omniviewBundleV1());

before(() => packOwnerContract(base, version, 'original'));
after(() => rmSync(base, { recursive: true, force: true }));
const assets = (root: string) => path.join(root, 'package-output/assets');
const files = (root: string) => readdirSync(assets(root)).sort();

function deps(code: string): string[] {
  const match = /^System\.register\((\[[^\]]*\]),\s*\(?function\b/.exec(code);
  assert.ok(match, 'expected anonymous System.register');
  return JSON.parse(match[1].replaceAll("'", '"'));
}

test('catalogue locators identify the actual packed root re-export; pages keep their normal entry', async () => {
  const root = ownerProject(base);
  write(path.join(root, 'src/entry.ts'), `export const contributionV1 = { schemaVersion: 1 };`);
  await compile(root);
  assert.deepEqual(files(root), ['entry.js', 'extensions.v2.json']);
  const {
    points: records,
    offers,
    bindings,
  } = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(
    records.map((r: { contract: unknown }) => r.contract),
    ['cpu', 'details', 'terminal', 'sidebar', 'legacy', 'where'].map((name) => ({
      package: POINTS,
      version,
      export: name,
    })),
  );
  assert.deepEqual(records[0], {
    id: 'cpu',
    label: 'CPU',
    placement: 'overview-section',
    kind: 'section',
    protocol: `${OWNER}/cpu@1`,
    fields: { used: 'number', capacity: 'number' },
    schema: { label: 'string', value: 'string' },
    contract: records[0].contract,
  });
  assert.deepEqual(records[4], {
    id: 'legacy',
    label: 'Legacy',
    placement: 'overview-section',
    kind: 'section',
    protocol: `${OWNER}/legacy@1`,
    fields: { used: 'number' },
    schema: { label: 'string', value: 'string' },
    contract: records[4].contract,
  });
  assert.deepEqual(records[5], {
    id: 'where',
    label: 'Where',
    placement: 'overview-section',
    kind: 'section',
    protocol: `${OWNER}/where@1`,
    fields: { name: 'string', zone: 'string' },
    optional: ['zone'],
    schema: { label: 'string', value: 'string' },
    contract: records[5].contract,
  }); // A section may leave a fact out, as a tab and a menu may.
  assert.deepEqual(
    [records[3].fields, records[3].optional],
    [{ capabilities: 'list' }, ['capabilities']],
  ); // A sidebar may publish a list fact, and the tab and the menu carry one too.
  assert.equal(records[1].fields.tags, 'list');
  assert.deepEqual(offers, []);
  assert.deepEqual(bindings, []);
});

test('route-less peer ships distinct anonymous modules, pinned declarations, and explicit conditional edges', async () => {
  const root = peerProject(base);
  await compile(root);
  assert.deepEqual(files(root), ['extensions.js', 'extensions.v2.json', 'views.js']);
  assert.equal(Reflect.has(globalThis, '__packagerEvaluated'), false);
  const data = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(Object.keys(data), ['schemaVersion', 'id', 'points', 'offers', 'bindings']);
  assert.deepEqual(data.points, []);
  assert.equal(data.offers.length, 20);
  assert.deepEqual(data.offers[1].action, {
    kind: 'openView',
    point: `${OWNER}/sidebar`,
    offer: 'tools-view',
  });
  assert.deepEqual(data.offers[2].action, {
    kind: 'openView',
    point: `${OWNER}/tabs`,
    offer: 'detail',
  });
  assert.deepEqual(data.bindings[0], {
    offer: 'note',
    target: `${OWNER}/actions`,
    when: [
      { field: 'kind', equals: 'Thing' },
      { field: 'manager', equals: 'tools' },
    ],
  });
  assert.deepEqual(
    data.bindings.filter((binding: { offer: string }) =>
      ['gated-tab', 'gated-tool', 'loaded-tool', 'spare'].includes(binding.offer),
    ),
    [
      { offer: 'gated-tab', target: `${OWNER}/tabs`, when: [{ field: 'tags', includes: 'on' }] },
      {
        offer: 'gated-tool',
        target: `${OWNER}/sidebar`,
        when: [{ field: 'capabilities', includes: 'tier=one' }],
      },
      {
        offer: 'loaded-tool',
        target: `${OWNER}/sidebar`,
        when: [{ field: 'capabilities', includes: 'loaded' }],
      },
      { offer: 'spare', target: `${OWNER}/tabs`, when: [{ field: 'tags', includes: 'on' }] },
    ],
  );
  // The card of the owner's section whose zone it may not know requests it with the fact it always knows, and the offer carries the same definition as the point, optional facts included.
  assert.deepEqual(
    data.offers.find((offer: { id: string }) => offer.id === 'zone'),
    {
      id: 'zone',
      label: 'Zone',
      requests: ['name', 'zone'],
      kind: 'section',
      protocol: `${OWNER}/where@1`,
      fields: { name: 'string', zone: 'string' },
      optional: ['zone'],
      schema: { label: 'string', value: 'string' },
    },
  );
  assert.deepEqual(
    data.bindings.find((binding: { offer: string }) => binding.offer === 'zone'),
    { offer: 'zone', target: `${OWNER}/where` },
  );
  // A command is a feature export, with the confirmation it declares in the manifest's own words; one with no confirmation has none.
  const commands = Object.fromEntries(
    data.offers
      .filter((offer: { action?: { kind: string } }) => offer.action?.kind === 'command')
      .map((offer: { id: string; action: unknown }) => [offer.id, offer.action]),
  );
  assert.deepEqual(commands, {
    probe: { kind: 'command' },
    refuse: { kind: 'command' },
    purge: {
      kind: 'command',
      confirm: {
        title: 'Purge the cache',
        body: 'Everything the peer cached is lost.',
        verb: 'Purge',
        destructive: true,
      },
    },
    sweep: {
      kind: 'command',
      confirm: {
        title: 'Sweep the cache',
        body: 'Everything the peer swept is lost.',
        verb: 'Sweep',
        destructive: true,
      },
    }, // An item's command, which is a second export of the item.
  });
  assert.deepEqual(
    data.bindings.find((binding: { offer: string }) => binding.offer === 'purge'),
    { offer: 'purge', target: `${OWNER}/actions`, when: [{ field: 'kind', equals: 'Task' }] },
  );
  // An item names the host's protocol and nothing of its definition, is bound to the host's point by its target and has no contract locator; its feature is a features export like any other.
  assert.deepEqual(
    data.offers.filter((offer: { kind: string }) => offer.kind === 'item'),
    [
      {
        id: 'pulse',
        label: 'Peer pulse',
        requests: ['plugin'],
        order: 10,
        action: { kind: 'info' },
        protocol: 'host/status-item@1',
        kind: 'item',
      },
      {
        id: 'alerts',
        label: 'Peer alerts',
        requests: ['plugin'],
        action: { kind: 'openView', point: `${OWNER}/sidebar`, offer: 'tools-view' },
        protocol: 'host/top-item@1',
        kind: 'item',
      },
      {
        id: 'sweep',
        label: 'Peer sweep',
        requests: ['connection'],
        order: 20,
        action: {
          kind: 'command',
          confirm: {
            title: 'Sweep the cache',
            body: 'Everything the peer swept is lost.',
            verb: 'Sweep',
            destructive: true,
          },
        },
        protocol: 'host/status-item@1',
        kind: 'item',
      },
    ],
  );
  assert.deepEqual(
    data.bindings.filter((binding: { offer: string }) =>
      ['pulse', 'alerts', 'sweep'].includes(binding.offer),
    ),
    [
      { offer: 'pulse', target: 'host/status-bar' },
      { offer: 'alerts', target: 'host/top-bar' },
      { offer: 'sweep', target: 'host/status-bar' },
    ],
  );
  const exported = read(path.join(assets(root), 'extensions.js'));
  assert.ok(
    exported.includes('pulse') && exported.includes('alerts'),
    'the features module exports the watch of each item',
  );
  assert.ok(
    exported.includes('sweepCommand'),
    'and the command of the item that carries one, under its id and the word Command',
  );
  assert.deepEqual(deps(read(path.join(assets(root), 'extensions.js'))), [RUNTIME]); // The commands read their own plugin's backend through the curated runtime entry.
  assert.deepEqual(deps(read(path.join(assets(root), 'views.js'))).sort(), [
    RUNTIME,
    'react',
    'react/jsx-runtime',
  ]); // The view reads its own plugin's data (the Edges tab), so it imports the curated runtime entry.
  assert.ok(read(path.join(assets(root), 'views.js')).includes('tools-view'));
});

// An archive is public to anyone who can install the plugin, and the publishing workflow refuses a script with line comments.
test("the role modules carry none of the author's comments, keep what a licence asks for, and change nothing that only looks like a comment", async () => {
  const root = peerProject(base);
  const added = [
    '/*! Peer, under the MIT licence */',
    "Reflect.set(globalThis, '__one', 'https://example.com/*kept*/'); // SECRET-NOTE after a statement",
    '/** @license Peer too */',
    "Reflect.set(globalThis, '__two', /* SECRET-NOTE inside */ `// kept ${1 /* SECRET-NOTE in a template */}`);",
    '/** SECRET-NOTE as documentation */',
    "Reflect.set(globalThis, '__three', /\\/\\*kept\\*\\//);",
    'export function hidden() {',
    '  // SECRET-NOTE alone in a block',
    '}',
    "Reflect.set(globalThis, '__four', hidden);",
    '//! Peer in a line */ and after',
    "Reflect.set(globalThis, '__five', 5); // @license Peer at a line end",
    '// SECRET-NOTE at the end',
  ].join('\n');
  for (const name of ['features.ts', 'views.tsx']) {
    const file = path.join(root, 'src', name);
    write(file, `${read(file)}\n${added.replace('export function', 'function')}\n`);
  }
  await compile(root);
  for (const asset of ['extensions.js', 'views.js']) {
    const code = read(path.join(assets(root), asset));
    assert.doesNotMatch(code, /SECRET-NOTE/, asset);
    assert.doesNotMatch(code, /^\s*\/\/(?! kept)/m, asset);
    // A licence that was a line comment is kept as a block: the publishing workflow takes a line that starts with `//` for source. What would end the block early is opened.
    for (const block of [
      '/*! Peer in a line * / and after */',
      '/* @license Peer at a line end */',
    ]) {
      assert.ok(code.includes(block), `${asset}: ${block}\n${code}`);
    }
    for (const kept of [
      '/*! Peer, under the MIT licence */',
      '/** @license Peer too */',
      'https://example.com/*kept*/',
      '`// kept ${1',
      '/\\/\\*kept\\*\\//',
    ]) {
      assert.ok(code.includes(kept), `${asset}: ${kept}\n${code}`);
    }
  }
});

test('a contributor project with no package.json that pins its contract says which file to write and what it must hold, and is not a bare ENOENT', async () => {
  const root = peerProject(base);
  rmSync(path.join(root, 'package.json'));
  await assert.rejects(compile(root), (error: Error) => {
    assert.match(
      error.message,
      new RegExp(
        `Omniview extensions v2: ${POINTS}: expected .*[/\\\\]ui[/\\\\]package\\.json, the package\\.json of this UI project, to exist and to list ${POINTS} in "dependencies" at the exact version that is installed`,
      ),
    );
    assert.doesNotMatch(error.message, /ENOENT/);
    return true;
  });
});

// A file that is there and cannot be used is not "missing": the sentence says the file and what it must hold, as for a missing one, and gives the reason that the file gave (a syntax error with its place, a refusal of the system), so that its author is not told to write what exists.
for (const [what, spoil] of [
  ['a trailing comma', (file: string) => write(file, read(file).replace(/}$/, ',}'))],
  [
    'a directory in its place',
    (file: string) => {
      rmSync(file);
      mkdirSync(file);
    },
  ],
] as const) {
  test(`a contributor project whose package.json cannot be used (${what}) says the file, what it must hold and the reason the file gave, and not that the file is missing`, async () => {
    const root = peerProject(base);
    const file = path.join(root, 'package.json');
    spoil(file);
    let reason = '';
    try {
      JSON.parse(read(file));
    } catch (error) {
      reason = (error as Error).message;
    }

    assert.notEqual(reason, '', 'the file must give a reason');
    await assert.rejects(compile(root), (error: Error) => {
      assert.match(
        error.message,
        new RegExp(
          `Omniview extensions v2: ${POINTS}: could not read .*[/\\\\]ui[/\\\\]package\\.json, the package\\.json of this UI project \\(`,
        ),
      );
      assert.ok(
        error.message.includes(
          `(${reason}), which must be valid JSON that lists ${POINTS} in "dependencies" at the exact version that is installed`,
        ),
        `the sentence gives the file's own reason (${reason}): ${error.message}`,
      );
      assert.doesNotMatch(error.message, /to exist/);
      return true;
    });
  });
}

test('failed role build leaves old assets intact; successful role and page removal retire stale files', async () => {
  const root = peerProject(base);
  const entry = path.join(root, 'src/entry.ts');
  write(entry, `export const contributionV1 = {schemaVersion:1};`);
  await compile(root);
  const before = files(root).map((name) => [name, read(path.join(assets(root), name))]);
  write(path.join(root, 'src/features.ts'), features + '\nexport const extra = () => 1;');
  await assert.rejects(compile(root), /emitted named exports/);
  assert.deepEqual(
    files(root).map((name) => [name, read(path.join(assets(root), name))]),
    before,
  );
  rmSync(entry);
  for (const name of ['views.tsx', 'features.ts']) rmSync(path.join(root, 'src', name));
  write(
    path.join(root, 'src/extension.ts'),
    `import {definePlugin} from '${SDK}';export default definePlugin({id:'${PEER}'});`,
  );
  await compile(root);
  assert.deepEqual(files(root), ['extensions.v2.json']);
  rmSync(path.join(root, 'src/extension.ts'));
  rmSync(path.join(root, 'tsconfig.json')); // Pages-only builds acquire no extension compiler requirements.
  write(entry, `export const contributionV1 = {schemaVersion:1};`);
  write(path.join(assets(root), 'keep.txt'), 'unrelated');
  await compile(root);
  assert.deepEqual(files(root), ['entry.js', 'keep.txt']);
});

test('static metadata rejects deep imports, invented references, unchecked syntax, ranges and wrong owner', async () => {
  const root = ownerProject(base);
  const descriptor = path.join(root, 'src/extension.ts');
  for (const [invalid, reason] of [
    [owner.replace(`'${POINTS}'`, `'${POINTS}/dist/points.js'`), /public package root/],
    [owner.replace('points:[cpu,', 'points:[{...cpu},'), /actual named export/],
    [owner.replace('points:[cpu,', 'points:[(cpu as typeof cpu),'), /type assertion/],
    [owner.replace('points:[cpu,', 'points:[(() => cpu)(),'), /dynamic expression/],
    [
      owner +
        '\nconst ignored = (() => { Reflect.set(globalThis, "badDescriptor", true); return 1; })();',
      /dynamic expression/,
    ],
    [
      owner.replace(`id:'${OWNER}'`, "get id() { throw new Error('getter executed'); }"),
      /accessors/,
    ],
    [owner.replace(`id:'${OWNER}'`, "id:'other'"), /match plugin.yaml/],
  ] as const) {
    write(descriptor, invalid);
    await assert.rejects(compile(root), reason);
    assert.equal(Reflect.has(globalThis, 'badDescriptor'), false);
  }
  write(descriptor, owner);
  json(path.join(root, 'package.json'), { type: 'module', dependencies: { [POINTS]: '^1.4.0' } });
  await assert.rejects(compile(root), /pinned to the installed exact version/);
  assert.equal(existsSync(path.join(assets(root), 'extensions.v2.json')), false);
});

test('wrong role, missing or surplus executable, type-only export and narrower host props fail before delivery', async () => {
  const root = peerProject(base);
  const body = path.join(root, 'src/views.tsx');
  for (const [change, reason] of [
    [
      views.replace(
        "function Tools(_props: ViewProps<Offers['tools-view']>)",
        'function Tools(_props: {input: {required: string}})',
      ),
      /TS2344/,
    ],
    [views.replace('function Detail(', 'async function Detail('), /TS2344/],
    [
      views.replace(
        "export { Tools as 'tools-view', Detail as detail, Broken as broken };",
        "export { Tools as 'tools-view', Broken as broken }; export type detail = typeof Detail;",
      ),
      /TS/,
    ],
    [views + '\nexport { Tools as note };', /emitted named exports/],
  ] as const) {
    write(body, change);
    await assert.rejects(compile(root), reason);
  }
  write(body, views);
  write(
    path.join(root, 'src/features.ts'),
    features.replace("input: OfferInput<Offers['note']>", 'input: {manager:string}'),
  );
  await assert.rejects(compile(root), /TS2344/);
  rmSync(path.join(root, 'src/features.ts'));
  await assert.rejects(compile(root), /expected src\/features.ts/);
});

test("a command takes the host's context and answers its outcome, and nothing else: the shape of a plain feature, a surplus member and an answer that is not an outcome fail before delivery", async () => {
  const root = peerProject(base),
    featureFile = path.join(root, 'src/features.ts');
  const refuse =
    "export async function refuse(_input: OfferInput<Offers['refuse']>): OfferResult<Offers['refuse']> { return {ok: false, reason: 'The fixture refuses on purpose.'}; }";
  assert.ok(
    features.includes(refuse),
    "the fixture's failing command is the one these variants replace",
  );
  for (const [change, what] of [
    [
      features
        .replace('context: CommandContextV1', 'signal: AbortSignal')
        .replace('context.signal', 'signal'),
      "a plain feature's signal in the place of the context",
    ],
    [
      features.replace(
        refuse,
        "export function refuse() { return {ok: false as const, reason: 'no'}; }",
      ),
      'a plain object where a promise of an outcome is answered',
    ],
    [
      features.replace(refuse, "export async function refuse() { return {text: 'no'}; }"),
      'the answer of an information item',
    ],
    [
      features.replace(
        refuse,
        'export async function refuse() { return {ok: true as const, message: 5}; }',
      ),
      'a message that is not text',
    ],
    [
      features.replace(
        refuse,
        "export async function refuse() { const answer = {ok: false as const, reason: 'no', retry: true}; return answer; }",
      ),
      'a member that an outcome does not have, in an answer whose type the function infers',
    ],
  ] as const) {
    write(featureFile, change);
    await assert.rejects(compile(root), /TS2344/, what);
  }
  write(
    featureFile,
    features.replace(
      refuse,
      "export async function refuse(): OfferResult<Offers['refuse']> { return {ok: true}; }",
    ),
  );
  await compile(root); // An outcome with no message is the SDK's own.
});

test('closed module graphs reject forbidden transitive imports, loaders, non-code assets and oversized modules', async () => {
  const root = peerProject(base);
  const featureFile = path.join(root, 'src/features.ts'),
    privateFile = path.join(root, 'src/private.ts'),
    original = read(privateFile);
  for (const [extra, reason] of [
    [`\nimport {createElement} from 'react'; void createElement;`, /allowed public package/],
    [`\nexport const more = () => import('./features.js');`, /dynamic imports/],
    [`\nconst asset = new URL('./more.css', import.meta.url); void asset;`, /module loaders/],
  ] as const) {
    write(privateFile, original + extra);
    await assert.rejects(compile(root), reason);
  }
  write(privateFile, original);
  const body = path.join(root, 'src/views.tsx');
  write(body, views + `\nimport {hostPoints} from '${SDK}'; void hostPoints;`);
  await assert.rejects(compile(root), /allowed public package/);
  write(path.join(root, 'src/global.d.ts'), "declare module '*.css';");
  write(path.join(root, 'src/style.css'), 'p {color:red}');
  write(body, views + "\nimport './style.css';");
  await assert.rejects(compile(root), /local module|local code module/);
  write(body, views);
  write(featureFile, features.replace("label:'Used'", `label:'${'x'.repeat(1024 * 1024)}'`));
  await assert.rejects(compile(root), /exceeds 1 MiB/);
  write(featureFile, features);
  write(body, views + "\nimport 'react/jsx-dev-runtime';");
  await assert.rejects(compile(root), /allowed public package/);
});

test('what each role of a release build may import', async () => {
  const root = peerProject(base),
    body = path.join(root, 'src/views.tsx'),
    featureFile = path.join(root, 'src/features.ts');
  // A kit that resolves and type-checks, so that what refuses it is the role's list.
  json(path.join(modules, '@omniviewdev/kit/package.json'), {
    name: '@omniviewdev/kit',
    version: '0.0.0',
    type: 'module',
    exports: { '.': { types: './index.d.ts' } },
  });
  write(path.join(modules, '@omniviewdev/kit/index.d.ts'), 'export {};');
  const asked = [
    'react',
    'react/jsx-runtime',
    'react/compiler-runtime',
    'react/jsx-dev-runtime',
    '@omniviewdev/kit',
    RUNTIME,
  ];
  const builds = async (file: string, text: string, specifier: string): Promise<boolean> => {
    write(file, `${text}\nimport '${specifier}';`);
    try {
      await compile(root);
      return true;
    } catch (error) {
      assert.match(String(error), /allowed public package/, specifier);
      return false;
    } finally {
      write(file, text);
    }
  };
  const viewNames: string[] = [],
    featureNames: string[] = [];
  for (const specifier of asked) {
    if (await builds(body, views, specifier)) viewNames.push(specifier);
    if (await builds(featureFile, features, specifier)) featureNames.push(specifier);
  }

  assert.deepEqual(viewNames, [
    'react',
    'react/jsx-runtime',
    'react/compiler-runtime',
    '@omniviewdev/kit',
    RUNTIME,
  ]);
  assert.deepEqual(featureNames, [RUNTIME]);
});

test('what each role of a development build may import', async () => {
  // Real paths, as Vite hands them to the packager: the temporary directory is a link on macOS.
  const root = realpathSync(peerProject(base)),
    body = path.join(root, 'src/views.tsx'),
    featureFile = path.join(root, 'src/features.ts');
  json(path.join(modules, '@omniviewdev/kit/package.json'), {
    name: '@omniviewdev/kit',
    version: '0.0.0',
    type: 'module',
    exports: { '.': { types: './index.d.ts' } },
  });
  write(path.join(modules, '@omniviewdev/kit/index.d.ts'), 'export {};');
  const asked = [
    'react',
    'react/jsx-runtime',
    'react/compiler-runtime',
    'react/jsx-dev-runtime',
    '@omniviewdev/kit',
    RUNTIME,
  ];
  const builds = async (file: string, text: string, specifier: string): Promise<boolean> => {
    write(file, `${text}\nimport '${specifier}';`);
    try {
      await prepareExtensions(root, path.join(root, 'src/extension.ts'), true, () => {});
      return true;
    } catch (error) {
      assert.match(String(error), /allowed public package/, specifier);
      return false;
    } finally {
      write(file, text);
    }
  };
  const viewNames: string[] = [],
    featureNames: string[] = [];
  for (const specifier of asked) {
    if (await builds(body, views, specifier)) viewNames.push(specifier);
    if (await builds(featureFile, features, specifier)) featureNames.push(specifier);
  }

  assert.deepEqual(viewNames, asked);
  assert.deepEqual(featureNames, [RUNTIME]);
});

test('a view and a feature may import the curated runtime entry, and no other path of the runtime', async () => {
  const root = peerProject(base),
    body = path.join(root, 'src/views.tsx'),
    featureFile = path.join(root, 'src/features.ts');
  write(
    featureFile,
    features
      .replace(
        "import { build, format } from './private.js';",
        `import { build, format } from './private.js';\nimport { jsonToValue } from '${RUNTIME}';`,
      )
      .replace(
        "{label:'Legacy',value:format(input.used)}",
        "{label:'Legacy',value:String(jsonToValue(input.used).kind)}",
      ),
  );
  await compile(root);
  assert.deepEqual(deps(read(path.join(assets(root), 'extensions.js'))), [RUNTIME]);
  assert.deepEqual(deps(read(path.join(assets(root), 'views.js'))).sort(), [
    RUNTIME,
    'react',
    'react/jsx-runtime',
  ]);
  // Any other path of the runtime is refused, and the sentence names it: a path the package has by the packager's allowlist, and one it does not have by the type checker (TS2882) before the packager looks.
  const refusing = (specifier: string) => (error: unknown) =>
    error instanceof Error &&
    /allowed public package|TS2882/.test(error.message) &&
    error.message.includes(`'${specifier}'`);
  for (const specifier of [
    '@omniviewdev/runtime',
    '@omniviewdev/runtime/api',
    '@omniviewdev/runtime/ui/v1',
    `${RUNTIME}/deep`,
    '@omniviewdev/runtime/dist/ui/v2.js',
    SDK,
  ]) {
    write(featureFile, features + `\nimport '${specifier}';`);
    await assert.rejects(compile(root), refusing(specifier), `a feature that imports ${specifier}`);
    write(featureFile, features);
    write(body, views + `\nimport '${specifier}';`);
    await assert.rejects(compile(root), refusing(specifier), `a view that imports ${specifier}`);
    write(body, views);
  }

  // Owner-page capabilities are refused by name before contribution code can run.
  for (const [file, text] of [
    [body, views],
    [featureFile, features],
  ] as const) {
    for (const [name, type] of [
      ['RunLine', 'RunLineProps'],
      ['callAction', 'CallActionOptions'],
      ['createObject', 'CreateOptions'],
      ['extensionRootOf', 'ExtensionRootV1'],
      ['newPress', 'CreateOptions'],
      ['openResource', 'OpenedResource'],
      ['pluginData', 'PluginData'],
      ['runAction', 'ActionOutcome'],
      ['telemetry', 'PluginTelemetry'],
      ['useRun', 'RunView'],
      ['useRuns', 'RunView'],
    ] as const) {
      for (const statement of [
        `import { ${name} } from '${RUNTIME}'; void ${name};`,
        `import { ${name} as root } from '${RUNTIME}'; void root;`,
        `export { ${name} } from '${RUNTIME}';`,
      ]) {
        write(file, `${text}\n${statement}`);
        await assert.rejects(
          compile(root),
          new RegExp(`gives a contribution no ${name}:`),
          `${path.basename(file)}: ${statement}`,
        );
      }

      // A contribution that would open a resource is told what to write in its place.
      if (name === 'openResource') {
        write(file, `${text}\nimport { openResource } from '${RUNTIME}'; void openResource;`);
        await assert.rejects(
          compile(root),
          /gives a contribution no openResource: .*`Link` with `to=\{\{ linked: handle \}\}`/,
        );
      }

      write(
        file,
        `${text}\nimport type { ${type} } from '${RUNTIME}'; export type Held = ${type};`,
      );
      await compile(root); // The type of the value is not the value: a type-only import goes through.
      write(file, text);
    }
  }
});

test('switching between scalar-only and view-only peers removes obsolete role assets', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src');
  rmSync(path.join(src, 'views.tsx'));
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer} from '${SDK}';import {cpu} from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{fact:defineOffer(cpu,{label:'Fact'})}});`,
  );
  write(path.join(src, 'features.ts'), `export const fact = () => ({label:'Fact', value:'0'});`);
  await compile(root);
  assert.deepEqual(files(root), ['extensions.js', 'extensions.v2.json']);
  rmSync(path.join(src, 'features.ts'));
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer} from '${SDK}';import {sidebar, terminal} from '${POINTS}';
    const panel = defineOffer(sidebar,{label:'Panel'});
    const open = defineOffer(terminal,{label:'Open',opens:'panel'});
    export default definePlugin({id:'${PEER}', offers:{panel,open}});`,
  );
  write(path.join(src, 'views.tsx'), `export function panel() { return null; }`);
  await compile(root);
  assert.deepEqual(files(root), ['extensions.v2.json', 'views.js']);
});

test('an action-only peer ships only a manifest and cannot inject action fields', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    file = path.join(src, 'extension.ts');
  rmSync(path.join(src, 'views.tsx'));
  rmSync(path.join(src, 'features.ts'));
  const descriptor = `import {definePlugin, defineOffer} from '${SDK}';import {terminal} from '${POINTS}';
    const restart = defineOffer(terminal,{label:'Restart',action:{kind:'action',id:'cache/restart'}});
    export default definePlugin({id:'${PEER}', offers:{default:restart}});`;
  write(file, descriptor);
  await compile(root);
  assert.deepEqual(files(root), ['extensions.v2.json']);
  const manifest = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(manifest.offers[0].action, { kind: 'action', id: 'cache/restart' });
  assert.deepEqual(manifest.bindings, [{ offer: 'default', target: `${OWNER}/actions` }]);

  write(file, descriptor.replace("id:'cache/restart'", "id:'cache/restart',params:{force:true}"));
  await assert.rejects(compile(root), /action|params/);
});

test('bindings use the complete external point and the canonical same-contributor destination check', async () => {
  const root = peerProject(base),
    file = path.join(root, 'src/extension.ts');
  for (const [change, reason] of [
    [
      peerDescriptor
        .replace("defineOffer(sidebar, {label:'Tools'})", "defineOffer(sidebar, {label:'Tools'})")
        .replace(
          "defineOffer(sidebar, {label:'Tools'",
          "defineOffer(sidebar, {label:'Tools', when:{facts:{x:0}}",
        ),
      /offer "tools-view": when\.facts\.x: requests does not list "x"/,
    ],
    [
      peerDescriptor.replace("label:'Open', opens:'tools-view'", "label:'Open', opens:'nothing'"),
      /offer "show": opens: "nothing" is no view offer of this plugin/,
    ],
    [
      peerDescriptor.replace("label:'Open', opens:'tools-view'", "label:'Open', opens:'note'"),
      /offer "show": opens: "note" is no view offer of this plugin/,
    ],
    [
      peerDescriptor.replace(
        "label:'Open', opens:'tools-view'",
        "label:'Open', opens:'tools-view', action:{kind:'info'}",
      ),
      /it opens a view or has an action, not both/,
    ],
  ] as const) {
    write(file, change);
    await assert.rejects(compile(root), reason);
  }
});

test("an item offer is bound to the SDK's own point of the host with its own builder, and its feature watches and emits what the point answers", async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts'),
    featureFile = path.join(src, 'features.ts');
  const items = (item: string) => `import {definePlugin, defineOffer, hostPoints} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ pulse: ${item} }});`;
  const pulse = `defineOffer(hostPoints.statusBar,{label:'Pulse',requests:['plugin'],when:{facts:{plugin:'aws'}},order:5,action:{kind:'info'}})`;
  const watch = (
    emitted: string,
  ) => `import type plugin from './extension.js'; import type {ItemWatchV1} from '${SDK}';
    export const pulse: ItemWatchV1<typeof plugin.offers.pulse> = (input, emit) => { emit(${emitted}); };`;
  write(descriptor, items(pulse));
  write(featureFile, watch("{text: input.plugin ?? 'none'}"));
  write(path.join(src, 'views.tsx'), 'export {};');
  await compile(root);
  const { offers, bindings } = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(offers, [
    {
      id: 'pulse',
      label: 'Pulse',
      requests: ['plugin'],
      order: 5,
      action: { kind: 'info' },
      protocol: 'host/status-item@1',
      kind: 'item',
    },
  ]);
  assert.deepEqual(bindings, [
    { offer: 'pulse', target: 'host/status-bar', when: [{ field: 'plugin', equals: 'aws' }] },
  ]);
  assert.deepEqual(files(root), ['extensions.js', 'extensions.v2.json']);
  for (const [change, reason] of [
    // What looks like a point of the host and is not the SDK's own data is nobody's point.
    [
      items(pulse.replace('hostPoints.statusBar', "{...hostPoints.statusBar, label:'Bar'}")),
      /expected the actual named export of a pinned public contract package/,
    ],
    [
      items(pulse.replace("{kind:'info'}", "{kind:'action',id:'cache/restart'}")),
      /action of offer "pulse": expected a kind that status-bar takes \(info, openView, command\)/,
    ],
    [
      items(pulse.replace("requests:['plugin']", "requests:['plugin','uid']")),
      /requests of offer "pulse": expected distinct keys declared in fields/,
    ],
    [
      items(pulse.replace('order:5', "order:'5'")),
      /order of offer "pulse": expected a whole number from 0 to 100/,
    ],
    [
      items(pulse.replace('order:5', 'order:101')),
      /order of offer "pulse": expected a whole number from 0 to 100/,
    ],
    [
      items(pulse.replace('order:5', 'targets:[hostPoints.topBar]')),
      /defineOffer: unexpected member/,
    ],
  ] as const) {
    write(descriptor, change);
    await assert.rejects(compile(root), reason);
  }
  write(descriptor, items(pulse));
  write(featureFile, watch('{text: 5}'));
  await assert.rejects(compile(root), /features\.ts:\d+:\d+: TS2322/); // An item that emits what its point does not answer, under the type that says what it answers.
  write(featureFile, watch("{icon: 'bell', tip: 'Alerts'}"));
  await assert.rejects(compile(root), /features\.ts:\d+:\d+: TS23\d\d/); // The status bar's answer is a text; an icon and a tip are the top bar's.
  // And without that type: the packager holds the export to it, as it holds any other.
  write(
    featureFile,
    `export const pulse = (_input: unknown, emit: (value: { text: number }) => void) => { emit({ text: 5 }); };`,
  );
  await assert.rejects(
    compile(root),
    /features\.ts: pulse is not what offer "pulse" calls.*TS2344/,
  );
  write(
    featureFile,
    `export const pulse = (_input: unknown, emit: (value: { text: string } | undefined) => void) => { emit(undefined); };`,
  );
  await compile(root);
});

test('a form the manifest cannot say is refused with a sentence, and nothing is dropped or split', () => {
  const lent = (owner: string) => ({ owner, provider: owner, type: 'widgets:/cogs' });
  const when = (written: unknown) => () => lowerWhen('card', written, ['kind', 'tags', 'd', 'e']);
  const linked = (written: unknown) => () => lowerLinked('card', written);
  const value = (written: unknown) => () => lowerValue('card', written);
  for (const [lower, sentence] of [
    // A member the manifest has no place for would widen where the offer applies, so none is left behind.
    [
      when({ labels: { tier: { exists: true, equals: 'web' } } }),
      'when.labels.tier.equals: unknown key',
    ],
    [when({ facts: { tags: { includes: 'on', not: 'off' } } }), 'when.facts.tags.not: unknown key'],
    [
      when({ linked: { ...lent('acme'), relationships: ['owns'] } }),
      'when.linked.relationships: unknown key',
    ],
    [linked({ types: ['a'], kinds: ['b'] }), 'linked.kinds: unknown key'],
    [when({ lable: {} }), 'when.lable: unknown key'],
    [when({ type: { ...lent('acme'), group: 'x' } }), 'when.type.group: unknown key'],
    [linked(['a', { ...lent('acme'), of: 'acme' }]), 'linked[1].of: unknown key'],
    [value({ linked: { ...lent('acme'), kind: 'x' } }), 'value.linked.kind: unknown key'],
    // The shape first, so that a slip is told and not crashed on.
    [
      linked('groups'),
      "linked: a list of types, or { types, relationships, includeWeak }: your own as 'pools', another plugin's as types({ owner, provider, type })",
    ],
    [
      linked(lent('acme')),
      "linked: a list of types, or { types, relationships, includeWeak }: your own as 'pools', another plugin's as types({ owner, provider, type })",
    ],
    [
      linked({ of: 'acme', kinds: ['a'] }),
      "linked: a list of types, or { types, relationships, includeWeak }: your own as 'pools', another plugin's as types({ owner, provider, type })",
    ],
    [
      value({ linked: { of: 'acme', kind: 'a' } }),
      'value.linked: one type: its text for your own, or types({ owner, provider, type })',
    ],
    [
      when({ linked: ['a'] }),
      'when.linked: one type: its text for your own, or types({ owner, provider, type })',
    ],
    [when({ type: 'widgets:/cogs' }), 'when.type: types({ provider, type }), or a list of them'],
    [when('pods'), 'when: one object, { type, serves, linked, labels, facts }'],
    [when({ type: [] }), 'when.type: an empty list holds nowhere; leave the key out'],
    [when({}), 'when: it names no test; leave it out'],
    [when({ labels: {} }), 'when.labels: it names nothing; leave the key out'],
    [
      when({ labels: { ready: true } }),
      "when.labels.ready: write 'true' for the value, or { exists: true } for any value",
    ],
    [
      when({ facts: { tags: ['on'] } }),
      "when.facts.tags: a fact is tested for one value; what a list fact includes is written { includes: '…' }",
    ],
    [when({ facts: { other: 'x' } }), 'when.facts.other: requests does not list "other"'],
    [
      when({ labels: { a: '1', b: '2', c: '3' }, facts: { d: 1, e: 2 } }),
      'when: at most 4 tests, and this one makes 5',
    ],
    [
      when({ linked: { provider: 'acme', type: 'widgets:/cogs' } }),
      'when.linked: "widgets:/cogs" is a type of another plugin: name it with types({ owner, provider, type })',
    ],
    [
      linked(['cogs', lent('acme')]),
      'linked: the types of one list are all your own, or all lent by one plugin',
    ],
    [
      linked([lent('acme'), lent('other')]),
      'linked: the types of one list are all your own, or all lent by one plugin',
    ],
    [linked([]), 'linked: it names no type; leave it out'],
  ] as const) {
    assert.throws(
      lower,
      { message: `Omniview extensions v2: offer "card": ${sentence}` },
      sentence,
    );
  }
});

test('the short form packs what means the same as what the builders before it packed, whose members stood in the order written', async () => {
  // The goldens are the old builders' own output, compared as data.
  const golden = (name: string) =>
    JSON.parse(read(path.join(import.meta.dirname, `fixtures/${name}.golden.json`)));
  const root = peerProject(base);
  await compile(root);
  assert.deepEqual(JSON.parse(read(path.join(assets(root), 'extensions.v2.json'))), golden('peer'));
  write(
    path.join(root, '../plugin.yaml'),
    `id: ${PEER}\nname: Fixture\nrequires:\n  connections:\n    - {plugin: ${OWNER}, operations: [get, catalog], resource_types: ['widgets:/nodes', 'widgets:acme.io/*']}\n`,
  );
  write(path.join(root, 'src/extension.ts'), tenThings);
  write(
    path.join(root, 'src/features.ts'),
    `export const nodeCard = () => ({ label: 'a', value: 'b' }); export const copyName = async () => ({ ok: true as const });`,
  );
  write(
    path.join(root, 'src/views.tsx'),
    'export const capacity = () => null, limits = () => null, about = () => null, atTab = () => null, failed = () => null;',
  );
  await compile(root);
  assert.deepEqual(
    JSON.parse(read(path.join(assets(root), 'extensions.v2.json'))),
    golden('ten-things'),
  );
});

test('a build says which offer is left out of definePlugin, and that a value declared apart needs as const', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts');
  const views = (written: string) => write(path.join(src, 'views.tsx'), written);
  rmSync(path.join(src, 'features.ts'));
  write(
    descriptor,
    `import {definePlugin, defineOffer} from '${SDK}';import {sidebar} from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{ tools: defineOffer(sidebar,{label:'Tools'}) }});`,
  );
  views('export const tools = () => null, about = () => null;');
  await assert.rejects(
    compile(root),
    /src\/views\.tsx exports about, which no offer of definePlugin asks of it/,
  );
  write(
    descriptor,
    `import {definePlugin, defineOffer} from '${SDK}';import {sidebar} from '${POINTS}';
    const gadgets = {serves:{provider:'acme', type:'widgets:/cogs'}};
    export default definePlugin({id:'${PEER}', offers:{ tools: defineOffer(sidebar,{label:'Tools',when:gadgets}) }});`,
  );
  views('export const tools = () => null;');
  await assert.rejects(
    compile(root),
    /a value declared apart from the offer that takes it needs `as const`/,
  );
});

test('a column is data alone: it is lowered with no role module, and a type of another plugin that it names is one that requires asks get for', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts'),
    yaml = path.join(root, '../plugin.yaml');
  const type = `{type:{provider:'${OWNER}',type:'widgets:/cogs'}}`;
  const column = (value: string, more = '') =>
    `defineOffer(hostPoints.listColumn,{label:'Pool',value:${value},when:${type}${more}})`;
  const items = (
    ...offers: string[]
  ) => `import {definePlugin, defineOffer, hostPoints} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ ${offers.join(', ')} }});`;
  const asks = (operations: string, types: string) =>
    `id: ${PEER}\nname: Fixture\nrequires:\n  connections:\n    - {plugin: ${OWNER}, operations: [${operations}], resource_types: ['${types}']}\n`;
  const offers = [
    `pool: ${column("{label:'acme.io/pool'}", ",width:'wide',align:'end',order:5")}`,
    `claim: ${column(`{linked:{owner:'${OWNER}',provider:'${OWNER}',type:'widgets:acme.io/claims'}}`)}`,
    `own: ${column("{linked:'pools'}")}`,
  ];
  write(path.join(src, 'features.ts'), 'export {};');
  write(path.join(src, 'views.tsx'), 'export {};');
  write(yaml, asks('get', 'widgets:acme.io/*'));
  write(descriptor, items(...offers));
  await compile(root);
  assert.deepEqual(files(root), ['extensions.v2.json']);
  const written = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(written.offers[0], {
    id: 'pool',
    label: 'Pool',
    value: { label: 'acme.io/pool' },
    width: 'wide',
    align: 'end',
    order: 5,
    requests: [],
    protocol: 'host/column@1',
    kind: 'cell',
  });
  assert.deepEqual(written.bindings[0], {
    offer: 'pool',
    target: 'host/list-column',
    when: [{ type: [{ provider: OWNER, type: 'widgets:/cogs' }] }],
  });
  for (const [requires, change, reason] of [
    // A wrong owner is said of the keys the author wrote.
    [
      asks('get', 'widgets:acme.io/*'),
      items(
        `pool: ${column(`{linked:{owner:'other',provider:'other',type:'widgets:acme.io/claims'}}`)}`,
      ),
      /offer "pool": value\.linked: its owner is "other", so every type of when\.type is one of other/,
    ],
    [
      asks('enumerate', 'widgets:acme.io/*'),
      items(...offers),
      /offer "claim": value\.linked: "widgets:acme\.io\/claims" is not among the types that requires of plugin\.yaml asks get for/,
    ],
    [asks('get', 'widgets:/cogs'), items(...offers), /offer "claim": value\.linked/],
    [`id: ${PEER}\nname: Fixture\n`, items(...offers), /offer "claim": value\.linked/],
    [
      asks('get', 'widgets:acme.io/*'),
      items(`pool: ${column("{label:'tier',linked:'pools'}")}`),
      /value of offer "pool": expected one source/,
    ],
    [
      asks('get', 'widgets:acme.io/*'),
      items(`pool: ${column("{read:'claims',member:'age'}")}`),
      /value\.read|value of offer "pool"/,
    ],
    [
      asks('get', 'widgets:acme.io/*'),
      items(`pool: ${column("{label:'tier'}").replace(type, '{labels:{tier:{exists:true}}}')}`),
      /conditions of offer "pool": expected a test of the type/,
    ],
    [
      asks('get', 'widgets:acme.io/*'),
      items(`pool: ${column("{label:'tier'}", ',targets:[]')}`),
      /defineOffer: unexpected member/,
    ],
    [
      asks('get', 'widgets:acme.io/*'),
      items(`pool: ${column("{linked:'widgets:acme.io/claims'}")}`),
      /"widgets:acme\.io\/claims" is a type of .*: name it with types\(\{ owner/,
    ],
  ] as const) {
    write(yaml, requires);
    write(descriptor, change);
    await assert.rejects(compile(root), reason);
  }
});

test('a type of another plugin that any offer links to, by its link or by a condition, is one that requires asks get for', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts'),
    yaml = path.join(root, '../plugin.yaml');
  const tab = (
    more: string,
    when = `{type:{provider:'${OWNER}',type:'widgets:/cogs'}}`,
  ) => `import {definePlugin, defineOffer, hostPoints} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ tab: defineOffer(hostPoints.resourceTab,{label:'Tab',when:${when}${more}}) }});`;
  const asks = (operations: string, types: string) =>
    `id: ${PEER}\nname: Fixture\nrequires:\n  connections:\n    - {plugin: ${OWNER}, operations: [${operations}], resource_types: ['${types}']}\n`;
  write(path.join(src, 'features.ts'), 'export {};');
  write(path.join(src, 'views.tsx'), 'export function tab() { return null; }');
  const linked = `,linked:[{owner:'${OWNER}',provider:'${OWNER}',type:'widgets:acme.io/claims'}]`;
  write(yaml, asks('get', 'widgets:acme.io/*'));
  write(descriptor, tab(linked));
  await compile(root);
  for (const [requires, change, reason] of [
    [
      asks('get', 'widgets:/cogs'),
      tab(linked),
      /offer "tab": linked: "widgets:acme\.io\/claims" is not among the types that requires of plugin\.yaml asks get for, of /,
    ],
    [asks('enumerate', 'widgets:acme.io/*'), tab(linked), /offer "tab": linked/],
    [
      asks('get', 'widgets:acme.io/*'),
      tab(linked.replace(`owner:'${OWNER}'`, "owner:'kubernets'")),
      /offer "tab": linked: "widgets:acme\.io\/claims" is not among the types that requires of plugin\.yaml asks get for, of kubernets/,
    ],
    [
      asks('get', 'widgets:/cogs'),
      tab(
        '',
        `{type:{provider:'${OWNER}',type:'widgets:/cogs'},linked:{owner:'${OWNER}',provider:'${OWNER}',type:'widgets:acme.io/claims'}}`,
      ),
      /offer "tab": when\.linked: "widgets:acme\.io\/claims" is not among the types that requires of plugin\.yaml asks get for/,
    ],
  ] as const) {
    write(yaml, requires);
    write(descriptor, change);
    await assert.rejects(compile(root), reason);
  }

  // `requires` may be written as grants, where an operation of one grant never reaches a type of another.
  const grants = (...written: string[]) =>
    `id: ${PEER}\nname: Fixture\nrequires:\n  connections:\n    - plugin: ${OWNER}\n      grants: [${written.join(', ')}]\n`;
  write(descriptor, tab(linked));
  write(
    yaml,
    grants(
      `{operations: [enumerate], resource_types: ['widgets:/cogs']}`,
      `{operations: [get], resource_types: ['widgets:acme.io/*']}`,
    ),
  );
  await compile(root);
  for (const [requires, change, reason] of [
    [
      grants(
        `{operations: [get], resource_types: ['widgets:/cogs']}`,
        `{operations: [enumerate], resource_types: ['widgets:acme.io/*']}`,
      ),
      tab(linked),
      /offer "tab": linked: "widgets:acme\.io\/claims" is not among/,
    ],
    [
      `${grants(`{operations: [get], resource_types: ['widgets:acme.io/*']}`)}      operations: [get]\n`,
      tab(linked),
      /operations and resource_types, or grants/,
    ],
    [
      asks('get', 'widgets:acme.io/*'),
      tab(linked.replace("'widgets:acme.io/claims'", "'widgets:acme.io/*'")),
      /offer "tab": linked: "widgets:acme\.io\/\*" is not among/,
    ],
  ] as const) {
    write(yaml, requires);
    write(descriptor, change);
    await assert.rejects(compile(root), reason);
  }

  // A panel is lowered with its size and what its heading opens.
  write(yaml, asks('get', 'widgets:acme.io/*'));
  write(
    path.join(src, 'views.tsx'),
    'export function tab() { return null; }\nexport function limits() { return null; }',
  );
  write(
    descriptor,
    tab(linked).replace(
      'offers:{ ',
      `offers:{ limits: defineOffer(hostPoints.resourcePanel,{label:'Limits',size:'small',when:{type:{provider:'${OWNER}',type:'widgets:/cogs'}}}), `,
    ),
  );
  await compile(root);
  const panel = JSON.parse(read(path.join(assets(root), 'extensions.v2.json'))).offers.find(
    (offer: { id: string }) => offer.id === 'limits',
  );
  assert.deepEqual(
    [panel.size, panel.requests, panel.protocol],
    ['small', [], 'host/resource-panel@1'],
  );

  // A heading is pressed where no resource is chosen: what it opens is a view of the plugin's at a sidebar, not a tab of a resource.
  const opening = (
    point: string,
  ) => `import {definePlugin, defineOffer, hostPoints} from '${SDK}';import {${point}} from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{ about: defineOffer(${point},{label:'About'}),
      limits: defineOffer(hostPoints.connectionPanel,{label:'Limits',size:'small',opens:'about',when:{serves:{provider:'${OWNER}',type:'widgets:/cogs'}}}) }});`;
  write(
    path.join(src, 'views.tsx'),
    'export function about() { return null; }\nexport function limits() { return null; }',
  );
  write(descriptor, opening('sidebar'));
  await compile(root);
  write(descriptor, opening('details'));
  await assert.rejects(
    compile(root),
    /offer "limits": opens: expected a view offer of this plugin at a sidebar/,
  );

  // A panel of a resource may also open the tab the plugin adds to that page.
  write(
    path.join(src, 'views.tsx'),
    'export function tab() { return null; }\nexport function limits() { return null; }',
  );
  write(
    descriptor,
    tab('').replace(
      'offers:{ ',
      `offers:{ limits: defineOffer(hostPoints.resourcePanel,{label:'Limits',size:'small',opens:'tab',when:{type:{provider:'${OWNER}',type:'widgets:/cogs'}}}), `,
    ),
  );
  await compile(root);

  // Types of one's own need no requires.
  write(path.join(src, 'views.tsx'), 'export function tab() { return null; }');
  write(yaml, `id: ${PEER}\nname: Fixture\n`);
  write(descriptor, tab(",linked:['pools']"));
  await compile(root);
});

// The sample of the guide is what an author copies. The kit is not installed here, so its `PanelBody` and the sample's own parts are stood in for.
test("the guide's own sample of a panel builds, with the count of the person's Refresh", async () => {
  const root = peerProject(base),
    src = path.join(root, 'src');
  const guide = read(
    path.resolve(import.meta.dirname, '../../../docs/ui-next/slices/extension-api-v1.md'),
  );
  const sample = /### Panels[\s\S]*?```tsx\n([\s\S]*?)```/.exec(guide)?.[1];
  assert.ok(sample, 'the guide has a tsx sample under Panels');
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer, hostPoints} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ limits: defineOffer(hostPoints.resourcePanel,{label:'Limits',size:'small',when:{type:{provider:'${PEER}',type:'widgets:/cogs'}}}) }});`,
  );
  rmSync(path.join(src, 'features.ts'));
  write(
    path.join(src, 'parts.tsx'),
    `import type {ReactElement} from 'react';
    export function PanelBody<Read extends {readonly data: unknown}, Answer>(props: {read: Read; select: (data: NonNullable<Read['data']>) => Answer; empty: string; children: (answer: Answer) => ReactElement}): ReactElement { return props.children(props.select(props.read.data as NonNullable<Read['data']>)); }
    export function Meters({limits}: {limits: unknown}) { return <p>{String(limits)}</p>; }
    export function limitsOf(value: unknown) { return value; }`,
  );
  const views = (body: string) =>
    write(
      path.join(src, 'views.tsx'),
      `import type plugin from './extension.js';
    import {PanelBody, Meters, limitsOf} from './parts.js';
    type Offers = typeof plugin.offers;
    ${body}`,
    );
  views(sample.replace("import { PanelBody } from '@omniviewdev/kit';\n", ''));
  await compile(root);
  // The count is the panel's alone: the same component is no body of a view that is not given it.
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer} from '${SDK}';import {sidebar} from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{ limits: defineOffer(sidebar,{label:'Limits'}) }});`,
  );
  views(`import type {PanelProps} from '${SDK}';
    export function limits({refreshes}: PanelProps<Offers['limits']>) { return <p>{refreshes}</p>; }`);
  await assert.rejects(compile(root), /not assignable|does not satisfy/);
  // A panel of a connection is given the count too.
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer, hostPoints} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ limits: defineOffer(hostPoints.connectionPanel,{label:'Limits',size:'small',when:{serves:{provider:'${PEER}',type:'widgets:/cogs'}}}) }});`,
  );
  await compile(root);
});

// The check of the extension files is compiled against the plugin's own runtime, which may be older than the packager.
test('a plugin whose runtime has no PanelProps yet still builds its views', async () => {
  const types = path.join(modules, '@omniviewdev/runtime/dist/ui-v2/ui/extensions/v2.d.ts');
  const current = read(types);
  const older = current.replace(/export type PanelProps[\s\S]*?\n\};\n/, '');
  assert.notEqual(older, current, 'the installed runtime declares PanelProps');
  write(types, older);
  try {
    await compile(peerProject(base));
  } finally {
    write(types, current);
  }
});

test('an item that carries a command exports it under its id and the word Command beside its watch, and the packager holds each export to its own type', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts'),
    featureFile = path.join(src, 'features.ts');
  const items = (
    ...offers: string[]
  ) => `import {definePlugin, defineOffer, hostPoints} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ ${offers.join(', ')} }});`;
  const sweep = `sweep: defineOffer(hostPoints.statusBar,{label:'Sweep',requests:['connection'],action:{kind:'command'}})`;
  const code = (
    command: string,
  ) => `import type plugin from './extension.js'; import type {ItemCommandV1, ItemWatchV1} from '${SDK}';
    export const sweep: ItemWatchV1<typeof plugin.offers.sweep> = (input, emit) => { emit({text: input.connection ?? 'none'}); };
    ${command}`;
  const command = `export const sweepCommand: ItemCommandV1<typeof plugin.offers.sweep> = async (input) => ({ok: true, message: input.connection ?? 'nothing'});`;
  write(descriptor, items(sweep));
  write(featureFile, code(command));
  write(path.join(src, 'views.tsx'), 'export {};');
  await compile(root);
  const { offers, bindings } = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(offers, [
    {
      id: 'sweep',
      label: 'Sweep',
      requests: ['connection'],
      action: { kind: 'command' },
      protocol: 'host/status-item@1',
      kind: 'item',
    },
  ]);
  assert.deepEqual(bindings, [{ offer: 'sweep', target: 'host/status-bar' }]);
  assert.deepEqual(files(root), ['extensions.js', 'extensions.v2.json']);
  assert.ok(read(path.join(assets(root), 'extensions.js')).includes('sweepCommand'));
  // The module exports what the manifest says and nothing else: the command is missing, or there is one for an item that carries none.
  write(featureFile, code(''));
  await assert.rejects(compile(root), /sweepCommand/);
  write(descriptor, items(sweep.replace("{kind:'command'}", "{kind:'info'}")));
  write(featureFile, code(command));
  await assert.rejects(
    compile(root),
    /sweepCommand|emitted named exports must match exactly the offers for this role/,
  );
  // The command answers an outcome as a menu's does, and takes the host's context, not the means to emit a value.
  write(descriptor, items(sweep));
  write(
    featureFile,
    code(
      `export const sweepCommand: ItemCommandV1<typeof plugin.offers.sweep> = async () => ({ok: 'yes'});`,
    ),
  );
  await assert.rejects(compile(root), /features\.ts:\d+:\d+: TS2322/);
  write(
    featureFile,
    code(
      `export const sweepCommand = async (_input: unknown, emit: (value: { text: string }) => void) => { emit({ text: 'Swept' }); return {ok: true}; };`,
    ),
  );
  await assert.rejects(
    compile(root),
    /features\.ts: sweepCommand is not what offer "sweep" calls.*TS2344/,
  );
  write(
    featureFile,
    code(`export const sweepCommand = async (_input: unknown) => ({ok: true, note: 'Swept'});`),
  );
  await assert.rejects(
    compile(root),
    /features\.ts: sweepCommand (is not what|does not return the result of) offer "sweep".*TS2344/,
  ); // What it answers beyond an outcome is refused, as for a menu's command.
  // The name of the command is an export of the item, so no other offer has it.
  write(
    descriptor,
    items(sweep, `sweepCommand: defineOffer(hostPoints.topBar,{label:'Count',requests:[]})`),
  );
  write(featureFile, code(command));
  await assert.rejects(
    compile(root),
    /Extension manifest id of offer "sweepCommand": expected an id that is not the export of the command of offer "sweep"/,
  );
});

test('an item that opens a view names a view offer of its own contributor at the point it names, and exports its watch and nothing for the view', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts'),
    featureFile = path.join(src, 'features.ts');
  const items = (
    ...offers: string[]
  ) => `import {definePlugin, defineOffer, hostPoints} from '${SDK}'; import {details, sidebar} from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{ ${offers.join(', ')} }});`;
  const show = `show: defineOffer(hostPoints.topBar,{label:'Show',opens:'tools-view'})`;
  const tools = `'tools-view': defineOffer(sidebar,{label:'Tools'})`;
  write(descriptor, items(show, tools));
  write(
    featureFile,
    `import type plugin from './extension.js'; import type {ItemWatchV1} from '${SDK}';
    export const show: ItemWatchV1<typeof plugin.offers.show> = (_input, emit) => { emit({icon: 'bell', tip: 'Show'}); };`,
  );
  write(
    path.join(src, 'views.tsx'),
    `import type {ViewProps} from '${SDK}'; import type plugin from './extension.js';
    function Tools(_props: ViewProps<(typeof plugin.offers)['tools-view']>) { return null; }
    export { Tools as 'tools-view' };`,
  );
  await compile(root);
  const { offers, bindings } = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(
    offers.map((offer: { id: string }) => offer.id),
    ['show', 'tools-view'],
  );
  assert.deepEqual(offers[0].action, {
    kind: 'openView',
    point: `${OWNER}/sidebar`,
    offer: 'tools-view',
  });
  assert.deepEqual(bindings, [
    { offer: 'show', target: 'host/top-bar' },
    { offer: 'tools-view', target: `${OWNER}/sidebar` },
  ]);
  assert.deepEqual(files(root), ['extensions.js', 'extensions.v2.json', 'views.js']);
  // The item's own export is its watch, and the view's code is the views module's: no command is exported for an action that is not one.
  assert.ok(!read(path.join(assets(root), 'extensions.js')).includes('showCommand'));
  // The view is a view offer of this plugin, and bound to the point the action names: the decoder says which member is not.
  write(descriptor, items(show.replace("opens:'tools-view'", "opens:'show'"), tools));
  await assert.rejects(
    compile(root),
    /offer "show": opens: "show" is no view offer of this plugin/,
  );
});

test('a condition on a list or a scalar compiles on every kind of binding; a malformed one is refused at build time with a sentence', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts');
  const offers = (
    member = 'on',
  ) => `import {definePlugin, defineOffer} from '${SDK}';import {cpu, details, sidebar, terminal} from '${POINTS}';
    const tagged = {facts:{tags:{includes:'${member}'}}} as const;
    export default definePlugin({id:'${PEER}', offers:{
      card: defineOffer(cpu,{label:'Card',requests:['used'],when:{facts:{used:3}}}),
      act: defineOffer(terminal,{label:'Act',requests:['tags'],action:{kind:'info'},when:tagged}),
      tab: defineOffer(details,{label:'Tab',requests:['tags'],when:tagged}),
      tool: defineOffer(sidebar,{label:'Tool',requests:['capabilities'],when:{facts:{capabilities:{includes:'logs'}}}}),
    }});`;
  write(descriptor, offers());
  write(
    path.join(src, 'features.ts'),
    `export const card = () => ({label:'Card',value:'0'}); export const act = () => ({text:'Act'});`,
  );
  write(
    path.join(src, 'views.tsx'),
    `export function tab() { return null; } export function tool() { return null; }`,
  );
  await compile(root);
  const { bindings } = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(bindings, [
    { offer: 'card', target: `${OWNER}/cpu`, when: [{ field: 'used', equals: 3 }] },
    { offer: 'act', target: `${OWNER}/actions`, when: [{ field: 'tags', includes: 'on' }] },
    { offer: 'tab', target: `${OWNER}/tabs`, when: [{ field: 'tags', includes: 'on' }] },
    {
      offer: 'tool',
      target: `${OWNER}/sidebar`,
      when: [{ field: 'capabilities', includes: 'logs' }],
    },
  ]);
  for (const [change, reason] of [
    [
      offers('x'.repeat(257)),
      /condition on "tags" of offer "act": expected includes to be a string of at most 256 UTF-16 units/,
    ],
    [
      offers().replace("tags:{includes:'on'}", "tags:'on'"),
      /condition on "tags" of offer "act": expected includes, not equals, for a list field/,
    ],
    [
      offers().replace('used:3', "used:{includes:'3'}"),
      /condition on "used" of offer "card": expected equals, not includes, for a string or number field/,
    ],
  ] as const) {
    write(descriptor, change);
    await assert.rejects(compile(root), reason);
  }
});

test('installed JS and types must agree; unchecked declarations and project path aliases cannot supply a point locator', async () => {
  const root = ownerProject(base);
  // Private copy of the packed installation, so no negative case can mutate another consumer's package.
  const pkg = path.join(root, 'node_modules', POINTS);
  cpSync(path.join(modules, POINTS), pkg, { recursive: true });
  const dts = path.join(pkg, 'dist/points.d.ts'),
    original = read(dts);
  write(dts, original.replaceAll('"Context actions"', '"Fabricated label"'));
  await assert.rejects(compile(root), /exact literal declaration/);
  write(dts, original.replaceAll('"Context actions"', 'string'));
  await assert.rejects(compile(root), /exact literal declaration/);
  write(dts, original);
  const js = path.join(pkg, 'dist/index.js'),
    exports = read(js);
  write(js, exports.replace('ctx as terminal', 'ctx as notTerminal'));
  await assert.rejects(compile(root), /missing named JavaScript export/);
  write(
    js,
    exports + '\nconst ignored = (() => { Reflect.set(globalThis, "badContract", true); })();',
  );
  await assert.rejects(compile(root), /dynamic expression/);
  assert.equal(Reflect.has(globalThis, 'badContract'), false);
  write(js, exports);
  const cfg = path.join(root, 'tsconfig.json'),
    config = JSON.parse(read(cfg));
  cpSync(dts, path.join(root, 'src/alias.d.ts'));
  config.compilerOptions.paths = { [POINTS]: ['./src/alias.d.ts'] };
  json(cfg, config);
  await assert.rejects(compile(root), /not a source alias/);
  delete config.compilerOptions.paths;
  config.compilerOptions.strictFunctionTypes = false;
  json(cfg, config);
  await assert.rejects(compile(root), /require strict/);
});

test('an owner of the next minor of the contract and a contributor built against the first declare one protocol ID with two definitions', async () => {
  const next = mkdtempSync(path.join(tmpdir(), 'omniview packed extensions '));
  try {
    packOwnerContract(next, '1.5.0', 'widened');
    const [first, widened, peer] = [ownerProject(base), ownerProject(next), peerProject(base)];
    for (const root of [first, widened, peer]) await compile(root);
    const declared = (root: string, list: 'points' | 'offers', id: string) =>
      JSON.parse(read(path.join(assets(root), 'extensions.v2.json')))[list].find(
        (entry: { id: string }) => entry.id === id,
      ) as { protocol: string; fields: Record<string, string> };
    const [before, after, used] = [
      declared(first, 'points', 'legacy'),
      declared(widened, 'points', 'legacy'),
      declared(peer, 'offers', 'stale'),
    ];
    assert.equal(after.protocol, before.protocol);
    assert.deepEqual(
      [before.fields, after.fields],
      [{ used: 'number' }, { used: 'number', unit: 'string' }],
    );
    assert.deepEqual([used.protocol, used.fields], [before.protocol, before.fields]);
  } finally {
    rmSync(next, { recursive: true, force: true });
  }
});

test('an offer tests the type and the labels of the resource it is on and what its connection serves, one selector written as a list', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    descriptor = path.join(src, 'extension.ts');
  const tested =
    "{labels:{tier:'web'},serves:[{provider:'acme',type:'widgets:acme.io/*'},{provider:'acme',type:'*'}],type:types({provider:'acme',type:'widgets:/cogs'})}";
  write(
    descriptor,
    `import {definePlugin, defineOffer, hostPoints, types} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{ pulse: defineOffer(hostPoints.statusBar,{label:'Pulse',requests:[],when:${tested},action:{kind:'info'}}) }});`,
  );
  write(
    path.join(src, 'features.ts'),
    `import type plugin from './extension.js'; import type {ItemWatchV1} from '${SDK}';
    export const pulse: ItemWatchV1<typeof plugin.offers.pulse> = (_input, emit) => { emit({text: 'on'}); };`,
  );
  write(path.join(src, 'views.tsx'), 'export {};');
  await compile(root);
  assert.deepEqual(JSON.parse(read(path.join(assets(root), 'extensions.v2.json'))).bindings, [
    {
      offer: 'pulse',
      target: 'host/status-bar',
      when: [
        { type: [{ provider: 'acme', type: 'widgets:/cogs' }] },
        {
          serves: [
            { provider: 'acme', type: 'widgets:acme.io/*' },
            { provider: 'acme', type: '*' },
          ],
        },
        { label: 'tier', equals: 'web' },
      ],
    },
  ]);
  // The facts of the build name each new test and the revision that added it. No host reads them yet: a host from before the tests refuses the whole manifest in its window.
  const { uses } = JSON.parse(read(path.join(root, 'package-output/ui-facts.json'))) as {
    uses: ReadonlyArray<{ surface: string; required: number; items: readonly string[] }>;
  };
  const manifest = uses.find((use) => use.surface === 'host/extension-manifest@2')!;
  for (const member of ['type', 'label', 'serves'])
    assert.ok(manifest.items.includes(`key:bindings[].when[].${member}`), member);
  assert.ok(manifest.required >= 1, 'the revision that added the tests');
});

test('a test that the point of another plugin can never hold is refused where the point is known', async () => {
  const root = peerProject(base),
    file = path.join(root, 'src/extension.ts');
  for (const change of [
    "{type:{provider:'acme',type:'widgets:/cogs'}}",
    '{labels:{tier:{exists:true}}}',
  ]) {
    write(
      file,
      peerDescriptor.replace(
        "defineOffer(sidebar, {label:'Tools'",
        `defineOffer(sidebar, {label:'Tools', when:${change}`,
      ),
    );
    await assert.rejects(
      compile(root),
      /offer "tools-view": when\.(type|labels\.tier): expected a point of the host that names a resource/,
    );
  }
});

test("offers at the host's points of a resource test its type, and a menu item opens the tab its own plugin adds there", async () => {
  const root = peerProject(base),
    src = path.join(root, 'src');
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer, hostPoints, types} from '${SDK}';
    const at = types({provider:'acme',type:'widgets:/cogs'});
    export default definePlugin({id:'${PEER}', offers:{
      tab: defineOffer(hostPoints.resourceTab,{label:'Tab',requests:['type','scope'],when:{type:at,labels:{tier:{exists:true}}},order:10}),
      open: defineOffer(hostPoints.resourceItem,{label:'Open',opens:'tab'}),
      card: defineOffer(hostPoints.resourceSection,{label:'Card',requests:['name'],when:{type:at}}),
    }});`,
  );
  write(path.join(src, 'features.ts'), `export const card = () => ({label: 'a', value: 'b'});`);
  write(path.join(src, 'views.tsx'), 'export const tab = () => null;');
  await compile(root);
  const manifest = JSON.parse(read(path.join(assets(root), 'extensions.v2.json')));
  assert.deepEqual(manifest.offers[0], {
    id: 'tab',
    label: 'Tab',
    order: 10,
    requests: ['type', 'scope'],
    protocol: 'host/resource-tab@1',
    kind: 'view',
  });
  assert.deepEqual(manifest.offers[1].action, {
    kind: 'openView',
    point: 'host/resource-tab',
    offer: 'tab',
  });
  assert.deepEqual(
    manifest.bindings.map((binding: { target: string }) => binding.target),
    ['host/resource-tab', 'host/resource-item', 'host/resource-section'],
  );
  assert.deepEqual(manifest.bindings[0].when, [
    { type: [{ provider: 'acme', type: 'widgets:/cogs' }] },
    { label: 'tier' },
  ]);
});

test("the feature of a section that reads links is given what was read as its second argument, of its own types and of those the page's plugin lends", async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    featureFile = path.join(src, 'features.ts');
  write(
    path.join(root, '../plugin.yaml'),
    `id: ${PEER}\nname: Fixture\nrequires:\n  connections:\n    - {plugin: acme, operations: [get], resource_types: ['widgets:/cogs']}\n`,
  );
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer, hostPoints, types} from '${SDK}';
    export default definePlugin({id:'${PEER}', offers:{
      own: defineOffer(hostPoints.resourceSection,{label:'Own',requests:['name'],linked:['widgets']}),
      lent: defineOffer(hostPoints.resourceSection,{label:'Lent',linked:[{owner:'acme',provider:'acme',type:'widgets:/cogs'}],when:{linked:{owner:'acme',provider:'acme',type:'widgets:/cogs'}}}),
      plain: defineOffer(hostPoints.resourceSection,{label:'Plain'}),
    }});`,
  );
  const card = (name: string, second: string) =>
    `export const ${name} = (_input: OfferInput<Offers['${name}']>, ${second}) => ({label: 'a', value: String(${second.split(':')[0]})});`;
  const written = (
    own: string,
    lent: string,
    plain: string,
  ) => `import type {LinkedV2, OfferInput} from '${SDK}';
    import type descriptor from './extension.js';
    type Offers = typeof descriptor.offers;
    ${card('own', own)}
    ${card('lent', lent)}
    ${card('plain', plain)}`;
  write(path.join(src, 'views.tsx'), '');
  rmSync(path.join(src, 'views.tsx'));
  write(featureFile, written('linked: LinkedV2', 'linked: LinkedV2', 'signal: AbortSignal'));
  await compile(root);
  write(
    featureFile,
    `export const own = (_input: unknown, linked: {state: string}) => ({label: 'a', value: linked.state});
    export const lent = () => ({label: 'a', value: 'b'});
    export const plain = () => ({label: 'a', value: 'b'});`,
  );
  await compile(root); // A feature may read less than it is given.
  for (const [change, what] of [
    [
      written('signal: AbortSignal', 'linked: LinkedV2', 'signal: AbortSignal'),
      'a signal where what was read is given, for an own type',
    ],
    [
      written('linked: LinkedV2', 'signal: AbortSignal', 'signal: AbortSignal'),
      'a signal where what was read is given, for a lent type',
    ],
    [
      written('linked: LinkedV2', 'linked: LinkedV2', 'linked: LinkedV2'),
      'what was read, by a section that reads no links',
    ],
  ] as const) {
    write(featureFile, change);
    await assert.rejects(compile(root), /TS2344/, what);
  }
});

test('a set of facts that the owner publishes from its contract package is written whole where it is published and on each offer that names it', async () => {
  const published = ownerProject(base),
    peer = peerProject(base);
  const set = {
    protocol: `${OWNER}/thing-facts@1`,
    types: [{ provider: OWNER, type: 'things' }],
    fields: { phase: 'string', restarts: 'number' },
  };
  write(
    path.join(published, 'src/extension.ts'),
    `import { definePlugin } from '${SDK}'; import { things } from '${POINTS}';
    export default definePlugin({id:'${OWNER}', facts:[things]});`,
  );
  write(
    path.join(published, 'src/entry.ts'),
    `export const contributionV1 = { schemaVersion: 1 };`,
  );
  await compile(published);
  assert.deepEqual(JSON.parse(read(path.join(assets(published), 'extensions.v2.json'))), {
    schemaVersion: 2,
    id: OWNER,
    points: [],
    offers: [],
    bindings: [],
    facts: [set],
  });

  write(
    path.join(peer, 'src/extension.ts'),
    `import {definePlugin, defineOffer, hostPoints} from '${SDK}'; import { things } from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{ tab: defineOffer(hostPoints.resourceTab,{label:'Tab',facts:things,requests:['name','restarts'],when:{facts:{restarts:0}}}) }});`,
  );
  write(path.join(peer, 'src/features.ts'), 'export {};');
  write(
    path.join(peer, 'src/views.tsx'),
    `import type plugin from './extension.js'; import type {ViewProps} from '${SDK}';
    export const tab = (props: ViewProps<typeof plugin.offers.tab>) => { const restarts: number | undefined = props.input.restarts; void restarts; return null; };`,
  );
  await compile(peer);
  const manifest = JSON.parse(read(path.join(assets(peer), 'extensions.v2.json')));
  // The offer has what it requests of the set, so that an owner of an older set that has it gives it.
  assert.deepEqual(manifest.offers, [
    {
      id: 'tab',
      label: 'Tab',
      requests: ['name', 'restarts'],
      protocol: 'host/resource-tab@1',
      kind: 'view',
      facts: { ...set, fields: { restarts: 'number' } },
    },
  ]);
  assert.deepEqual(manifest.bindings, [
    { offer: 'tab', target: 'host/resource-tab', when: [{ field: 'restarts', equals: 0 }] },
  ]);
  // An owner that takes away a fact nothing of the offer asks still gives it what it asks.
  assert.equal(
    factSetFits(manifest.offers[0].facts, { types: set.types, fields: { restarts: 'number' } }),
    true,
  );
  assert.equal(
    Object.hasOwn(manifest, 'facts'),
    false,
    'a plugin that publishes none says nothing of facts',
  );
});

test('an author is told where a requested fact of a set can restart a view or refuse a command', async () => {
  const peer = peerProject(base),
    warnings: string[] = [];
  write(
    path.join(peer, 'src/extension.ts'),
    `import {definePlugin, defineOffer, hostPoints} from '${SDK}'; import { things } from '${POINTS}';
    export default definePlugin({id:'${PEER}', offers:{
      tab: defineOffer(hostPoints.resourceTab,{label:'Tab',facts:things,requests:['phase','restarts']}),
      steady: defineOffer(hostPoints.resourceTab,{label:'Steady',facts:things,requests:['phase']}),
      purge: defineOffer(hostPoints.resourceItem,{label:'Purge',facts:things,requests:['phase'],action:{kind:'command'}}),
    }});`,
  );
  write(
    path.join(peer, 'src/features.ts'),
    'export const purge = async () => ({ok: true as const});',
  );
  write(
    path.join(peer, 'src/views.tsx'),
    'export const tab = () => null; export const steady = () => null;',
  );
  const at = realpathSync(peer);
  await prepareExtensions(
    at,
    path.join(at, 'src/extension.ts'),
    false,
    () => {},
    undefined,
    (message) => warnings.push(message),
  );
  assert.equal(warnings.length, 2);
  assert.match(warnings[0], /offer "tab": a change of restarts, a number/);
  assert.match(warnings[1], /offer "purge": a command that requests phase/);
});
