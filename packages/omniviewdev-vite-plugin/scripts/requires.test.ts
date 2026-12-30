import assert from 'node:assert/strict';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import { spawnSync } from 'node:child_process';
import { omniviewBundleV1 } from '../src/index';
import { holdRequiresFile, requiresFile, writeRequiresFile } from '../src/extensions/requires';
import {
  PEER,
  SDK,
  compile as compileWith,
  modulesOf,
  packOwnerContract,
  peerProject,
  read,
  write,
} from './fixtures/extension-pair';

const base = mkdtempSync(path.join(tmpdir(), 'omniview requires '));
before(() => packOwnerContract(base, '1.4.0-rc.1+packed', 'original'));
after(() => rmSync(base, { recursive: true, force: true }));
modulesOf(base);
const compile = (root: string) => compileWith(root, () => omniviewBundleV1());

const connection = (
  plugin: string,
  ...grants: ReadonlyArray<readonly [readonly string[], readonly string[]]>
) => ({
  plugin,
  grants: grants.map(([operations, resource_types]) => ({ operations, resource_types })),
});

test('the file has one constant for each plugin, each exact type under its own name, and what may be read one at a time and listed', () => {
  const written = requiresFile({
    connections: [
      connection(
        'kubernetes',
        [
          ['catalog', 'get', 'enumerate', 'update'],
          ['k8s:/nodes', 'k8s:karpenter.sh/nodeclaims'],
        ],
        [['catalog', 'get'], ['k8s:karpenter.k8s.aws/ec2nodeclasses']],
      ),
    ],
  });
  assert.equal(
    written,
    `// Written from plugin.yaml. Do not edit.
export const kubernetes = {
  nodes: { owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:/nodes' },
  ec2nodeclasses: { owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:karpenter.k8s.aws/ec2nodeclasses' },
  nodeclaims: { owner: 'kubernetes', provider: 'kubernetes', type: 'k8s:karpenter.sh/nodeclaims' },
} as const;

declare module '@omniviewdev/runtime/ui/v2' {
  interface Requires {
    get: typeof kubernetes.nodes | typeof kubernetes.ec2nodeclasses | typeof kubernetes.nodeclaims;
    enumerate: typeof kubernetes.nodes | typeof kubernetes.nodeclaims;
  }
}
`,
  );
  // The order it is written in says nothing.
  assert.equal(
    requiresFile({
      connections: [
        connection(
          'kubernetes',
          [['get'], ['k8s:karpenter.k8s.aws/ec2nodeclasses']],
          [
            ['update', 'enumerate', 'get'],
            ['k8s:karpenter.sh/nodeclaims', 'k8s:/nodes'],
          ],
        ),
      ],
    }),
    written,
  );
});

test('two with one last part are told apart by their group, a type with no group keeps its name, and a group of types gives a type and no constant', () => {
  const written = requiresFile({
    connections: [
      {
        plugin: 'kubernetes',
        operations: ['get', 'enumerate'],
        resource_types: [
          'k8s:/pods',
          'k8s:metrics.k8s.io/pods',
          'k8s:kustomize.toolkit.fluxcd.io/*',
        ],
      },
      {
        plugin: 'github-actions',
        provider: 'gha',
        operations: ['get'],
        resource_types: ['a-b', 'class', 'vpc::v1::SecurityGroup', '*'],
      },
    ],
  });
  assert.match(
    written,
    /export const kubernetes = \{\n {2}pods: \{[^}]*'k8s:\/pods' \},\n {2}pods_metrics_k8s_io: \{[^}]*'k8s:metrics\.k8s\.io\/pods' \},\n\} as const;/,
  );
  assert.match(
    written,
    /export const github_actions = \{\n {2}a_b: \{ owner: 'github-actions', provider: 'gha', type: 'a-b' \},\n {2}class: \{[^}]*\},\n {2}SecurityGroup: \{[^}]*\},\n\} as const;/,
  );
  assert.match(
    written,
    /\{ readonly owner: 'kubernetes'; readonly provider: 'kubernetes'; readonly type: `k8s:kustomize\.toolkit\.fluxcd\.io\/\$\{string\}` \}/,
  );
  assert.match(
    written,
    /\{ readonly owner: 'github-actions'; readonly provider: 'gha'; readonly type: `\$\{string\}` \}/,
  );
  assert.throws(
    () =>
      requiresFile({
        connections: [
          { plugin: 'acme', operations: ['get'], resource_types: ['a.b/pods', 'a-b/pods'] },
        ],
      }),
    /"a-b\/pods" and "a\.b\/pods" of acme would both be named a_b_pods/,
  );
  // Where group and last part are one for two, every part tells them apart, as of AWS's `elb::v1::…` and `elbv2::v1::…`.
  assert.match(
    requiresFile({
      connections: [
        {
          plugin: 'aws',
          operations: ['get'],
          resource_types: ['elb::v1::LoadBalancer', 'elbv2::v1::LoadBalancer'],
        },
      ],
    }),
    /elb_v1_LoadBalancer: [^\n]*\n {2}elbv2_v1_LoadBalancer: /,
  );
  assert.match(
    requiresFile({
      connections: [{ plugin: 'eval', operations: ['get'], resource_types: ['arguments'] }],
    }),
    /export const eval_ = \{\n {2}arguments: /,
  );
  assert.throws(
    () =>
      requiresFile({
        connections: [
          { plugin: 'a-b', operations: ['get'], resource_types: ['x'] },
          { plugin: 'a.b', operations: ['get'], resource_types: ['x'] },
        ],
      }),
    /the plugins "a-b" and "a\.b" would both be named a_b/,
  );
});

const yaml = `id: ${PEER}
name: Fixture
requires:
  connections:
    - plugin: acme
      grants:
        - {operations: [get, enumerate], resource_types: ['widgets:/cogs']}
        - {operations: [get], resource_types: ['widgets:/pegs', 'widgets:shop.io/*']}
`;

test('an offer and a hook take the written types; a build refuses a stale file, and a hook a type that may not be listed', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src'),
    generated = path.join(src, 'requires.gen.ts');
  write(path.join(root, '../plugin.yaml'), yaml);
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer, hostPoints} from '${SDK}';import {acme} from './requires.gen.js';
    export default definePlugin({id:'${PEER}', offers:{ tab: defineOffer(hostPoints.resourceTab,{label:'Tab', when:{type:acme.cogs}, linked:[acme.pegs]}) }});`,
  );
  rmSync(path.join(src, 'features.ts'));
  const view = (body: string) =>
    write(
      path.join(src, 'views.tsx'),
      `import {useObjects} from '@omniviewdev/runtime/ui/v2';import {acme} from './requires.gen.js';
    export function tab() { ${body} return null; }`,
    );
  view("useObjects(acme.cogs, {fields:['/spec'], updates:'none'});");
  writeRequiresFile(root);
  await compile(root);

  for (const [body, reason] of [
    ['useObjects(acme.pegs);', /views\.tsx:\d+:\d+: TS23(22|45)/],
    [
      "useObjects({owner:'acme', provider:'acme', type:'widgets:/bolts'} as const);",
      /views\.tsx:\d+:\d+: TS23(22|45)/,
    ],
  ] as const) {
    view(body);
    await assert.rejects(compile(root), reason);
  }

  view('useObjects(acme.cogs);');
  const written = read(generated);
  for (const stale of [
    written.replace('widgets:/cogs', 'widgets:/gears'),
    `${written}export const more = 1;\n`,
  ]) {
    write(generated, stale);
    await assert.rejects(
      compile(root),
      /ui\/src\/requires\.gen\.ts is not what plugin\.yaml says: run `omniview-requires`/,
    );
  }

  // Line ends that a checkout changed are not a difference.
  write(generated, written.replaceAll('\n', '\r\n'));
  await compile(root);
});

test('a project with no file is left alone by a build, and a dev server writes one only where another plugin is asked for something', () => {
  const root = peerProject(base),
    generated = path.join(root, 'src/requires.gen.ts');
  const asks = {
    connections: [{ plugin: 'acme', operations: ['get'], resource_types: ['widgets:/cogs'] }],
  };
  holdRequiresFile(root, asks, false);
  assert.throws(() => read(generated));
  holdRequiresFile(root, undefined, true);
  assert.throws(() => read(generated));
  holdRequiresFile(root, asks, true);
  assert.match(read(generated), /export const acme = \{/);
  // What is no longer asked goes, and the file stays a module.
  holdRequiresFile(root, undefined, true);
  assert.match(read(generated), /get: never;\n {4}enumerate: never;\n {2}\}\n\}\nexport \{\};\n$/);
});

test('the build names the command where the file it imports is missing, and the command says what is wrong in one line', async () => {
  const root = peerProject(base),
    src = path.join(root, 'src');
  rmSync(path.join(src, 'features.ts'));
  write(path.join(src, 'views.tsx'), 'export function tab() { return null; }');
  write(path.join(root, '../plugin.yaml'), yaml);
  write(
    path.join(src, 'extension.ts'),
    `import {definePlugin, defineOffer, hostPoints} from '${SDK}';import {acme} from './requires.gen.js';
    export default definePlugin({id:'${PEER}', offers:{ tab: defineOffer(hostPoints.resourceTab,{label:'Tab', when:{type:acme.cogs}}) }});`,
  );
  await assert.rejects(
    compile(root),
    /expected a readable local module for '\.\/requires\.gen\.js': write it with `omniview-requires`/,
  );
  write(path.join(root, '../plugin.yaml'), 'requires: [\n');
  const { status, stderr } = spawnSync(
    process.execPath,
    ['--import', 'tsx', path.join(import.meta.dirname, '../src/requires-cli.ts'), root],
    { encoding: 'utf8' },
  );
  assert.equal(status, 1);
  assert.match(stderr, /^omniview-requires: [^\n]+\n$/);
});
