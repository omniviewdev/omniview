// `extensions.v2.schema.json` is the one description of the shape of a plugin's `extensions.v2.json`: every member, its type and its bounds. This script writes what reads it, so that neither language keeps a list of
// members, a bound or a decoder of its own:
//
//   packages/omniviewdev-runtime/src/ui/extensions/manifest.gen.ts   the types, member lists and bounds of the window's decoder and the packager
//   packages/omniviewdev-runtime/src/ui/extensions/shape.gen.ts      the shape table, which the window reads only for a manifest it refuses
//   backend/pkg/plugin/extmanifest/manifest_gen.go                   the structs, bounds and shape table of the host's decoder
//
//   node scripts/gen-extension-manifest.mjs            writes the files
//   node scripts/gen-extension-manifest.mjs --check    writes nothing; exits 1 when a file is not what the schema says
//
// The files are checked in, and `ui-next/plugins/host/extensions/extensionManifestShape.test.ts` fails when one is stale. The output is already in the style of its language's formatter.
//
// The schema is read as the subset of JSON Schema that the two tables can hold. A keyword it does not know stops the script: nothing the schema says is left out of a decoder without anyone knowing.
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

export const SOURCE = path.join(
  root,
  'packages/omniviewdev-runtime/src/ui/extensions/extensions.v2.schema.json',
);
export const OUTPUTS = Object.freeze({
  typescript: path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/manifest.gen.ts'),
  shape: path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/shape.gen.ts'),
  go: path.join(root, 'backend/pkg/plugin/extmanifest/manifest_gen.go'),
});

const ROOT_KEYWORDS = [
  '$schema',
  'title',
  'description',
  'x-grammar',
  'type',
  'additionalProperties',
  'required',
  'properties',
  '$defs',
];
const GRAMMAR = ['maxBytes', 'maxDepth', 'maxItems', 'maxMembers'];
const OBJECT_KEYWORDS = ['type', 'additionalProperties', 'required', 'properties'];
/** A member of each kind, and the keywords it has: all of them, but `const` and the bound of an unbounded string. */
const MEMBER_KEYWORDS = {
  string: ['type', 'maxLength'],
  number: ['type', 'const'],
  boolean: ['type'],
  list: ['type', 'maxItems', 'items'],
  map: ['type', 'maxProperties', 'propertyNames', 'additionalProperties'],
  scalar: ['type', 'maxLength'],
  any: ['description'],
};

function fail(at, expected) {
  throw new Error(`extensions.v2.schema.json ${at}: expected ${expected}`);
}

function only(value, at, keywords) {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    fail(at, 'an object');
  }

  for (const keyword of Object.keys(value)) {
    if (!keywords.includes(keyword)) {
      fail(at, `only these keywords: ${keywords.join(', ')}`);
    }
  }
}

function bound(value, at) {
  if (!Number.isInteger(value) || value < 1) {
    fail(at, 'a positive whole number');
  }

  return value;
}

/** What a member of an object is: its kind, its bounds, and what a list or a map holds. */
function member(value, at, names) {
  if (value.$ref !== undefined) {
    only(value, at, ['$ref']);
    const name = String(value.$ref).replace('#/$defs/', '');
    if (!names.includes(name)) {
      fail(at, `a reference to one of ${names.join(', ')}`);
    }

    return { kind: 'object', ref: name };
  }

  let kind = value.type;
  if (Array.isArray(kind)) {
    if (kind.join() !== 'string,number') {
      fail(at, 'the types ["string", "number"]');
    }

    kind = 'scalar';
  } else if (kind === 'array') {
    kind = 'list';
  } else if (kind === 'object') {
    kind = 'map';
  } else if (kind === undefined) {
    kind = 'any';
  }

  if (!Object.hasOwn(MEMBER_KEYWORDS, kind)) {
    fail(at, 'a type this script writes');
  }

  only(value, at, MEMBER_KEYWORDS[kind]);
  switch (kind) {
    case 'string':
    case 'scalar':
      return {
        kind,
        max: value.maxLength === undefined ? 0 : bound(value.maxLength, `${at}.maxLength`),
      };
    case 'number':
      return { kind, equals: value.const };
    case 'list':
      return {
        kind,
        max: bound(value.maxItems, `${at}.maxItems`),
        of: member(value.items, `${at}.items`, names),
      };
    case 'map':
      only(value.propertyNames, `${at}.propertyNames`, ['maxLength']);
      return {
        kind,
        max: bound(value.maxProperties, `${at}.maxProperties`),
        nameMax: bound(value.propertyNames.maxLength, `${at}.propertyNames.maxLength`),
        of: member(value.additionalProperties, `${at}.additionalProperties`, names),
      };
    default:
      return { kind };
  }
}

function object(value, at, name, names) {
  if (value.type !== 'object' || value.additionalProperties !== false) {
    fail(at, 'a closed object');
  }

  const members = Object.entries(value.properties).map(([key, held]) => ({
    member: key,
    required: value.required.includes(key),
    ...member(held, `${at}.${key}`, names),
  }));
  if (!value.required.every((key) => Object.hasOwn(value.properties, key))) {
    fail(`${at}.required`, 'members of the object');
  }

  return { name, members };
}

/** The schema as the objects it holds, the manifest last, so that each is written after what it refers to. */
export function readSchema(document) {
  only(document, 'root', ROOT_KEYWORDS);
  only(document['x-grammar'], 'x-grammar', GRAMMAR);
  const grammar = Object.fromEntries(
    GRAMMAR.map((name) => [name, bound(document['x-grammar'][name], `x-grammar.${name}`)]),
  );
  const names = Object.keys(document.$defs);
  const objects = names.map((name) => {
    only(document.$defs[name], `$defs.${name}`, OBJECT_KEYWORDS);
    return object(document.$defs[name], `$defs.${name}`, name, names);
  });
  objects.push(object(document, 'root', document.title, names));
  return { grammar, objects };
}

const lower = (name) => name[0].toLowerCase() + name.slice(1);

/** The bounds of an object's members: the length of a string, the size of a list or a map, and of what it holds. */
function boundsOf({ members }) {
  return members.flatMap((held) => [
    ...(held.max ? [[held.member, held.max]] : []),
    ...(held.of?.max ? [[`${held.member}Item`, held.of.max]] : []),
    ...(held.kind === 'map' ? [[`${held.member}Name`, held.nameMax]] : []),
  ]);
}

function typescriptType(held) {
  switch (held.kind) {
    case 'object':
      return `Raw${held.ref}`;
    case 'string':
      return 'string';
    case 'number':
      return held.equals === undefined ? 'number' : String(held.equals);
    case 'boolean':
      return 'boolean';
    case 'scalar':
      return 'string | number';
    case 'list':
      return `ReadonlyArray<${typescriptType(held.of)}>`;
    case 'map':
      return `Readonly<Record<string, ${typescriptType(held.of)}>>`;
    default:
      return 'unknown';
  }
}

function typescriptShape(held) {
  switch (held.kind) {
    case 'object':
      return `${lower(held.ref)}Shape`;
    case 'string':
    case 'scalar':
      return `{ kind: '${held.kind}', max: ${held.max || 'Number.POSITIVE_INFINITY'} }`;
    case 'number':
      return held.equals === undefined
        ? "{ kind: 'number' }"
        : `{ kind: 'number', equals: ${held.equals} }`;
    case 'list':
      return `{ kind: 'list', max: ${held.max}, of: ${typescriptShape(held.of)} }`;
    case 'map':
      return `{ kind: 'map', max: ${held.max}, key: ${held.nameMax}, of: ${typescriptShape(held.of)} }`;
    default:
      return `{ kind: '${held.kind}' }`;
  }
}

/** The objects with each after those it refers to, as a `const` must be declared. */
function referredFirst(objects) {
  const byName = new Map(objects.map((entry) => [entry.name, entry]));
  const ordered = new Set();
  const visit = (entry) => {
    if (ordered.has(entry)) {
      return;
    }

    for (const held of entry.members) {
      const ref = held.ref ?? held.of?.ref;
      if (ref !== undefined) {
        visit(byName.get(ref));
      }
    }

    ordered.add(entry);
  };
  objects.forEach(visit);
  return [...ordered];
}

function typescript({ grammar, objects }) {
  const manifest = objects.at(-1);
  const out = [
    '// Generated by scripts/gen-extension-manifest.mjs from extensions.v2.schema.json. Do not edit.',
    '',
    '/** What the JSON reader holds any manifest to, before it knows what a member is. */',
    `export const GRAMMAR = { ${GRAMMAR.map((name) => `${name}: ${grammar[name]}`).join(', ')} } as const;`,
    '',
    '/** The members of each object, in the order a sentence lists them. */',
    'export const MEMBERS = {',
    ...objects.map(
      ({ name, members }) =>
        `  ${lower(name)}: [${members.map((held) => `'${held.member}'`).join(', ')}],`,
    ),
    '} as const;',
    '',
    '/** The longest each string may be, in UTF-16 units, and the most each list and map may hold. */',
    'export const BOUNDS = {',
    ...objects.map(
      (entry) =>
        `  ${lower(entry.name)}: { ${boundsOf(entry)
          .map(([name, max]) => `${name}: ${max}`)
          .join(', ')} },`,
    ),
    '} as const;',
    '',
  ];
  out.push(
    '// What a manifest that has the shape holds. No member is required: the shape does not look for one, and `wire.ts` does.',
    '',
  );
  for (const { name, members } of objects) {
    out.push(
      `export type Raw${name} = {`,
      ...members.map((held) => `  readonly ${held.member}?: ${typescriptType(held)};`),
      '};',
      '',
    );
  }

  return out.join('\n');
}

/** The shape table, apart from the rest: the window reads it only for a manifest it refuses, and not with its entry. */
function shapes({ objects }) {
  const manifest = objects.at(-1);
  const out = [
    '// Generated by scripts/gen-extension-manifest.mjs from extensions.v2.schema.json. Do not edit.',
    '',
  ];
  out.push(
    'export type Shape =',
    "  | { readonly kind: 'object'; readonly members: Readonly<Record<string, Shape>> }",
    "  | { readonly kind: 'map'; readonly max: number; readonly key: number; readonly of: Shape }",
    "  | { readonly kind: 'list'; readonly max: number; readonly of: Shape }",
    "  | { readonly kind: 'string' | 'scalar'; readonly max: number }",
    "  | { readonly kind: 'number'; readonly equals?: number }",
    "  | { readonly kind: 'boolean' | 'any' };",
    '',
  );
  for (const { name, members } of referredFirst(objects)) {
    const declared =
      name === manifest.name ? `export const MANIFEST_SHAPE` : `const ${lower(name)}Shape`;
    out.push(
      `${declared}: Shape = {`,
      "  kind: 'object',",
      '  members: {',
      ...members.map((held) => `    ${held.member}: ${typescriptShape(held)},`),
      '  },',
      '};',
      '',
    );
  }

  return out.join('\n');
}

const INITIALISMS = { id: 'ID' };
const goName = (name) => INITIALISMS[name] ?? name[0].toUpperCase() + name.slice(1);

/** A member that may be absent is a pointer, or a list or map that is then nil: the host's rules ask whether it is there. */
function goType(held, required) {
  switch (held.kind) {
    case 'object':
      return `*${held.ref}`;
    case 'string':
      return required ? 'string' : '*string';
    case 'number':
      return required ? 'float64' : '*float64';
    case 'boolean':
      return required ? 'bool' : '*bool';
    case 'list':
      return `[]${goType(held.of, true).replace(/^\*/, '')}`;
    case 'map':
      return `map[string]${goType(held.of, true)}`;
    default:
      return 'jsontext.Value';
  }
}

function goShape(held) {
  switch (held.kind) {
    case 'object':
      return `${lower(held.ref)}Shape`;
    case 'string':
    case 'scalar':
      return `stringShape(${held.kind === 'string' ? 'kindString' : 'kindScalar'}, ${held.max})`;
    case 'number':
      return held.equals === undefined ? 'plainShape(kindNumber)' : `constantShape(${held.equals})`;
    case 'boolean':
      return 'plainShape(kindBoolean)';
    case 'list':
      return `listShape(${held.max}, ${goShape(held.of)})`;
    case 'map':
      return `mapShape(${held.max}, ${held.nameMax}, ${goShape(held.of)})`;
    default:
      return 'plainShape(kindAny)';
  }
}

/** The columns gofmt gives a run of lines: each cell but the last is padded to the longest of its column. */
function columns(rows) {
  const widths = [];
  for (const row of rows) {
    row.slice(0, -1).forEach((cell, index) => {
      widths[index] = Math.max(widths[index] ?? 0, cell.length);
    });
  }

  return rows.map(
    (row) =>
      `\t${row.map((cell, index) => (index === row.length - 1 ? cell : cell.padEnd(widths[index]))).join(' ')}`,
  );
}

function go({ grammar, objects }) {
  const manifest = objects.at(-1);
  const out = [
    '// Code generated by scripts/gen-extension-manifest.mjs from extensions.v2.schema.json. DO NOT EDIT.',
    '',
    'package extmanifest',
    '',
    'import "encoding/json/jsontext"',
    '',
    '// What Decode holds any manifest to, before it knows what a member is.',
    'const (',
    ...columns(
      GRAMMAR.map((name) => [name[0].toUpperCase() + name.slice(1), `= ${grammar[name]}`]),
    ),
    ')',
    '',
  ];
  for (const { name, members } of objects) {
    out.push(
      `// ${name} is ${name === manifest.name ? 'extensions.v2.json as it is written' : `a ${lower(name)} of a manifest`}.`,
      `type ${name} struct {`,
      ...columns(
        members.map((held) => [
          goName(held.member),
          goType(held, held.required),
          `\`json:"${held.member}"\``,
        ]),
      ),
      '}',
      '',
    );
  }

  for (const { name, members } of objects) {
    out.push(
      `var ${lower(name)}Shape = objectShape(map[string]*shape{`,
      ...columns(members.map((held) => [`"${held.member}":`, `${goShape(held)},`])),
      '})',
      '',
    );
  }

  return out.join('\n');
}

export function render(document = JSON.parse(readFileSync(SOURCE, 'utf8'))) {
  const schema = readSchema(document);
  return {
    [OUTPUTS.typescript]: typescript(schema),
    [OUTPUTS.shape]: shapes(schema),
    [OUTPUTS.go]: go(schema),
  };
}

function main(argv) {
  const check = argv.includes('--check');
  const stale = [];
  for (const [file, text] of Object.entries(render())) {
    let held;
    try {
      held = readFileSync(file, 'utf8');
    } catch {
      held = undefined;
    }

    if (held === text) {
      continue;
    }

    stale.push(path.relative(root, file));
    if (!check) {
      writeFileSync(file, text);
    }
  }

  if (check && stale.length > 0) {
    process.stderr.write(
      `Stale: ${stale.join(', ')}. Run node scripts/gen-extension-manifest.mjs\n`,
    );
    process.exitCode = 1;
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2));
}
