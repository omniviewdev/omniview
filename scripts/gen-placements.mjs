// The placement catalogue is one data file, `placements.v2.json`: every place the host draws what a plugin offers, the kind of protocol it takes, which action kinds its offers may carry, whether they may read what the subject is linked to, whether its outlets have a scope key, the
// limits that go with it, and, for a point the host declares itself (a host point), the protocol it publishes, the facts it supplies and the result it validates. It also names the owners the host reserves and the range of an offer's `order` hint. This script writes the two tables
// that read it, so that nothing else keeps a list of placements, a table of caps, a published protocol or a test written by hand for what a placement takes:
//
//   packages/omniviewdev-runtime/src/ui/extensions/placements.ts   the runtime's builders and wire decoder, the packager (through the decoder) and the host's extension authority
//   packages/omniviewdev-runtime/src/ui/extensions/outlets.gen.ts   which points name a resource and which placements have a connection, for the rules of the tests of an outlet
//   backend/pkg/plugin/extplace/placements_gen.go                   the Go checks of a manifest's host bindings and command offers
//
//   node scripts/gen-placements.mjs            writes both files
//   node scripts/gen-placements.mjs --check    writes nothing; exits 1 when a file is not what the JSON says
//
// Both files are checked in, and a plain test (`ui-next/plugins/host/extensions/placements.test.ts`, `backend/pkg/plugin/extplace/placements_test.go`) fails when one is stale. The output is already in the style of its language's formatter, so
// that running the formatter changes nothing.
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

export const SOURCE = path.join(
  root,
  'packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json',
);
export const OUTPUTS = Object.freeze({
  typescript: path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.ts'),
  outlets: path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/outlets.gen.ts'),
  go: path.join(root, 'backend/pkg/plugin/extplace/placements_gen.go'),
});

/** The closed vocabularies of an entry (docs: the UI placements plan, "The catalogue"). */
const KINDS = ['section', 'menu', 'view', 'item', 'cell'];
/** The kinds only a host point takes: an owner keeps `section`, `menu` and `view` for the points it declares, and a host point takes those too. An offer of an item answers the `result` of its point; a card's answer is a label and a value, a view and a menu have none, and a cell
 * answers nothing: it names where its value comes from (`cell` of its entry), and the host reads it. */
const HOST_KINDS = ['item', 'cell'];
/** Where the value of a cell can come from: a label of the row's resource, or the names of what the row is linked to. */
const SOURCES = ['label', 'linked'];
const CELL_MEMBERS = ['label', 'sources', 'widths'];
const LOADS = ['idle-after-paint', 'visible', 'chosen'];
/** The kinds an offer's `action` can have, and the kinds of offer that have an `action`. */
const ACTIONS = ['info', 'openView', 'openLinked', 'command', 'action'];
const CARRIES_ACTION = ['menu', 'item'];
/** The tags of a fact a point supplies. */
const FACT_TAGS = ['string', 'number', 'list'];
/** The rules of the offers of a panel: the longest word of its heading, and the heights of its body that an offer may ask for. */
const PANEL_MEMBERS = ['label', 'sizes'];

/** What a member of a result may be: a bounded value (`type`), or a word of a vocabulary the host owns (`vocabulary`). The catalogue names a vocabulary and does not copy its words: the window checks a value against the kit's own set. */
const RESULT_TYPES = { text: ['max'], whole: ['min', 'max'], flag: [] };
const VOCABULARIES = {
  icon: 'A kit `IconName`.',
  tone: "One of the kit's visual tones or a status role.",
};
const HOST_OWNER = 'host';
const DOCUMENT_MEMBERS = ['schemaVersion', 'reservedOwners', 'offerOrder', 'placements'];
const ORDER_MEMBERS = ['min', 'max', 'default'];
/** What a host point has: all of it together, and an owner's placement none of it. One of kind `item` has a `result` besides, and one of kind `cell` the rules of its offers (`cell`). */
const HOST_MEMBERS = ['hostPoint', 'facts', 'optional'];
const ENTRY_MEMBERS = [
  'placement',
  'kind',
  'actions',
  'linked',
  'scoped',
  'caps',
  'load',
  'orderable',
  'hideable',
];
/** What an outlet of a placement has, for the tests of a condition: `names: "resource"` where it is at one resource, and `connection` where it is read in one. Each is left out where it does not. */
const OUTLET_MEMBERS = ['names', 'connection'];
const CAPS_MEMBERS = ['surface', 'contributor', 'edgeWindow'];
const WORDS = /^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/;

function fail(at, expected) {
  throw new Error(`placements.v2.json ${at}: expected ${expected}`);
}

/** `value` is an object with every member of `required`, any of `optional`, and no other. */
function closed(value, at, required, optional = []) {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    fail(at, 'an object');
  }

  const members = [...required, ...optional];
  for (const key of Object.keys(value)) {
    if (!members.includes(key)) {
      fail(`${at}.${key}`, `no such member (the members are ${members.join(', ')})`);
    }
  }

  for (const key of required) {
    if (!Object.hasOwn(value, key)) {
      fail(`${at}.${key}`, 'this member');
    }
  }
}

const whole = (value, min) => Number.isSafeInteger(value) && value >= min;

function distinctWords(value, at, what) {
  if (
    !Array.isArray(value) ||
    value.some((word) => typeof word !== 'string' || !WORDS.test(word)) ||
    new Set(value).size !== value.length
  ) {
    fail(at, `a list of distinct ${what}`);
  }
}

function readResult(result, at) {
  closed(result, at, ['name', 'members']);
  if (typeof result.name !== 'string' || !/^[A-Z][A-Za-z0-9]*$/.test(result.name)) {
    fail(`${at}.name`, 'a type name in PascalCase');
  }

  if (
    typeof result.members !== 'object' ||
    result.members === null ||
    Array.isArray(result.members) ||
    Object.keys(result.members).length === 0
  ) {
    fail(`${at}.members`, 'a non-empty object of members');
  }

  for (const [name, spec] of Object.entries(result.members)) {
    const member = `${at}.members.${name}`;
    if (!/^[a-z][A-Za-z0-9]*$/.test(name)) {
      fail(member, 'a member name in camelCase');
    }

    if (typeof spec !== 'object' || spec === null || Array.isArray(spec)) {
      fail(member, 'an object');
    }

    if (Object.hasOwn(spec, 'vocabulary')) {
      closed(spec, member, ['vocabulary'], ['optional']);
      if (!Object.hasOwn(VOCABULARIES, spec.vocabulary)) {
        fail(`${member}.vocabulary`, `one of ${Object.keys(VOCABULARIES).join(', ')}`);
      }
    } else {
      if (!Object.hasOwn(RESULT_TYPES, spec.type)) {
        fail(`${member}.type`, `one of ${Object.keys(RESULT_TYPES).join(', ')}, or a vocabulary`);
      }

      closed(spec, member, ['type', ...RESULT_TYPES[spec.type]], ['optional']);
      if (RESULT_TYPES[spec.type].includes('max') && !whole(spec.max, 1)) {
        fail(`${member}.max`, 'a whole number of at least 1');
      }

      if (RESULT_TYPES[spec.type].includes('min') && (!whole(spec.min, 0) || spec.min > spec.max)) {
        fail(`${member}.min`, 'a whole number from 0 to max');
      }
    }

    if (spec.optional !== undefined && spec.optional !== true) {
      fail(`${member}.optional`, 'true, or to be omitted');
    }
  }
}

/** The rules of the offers of a cell: the longest header, the sources a value may come from, and the widths an offer may ask for. */
function readCell(cell, at) {
  closed(cell, at, CELL_MEMBERS);
  if (!whole(cell.label, 1)) {
    fail(`${at}.label`, 'a whole number of at least 1');
  }

  if (
    !Array.isArray(cell.sources) ||
    cell.sources.length === 0 ||
    cell.sources.some((source) => !SOURCES.includes(source)) ||
    new Set(cell.sources).size !== cell.sources.length
  ) {
    fail(
      `${at}.sources`,
      `a non-empty list of distinct sources, each one of ${SOURCES.join(', ')}`,
    );
  }

  distinctWords(cell.widths, `${at}.widths`, 'widths');
  if (cell.widths.length === 0) {
    fail(`${at}.widths`, 'a non-empty list of widths');
  }
}

function readPanel(panel, at) {
  closed(panel, at, PANEL_MEMBERS);
  if (!whole(panel.label, 1)) {
    fail(`${at}.label`, 'a whole number of at least 1');
  }

  distinctWords(panel.sizes, `${at}.sizes`, 'sizes');
  if (panel.sizes.length === 0) {
    fail(`${at}.sizes`, 'at least one size');
  }
}

function readHostPoint(entry, at, hosts) {
  closed(entry.hostPoint, `${at}.hostPoint`, ['id', 'protocol']);
  const { id, protocol } = entry.hostPoint;
  if (typeof id !== 'string' || !WORDS.test(id)) {
    fail(`${at}.hostPoint.id`, 'a lower-case id of words joined by hyphens');
  }

  if (
    typeof protocol !== 'string' ||
    !new RegExp(`^${HOST_OWNER}/[a-z][a-z0-9]*(?:-[a-z0-9]+)*@[1-9][0-9]{0,8}$`).test(protocol)
  ) {
    fail(`${at}.hostPoint.protocol`, `a ${HOST_OWNER}/name@major protocol id`);
  }

  if (hosts.ids.has(id)) {
    fail(`${at}.hostPoint.id`, `one host point for "${id}"`);
  }

  if (hosts.protocols.has(protocol)) {
    fail(`${at}.hostPoint.protocol`, `one host point for "${protocol}"`);
  }

  hosts.ids.add(id);
  hosts.protocols.add(protocol);

  if (
    !Object.hasOwn(entry, 'facts') ||
    typeof entry.facts !== 'object' ||
    entry.facts === null ||
    Array.isArray(entry.facts)
  ) {
    fail(`${at}.facts`, 'an object of facts');
  }

  for (const [name, tag] of Object.entries(entry.facts)) {
    if (!/^[a-z][A-Za-z0-9]*$/.test(name) || !FACT_TAGS.includes(tag)) {
      fail(
        `${at}.facts.${name}`,
        `a fact name in camelCase with a type of ${FACT_TAGS.join(', ')}`,
      );
    }
  }

  if (
    !Array.isArray(entry.optional) ||
    new Set(entry.optional).size !== entry.optional.length ||
    entry.optional.some((name) => !Object.hasOwn(entry.facts, name))
  ) {
    fail(`${at}.optional`, 'a list of distinct facts of this point');
  }
}

/** The catalogue of a parsed document, checked: closed members, closed vocabularies, one entry for each placement id, the facts of what its offers may carry and what its outlets have, whole positive caps, and all of what a host point has or none of it. */
export function readCatalogue(document) {
  closed(document, 'the document', DOCUMENT_MEMBERS);
  if (document.schemaVersion !== 2) {
    fail('schemaVersion', '2');
  }

  distinctWords(document.reservedOwners, 'reservedOwners', 'owner ids');
  if (!document.reservedOwners.includes(HOST_OWNER)) {
    fail('reservedOwners', `a list that holds "${HOST_OWNER}", the owner of every host point`);
  }

  closed(document.offerOrder, 'offerOrder', ORDER_MEMBERS);
  const { min, max, default: standard } = document.offerOrder;
  if (!whole(min, 0) || !whole(max, min) || !whole(standard, min) || standard > max) {
    fail('offerOrder', 'whole numbers with min at most default at most max');
  }

  if (!Array.isArray(document.placements) || document.placements.length === 0) {
    fail('placements', 'a non-empty array');
  }

  const seen = new Set();
  const hosts = { ids: new Set(), protocols: new Set() };
  const results = new Set();
  const placements = document.placements.map((entry, index) => {
    const at = `placements[${index}]`;
    const host =
      typeof entry === 'object' &&
      entry !== null &&
      [...HOST_MEMBERS, 'result', 'cell', 'panel'].some((key) => Object.hasOwn(entry, key));
    const answers = host && entry.kind === 'item';
    const drawn = host && entry.kind === 'cell';
    const framed = host && entry.kind === 'view' && Object.hasOwn(entry, 'panel');
    closed(
      entry,
      at,
      [
        ...ENTRY_MEMBERS,
        ...(host ? HOST_MEMBERS : []),
        ...(answers ? ['result'] : []),
        ...(drawn ? ['cell'] : []),
        ...(framed ? ['panel'] : []),
      ],
      OUTLET_MEMBERS,
    );
    if (typeof entry.placement !== 'string' || !WORDS.test(entry.placement)) {
      fail(`${at}.placement`, 'a lower-case id of words joined by hyphens');
    }

    if (seen.has(entry.placement)) {
      fail(`${at}.placement`, `one entry for "${entry.placement}"`);
    }

    seen.add(entry.placement);
    if (!KINDS.includes(entry.kind)) {
      fail(`${at}.kind`, `one of ${KINDS.join(', ')}`);
    }

    if (!host && HOST_KINDS.includes(entry.kind)) {
      fail(
        `${at}.${HOST_MEMBERS[0]}`,
        `this member: only a host point takes an offer of kind ${entry.kind}`,
      );
    }

    if (host) {
      readHostPoint(entry, at, hosts);
    }

    if (answers) {
      readResult(entry.result, `${at}.result`);
      if (results.has(entry.result.name)) {
        fail(`${at}.result.name`, `one result named "${entry.result.name}"`);
      }

      results.add(entry.result.name);
    }

    if (drawn) {
      readCell(entry.cell, `${at}.cell`);
    }

    if (framed) {
      readPanel(entry.panel, `${at}.panel`);
    }

    if (
      !Array.isArray(entry.actions) ||
      entry.actions.some((action) => !ACTIONS.includes(action)) ||
      new Set(entry.actions).size !== entry.actions.length
    ) {
      fail(`${at}.actions`, `a list of distinct action kinds, each one of ${ACTIONS.join(', ')}`);
    }

    if (entry.actions.length > 0 && !CARRIES_ACTION.includes(entry.kind)) {
      fail(`${at}.actions`, `an empty list: an offer of kind ${entry.kind} has no action`);
    }

    for (const key of ['linked', 'scoped']) {
      if (typeof entry[key] !== 'boolean') {
        fail(`${at}.${key}`, 'true or false');
      }
    }

    if (entry.linked && entry.kind !== 'view' && entry.kind !== 'section') {
      fail(
        `${at}.linked`,
        `false: only a view or a section reads links, and this one is of kind ${entry.kind}`,
      );
    }

    if (entry.names !== undefined && entry.names !== 'resource') {
      fail(`${at}.names`, '"resource", or to be omitted');
    }

    // Only the host knows which resource its point is at: at a plugin's point the facts are the plugin's own words.
    if (entry.names !== undefined && !host) {
      fail(`${at}.names`, 'no such member: only a host point names a resource');
    }

    if (entry.connection !== undefined && entry.connection !== true) {
      fail(`${at}.connection`, 'true, or to be omitted');
    }

    if (entry.names !== undefined && entry.connection !== true) {
      fail(`${at}.connection`, 'true: a resource is read in a connection');
    }

    closed(entry.caps, `${at}.caps`, CAPS_MEMBERS);
    for (const key of CAPS_MEMBERS) {
      if (!Number.isSafeInteger(entry.caps[key]) || entry.caps[key] < 1) {
        fail(`${at}.caps.${key}`, 'a whole number of at least 1');
      }
    }

    if (!LOADS.includes(entry.load)) {
      fail(`${at}.load`, `one of ${LOADS.join(', ')}`);
    }

    for (const key of ['orderable', 'hideable']) {
      if (typeof entry[key] !== 'boolean') {
        fail(`${at}.${key}`, 'true or false');
      }
    }

    return entry;
  });
  return { reservedOwners: document.reservedOwners, offerOrder: document.offerOrder, placements };
}

const HEADER =
  'Generated by scripts/gen-placements.mjs from placements.v2.json. Do not edit: change the JSON and run `node scripts/gen-placements.mjs`.';

const camel = (id) => id.replace(/-(\w)/g, (_, letter) => letter.toUpperCase());
const pascal = (id) => {
  const word = camel(id);
  return word[0].toUpperCase() + word.slice(1);
};

/** The words of a point's id as its name: `status-bar` is "Status bar". */
const nameOf = (id) => {
  const words = id.replace(/-/g, ' ');
  return words[0].toUpperCase() + words.slice(1);
};

const isHost = (entry) => Object.hasOwn(entry, 'hostPoint');

/** The build of a catalogue, whatever the formatting of the file it is read from: the generation of the host's own source. Both languages name it, so that a native check of a command at a host point is for the build of the window that asks. */
const generationOf = (catalogue) =>
  createHash('sha256').update(JSON.stringify(catalogue)).digest('hex').slice(0, 16);

/** The kinds the entries take, in the order they first appear. */
const kindsOf = (entries) => [...new Set(entries.map((entry) => entry.kind))];

const strings = (values) => values.map((value) => `'${value}'`).join(', ');

const key = (name) => (/^[A-Za-z_$][\w$]*$/.test(name) ? name : `'${name}'`);
const scalar = (value) => (typeof value === 'string' ? `'${value}'` : String(value));

/** A frozen constant: a list, or an object of scalars and lists, on one line, and an object with objects in it a member to a line, closed at `depth`. */
function frozen(value, depth) {
  if (Array.isArray(value)) {
    return `Object.freeze([${value.map(scalar).join(', ')}] as const)`;
  }

  const members = Object.entries(value);
  if (members.length === 0) {
    return 'Object.freeze({} as const)';
  }

  if (members.every(([, member]) => typeof member !== 'object' || Array.isArray(member))) {
    return `Object.freeze({ ${members.map(([name, member]) => `${key(name)}: ${typeof member === 'object' ? frozen(member, depth) : scalar(member)}`).join(', ')} } as const)`;
  }

  const inner = '  '.repeat(depth + 1);
  return `Object.freeze({\n${members.map(([name, member]) => `${inner}${key(name)}: ${typeof member === 'object' ? frozen(member, depth + 1) : scalar(member)},`).join('\n')}\n${'  '.repeat(depth)}} as const)`;
}

const TYPESCRIPT_OF = { text: 'string', whole: 'number', flag: 'boolean' };

/** What a member of a result says of itself, for the comment above it. */
function saying(spec) {
  if (spec.vocabulary !== undefined) {
    return VOCABULARIES[spec.vocabulary];
  }

  if (spec.type === 'text') {
    return `At most ${spec.max} UTF-16 units.`;
  }

  return spec.type === 'whole' ? `A whole number from ${spec.min} to ${spec.max}.` : undefined;
}

/** The type of a result: what an offer at a host point answers. */
function renderResult(entry) {
  const { name, members } = entry.result;
  const lines = Object.entries(members).map(([member, spec]) => {
    const said = saying(spec);
    const type = spec.vocabulary === undefined ? TYPESCRIPT_OF[spec.type] : 'string';
    return `${said === undefined ? '' : `  /** ${said} */\n`}  readonly ${member}${spec.optional === true ? '?' : ''}: ${type};`;
  });
  return `/** What an offer at the \`${entry.hostPoint.id}\` point answers (\`${entry.hostPoint.protocol}\`). The bounds are the \`result\` of its entry in the catalogue, which the window checks an answer against. */
export type ${name} = {
${lines.join('\n')}
};`;
}

/** The TypeScript of the catalogue: the frozen table, the protocols and points the host publishes, the types derived from them and the lookups the decoder and the authority use. */
export function renderTypeScript(catalogue) {
  const { reservedOwners, offerOrder, placements: entries } = catalogue;
  const hosts = entries.filter(isHost);
  // What an outlet has is of `outlets.gen.ts`: the window does not carry it.
  // The facts that points supply, and which of them are optional, are written once each, whatever number of points have the same.
  const shared = new Map();
  const share = (name, value) => {
    const written = frozen(value, 0);
    const held =
      shared.get(written) ??
      `${name}_${[...shared.values()].filter((other) => other.startsWith(name)).length + 1}`;
    shared.set(written, held);
    return held;
  };
  const table = entries
    .map((entry) => {
      const host = isHost(entry)
        ? `{ hostPoint: ${frozen(entry.hostPoint, 1)}, facts: ${share('FACTS', entry.facts)}, optional: ${share('OPTIONAL', entry.optional)}${entry.result === undefined ? '' : `, result: ${frozen(entry.result, 1)}`} }`
        : '{}';
      return `  '${entry.placement}': placed('${entry.placement}', '${entry.kind}', [${strings(entry.actions)}], ${entry.linked}, ${entry.scoped}, ${entry.caps.surface}, ${entry.caps.contributor}, ${entry.caps.edgeWindow}, '${entry.load}', ${entry.orderable}, ${entry.hideable}, ${host}),`;
    })
    .join('\n');
  const byKind = kindsOf(entries)
    .map(
      (kind) =>
        `  ${kind}: Object.freeze([${strings(entries.filter((entry) => entry.kind === kind).map((entry) => entry.placement))}] as const),`,
    )
    .join('\n');
  const ownerKinds = kindsOf(entries.filter((entry) => !isHost(entry)));
  const protocols = hosts
    .map(
      (entry) =>
        `  '${entry.hostPoint.protocol}': published('${entry.hostPoint.protocol}', '${entry.kind}', ${share('FACTS', entry.facts)}, ${share('OPTIONAL', entry.optional)}),`,
    )
    .join('\n');
  const points = hosts
    .map(
      (entry) =>
        `  ${camel(entry.hostPoint.id)}: declared('${entry.hostPoint.id}', '${nameOf(entry.hostPoint.id)}', PUBLISHED_PROTOCOLS['${entry.hostPoint.protocol}'], '${entry.placement}'),`,
    )
    .join('\n');
  const constants = [...shared].map(([written, name]) => `const ${name} = ${written};`).join('\n');
  const answering = hosts.filter((entry) => entry.result !== undefined);
  const results = answering.map(renderResult).join('\n\n');
  const generation = generationOf(catalogue);
  return `// ${HEADER}

// Every place the host draws what a plugin offers, with the kind of protocol it takes, the action kinds its offers may carry (\`actions\`), whether they may read what the subject of the page is linked to (\`linked\`), whether an outlet there has a scope key (\`scoped\`), and the limits that go with it.
// A point the host declares itself also has the protocol it publishes (\`hostPoint\`), the facts it supplies (\`facts\`, \`optional\`) and the result it validates (\`result\`).
// The runtime's builders and wire decoder, the packager (through the decoder) and the host's extension authority read it from here, and the Go checks read the same file as placements_gen.go: no other code keeps a list of placements, a table of caps or a test of what a placement takes.

// The builders of the entries below name their members once, for the size of the window's entry; each keeps the literal type of what it is given.
function placed<const P extends string, const K extends string, const A extends readonly string[], const L extends boolean, const S extends boolean, const Su extends number, const C extends number, const W extends number, const Ld extends string, const O extends boolean, const H extends boolean, const X extends object>(
  placement: P, kind: K, actions: A, linked: L, scoped: S, surface: Su, contributor: C, edgeWindow: W, load: Ld, orderable: O, hideable: H, host: X,
) {
  return Object.freeze({ placement, kind, ...host, actions: Object.freeze(actions), linked, scoped, caps: Object.freeze({ surface, contributor, edgeWindow } as const), load, orderable, hideable } as const);
}

function published<const I extends string, const K extends string, const F extends object, const O extends readonly string[]>(id: I, kind: K, fields: F, optional: O) {
  return Object.freeze({ id, published: true, kind, fields, optional } as const);
}

function declared<const I extends string, const L extends string, const Pr extends object, const Pl extends string>(id: I, label: L, protocol: Pr, placement: Pl) {
  return Object.freeze({ owner: '${HOST_OWNER}', id, label, protocol, placement } as const);
}

${constants}

export const PLACEMENTS = Object.freeze({
${table}
} as const);

/** The id of a placement. */
export type Placement = keyof typeof PLACEMENTS;

/** What a placement takes: a protocol of this kind. */
export type PlacementKind = (typeof PLACEMENTS)[Placement]['kind'];

/** The placements that take protocols of one kind. */
export type PlacementOf<K extends PlacementKind> = { [P in Placement]: (typeof PLACEMENTS)[P]['kind'] extends K ? P : never }[Placement];

/** The kinds an offer's action can have. A placement lists the ones its offers may carry. */
export type ActionKind = ${ACTIONS.map((action) => `'${action}'`).join(' | ')};

/** Whether an offer at \`placement\` may carry an action of this kind: the \`actions\` of its entry. */
export function placementTakes(placement: Placement, action: ActionKind): boolean {
  return (PLACEMENTS[placement].actions as readonly ActionKind[]).includes(action);
}

/** The placements of each kind, in the order of the catalogue. */
export const PLACEMENTS_BY_KIND = Object.freeze({
${byKind}
});

/** Whether \`value\` is a placement that takes protocols of \`kind\`. */
export function isPlacementOf<K extends PlacementKind>(kind: K, value: unknown): value is PlacementOf<K> {
  return PLACEMENTS_BY_KIND[kind].some((placement) => placement === value);
}

/** The kinds of protocol a plugin may define for the points it declares: those of the placements that are not host points. */
export const OWNER_KINDS = Object.freeze([${strings(ownerKinds)}] as const);

/** The owner of every point the host declares. */
export const HOST_OWNER = '${HOST_OWNER}';

/** The generation of the host's own source: names this build of the catalogue, and is fixed for as long as the window runs. */
export const HOST_GENERATION = '${generation}';

/** The owners the host keeps to itself: no installed plugin has one of these ids, and no plugin declares a point or a protocol under one. */
export const RESERVED_OWNERS = Object.freeze([${strings(reservedOwners)}] as const);

/** Whether \`owner\` is one the host keeps to itself. */
export function isReservedOwner(owner: string): boolean {
  return RESERVED_OWNERS.some((reserved) => reserved === owner);
}

/** The range of an offer's \`order\` hint at a host point, and what an offer that gives none has. */
export const OFFER_ORDER = Object.freeze({ min: ${offerOrder.min}, max: ${offerOrder.max}, default: ${offerOrder.default} } as const);

/** The protocols the host publishes, by id: an offer names one and carries no definition of its own, so the catalogue is the definition. */
export const PUBLISHED_PROTOCOLS = Object.freeze({
${protocols}
} as const);

/** A protocol the host publishes. */
export type PublishedProtocol = (typeof PUBLISHED_PROTOCOLS)[keyof typeof PUBLISHED_PROTOCOLS];

/** The protocol the host publishes under \`id\`, and nothing for any other name. */
export function publishedProtocol(id: string): PublishedProtocol | undefined {
  return Object.prototype.hasOwnProperty.call(PUBLISHED_PROTOCOLS, id) ? PUBLISHED_PROTOCOLS[id as keyof typeof PUBLISHED_PROTOCOLS] : undefined;
}

/** The points the host declares, by the name an author writes. */
export const HOST_POINTS = Object.freeze({
${points}
} as const);

/** A point the host declares. */
export type HostPoint = (typeof HOST_POINTS)[keyof typeof HOST_POINTS];

const HOST_POINT_BY_TARGET = new Map<string, HostPoint>(Object.values(HOST_POINTS).map((point) => [\`\${point.owner}/\${point.id}\`, point]));

/** The point the host declares as an offer's binding names it (\`host/status-bar\`), and nothing for any other name. */
export function hostPointOf(target: string): HostPoint | undefined {
  return HOST_POINT_BY_TARGET.get(target);
}

${results}

/** What an offer answers, by the protocol it is built to. */
type Results = { ${answering.map((entry) => `'${entry.hostPoint.protocol}': ${entry.result.name}`).join('; ')} };
export type ResultOf<P extends PublishedProtocol> = P['id'] extends keyof Results ? Results[P['id']] : never;
`;
}

/** What a test of an outlet asks of. It is a module of its own, so that the window reads it with the rules of those tests and not with its entry. */
const renderOutlets = ({ placements: entries }) => {
  const named = entries.filter((entry) => entry.names !== undefined);
  const naming = strings(named.map((entry) => `${HOST_OWNER}/${entry.hostPoint.id}`));
  const namingIds = named.map((entry) => strings([entry.hostPoint.id])).join(' | ');
  const connected = strings(
    entries.filter((entry) => entry.connection !== undefined).map((entry) => entry.placement),
  );
  const cells = entries
    .filter((entry) => entry.cell !== undefined)
    .map((entry) => `  '${entry.hostPoint.protocol}': ${frozen(entry.cell, 1)},`)
    .join('\n');
  const panels = entries
    .filter((entry) => entry.panel !== undefined)
    .map((entry) => `  '${entry.hostPoint.protocol}': ${frozen(entry.panel, 1)},`)
    .join('\n');
  return `// ${HEADER}

import type { Placement } from './placements.js';

/** The points that name a resource, as a binding names them: points of the host, and what a \`type\` or a \`label\` test asks of. It is told by point and never by placement. */
export const NAMING_POINTS: ReadonlySet<string> = new Set([${naming}]);

/** The ids of those points of the host: what the types of an offer's \`when\` are held to. */
export type NamingPointId = ${namingIds};

/** The placements whose outlet is read in a connection: what a \`serves\` test asks of. */
export const IN_CONNECTION: ReadonlySet<Placement> = new Set([${connected}] as const);

/** What an offer of a cell may be, by the protocol of its point: the longest header, where its value may come from and the widths it may ask for (\`cell\` of the catalogue). */
export const CELLS = Object.freeze({
${cells}
} as const);

/** What an offer of a panel may be, by the protocol of its point: the longest word of its heading and the sizes it may ask for (\`panel\` of the catalogue). */
export const PANELS = Object.freeze({
${panels}
} as const);
`;
};

/** The Go of the catalogue, in gofmt's own layout: names are padded the way it pads them, and every composite literal sits on one line, which it leaves alone. */
export function renderGo(catalogue) {
  const { reservedOwners, offerOrder, placements: entries } = catalogue;
  const kinds = kindsOf(entries);
  const loads = [...new Set(entries.map((entry) => entry.load))];
  const block = (names) => {
    const width = Math.max(...names.map(([name]) => name.length));
    return names
      .map(
        ([name, value]) =>
          `\t${name.padEnd(width)} = ${typeof value === 'number' ? String(value) : `"${value}"`}`,
      )
      .join('\n');
  };
  const fields = (list) => {
    const width = Math.max(...list.map(([name]) => name.length));
    return list.map(([name, type]) => `\t${name.padEnd(width)} ${type}`).join('\n');
  };
  const goStrings = (values) => values.map((value) => `"${value}"`).join(', ');
  const member = ([name, spec]) => [
    `Name: "${name}"`,
    spec.vocabulary === undefined ? `Type: "${spec.type}"` : `Vocabulary: "${spec.vocabulary}"`,
    ...(spec.type === 'whole' ? [`Min: ${spec.min}`] : []),
    ...(spec.max === undefined ? [] : [`Max: ${spec.max}`]),
    ...(spec.optional === true ? ['Optional: true'] : []),
  ];
  const host = (entry) =>
    isHost(entry)
      ? [
          `HostPoint: &HostPoint{ID: "${entry.hostPoint.id}", Protocol: "${entry.hostPoint.protocol}"}`,
          `Facts: map[string]string{${Object.entries(entry.facts)
            .map(([name, tag]) => `"${name}": "${tag}"`)
            .join(', ')}}`,
          `Optional: []string{${goStrings(entry.optional)}}`,
          ...(entry.result === undefined
            ? []
            : [
                `Result: &Result{Name: "${entry.result.name}", Members: []ResultMember{${Object.entries(
                  entry.result.members,
                )
                  .map((spec) => `{${member(spec).join(', ')}}`)
                  .join(', ')}}}`,
              ]),
          ...(entry.cell === undefined
            ? []
            : [
                `Cell: &Cell{Label: ${entry.cell.label}, Sources: []string{${goStrings(entry.cell.sources)}}, Widths: []string{${goStrings(entry.cell.widths)}}}`,
              ]),
          ...(entry.panel === undefined
            ? []
            : [
                `Panel: &Panel{Label: ${entry.panel.label}, Sizes: []string{${goStrings(entry.panel.sizes)}}}`,
              ]),
        ]
      : [];
  const rows = entries
    .map(
      (entry) =>
        `\t{${[
          `Placement: "${entry.placement}"`,
          `Kind: "${entry.kind}"`,
          ...host(entry),
          `Actions: []string{${goStrings(entry.actions)}}`,
          `Linked: ${entry.linked}`,
          `Scoped: ${entry.scoped}`,
          `Names: "${entry.names ?? ''}"`,
          `Connection: ${entry.connection === true}`,
          `Caps: Caps{Surface: ${entry.caps.surface}, Contributor: ${entry.caps.contributor}, EdgeWindow: ${entry.caps.edgeWindow}}`,
          `Load: "${entry.load}"`,
          `Orderable: ${entry.orderable}`,
          `Hideable: ${entry.hideable}`,
        ].join(', ')}},`,
    )
    .join('\n');
  return `// Code generated by scripts/gen-placements.mjs from placements.v2.json; DO NOT EDIT.

// Package extplace is the Go side of the placement catalogue: every place the host draws what a plugin offers, with the kind of protocol it takes, the action kinds its offers may carry and the limits that go with it, and, for a point the host declares itself,
// the protocol it publishes, the facts it supplies and the result it validates, or what an offer of a cell may name there. It names the owners the host reserves too.
// The renderer reads the same file (packages/omniviewdev-runtime/src/ui/extensions/placements.v2.json) as placements.ts, so Go keeps no list of placements of its own.
// Change the JSON and run \`node scripts/gen-placements.mjs\`; a test fails when this file is stale.
package extplace

import (
	"maps"
	"slices"
)

// The kinds of protocol a placement takes.
const (
${block(kinds.map((kind) => [`Kind${pascal(kind)}`, kind]))}
)

// The ids of the placements.
const (
${block(entries.map((entry) => [`Placement${pascal(entry.placement)}`, entry.placement]))}
)

// The kinds of action an offer may carry.
const (
${block(ACTIONS.map((action) => [`Action${pascal(action)}`, action]))}
)

// When a placement's code may load.
const (
${block(loads.map((load) => [`Load${pascal(load)}`, load]))}
)

// HostOwner is the owner of every point the host declares.
const HostOwner = "${HOST_OWNER}"

// HostGeneration names this build of the catalogue: the generation of the host's own source in the window (HOST_GENERATION of placements.ts), which the window gives as the generation of the owner of a point the host declares.
const HostGeneration = "${generationOf(catalogue)}"

// The range of an offer's order hint at a host point, and what an offer that gives none has.
const (
${block([
  ['OfferOrderMin', offerOrder.min],
  ['OfferOrderMax', offerOrder.max],
  ['OfferOrderDefault', offerOrder.default],
])}
)

// reservedOwners are the owners the host keeps to itself: no installed plugin has one of these ids, and no plugin declares a point or a protocol under one.
var reservedOwners = []string{${goStrings(reservedOwners)}}

// ReservedOwner reports whether an owner is one the host keeps to itself.
func ReservedOwner(owner string) bool {
	return slices.Contains(reservedOwners, owner)
}

// Caps are the limits of one placement: the offers it shows in all, the offers one contributor can place there, and how many of a contributor's bindings at one point are considered.
type Caps struct {
${fields([
  ['Surface', 'int'],
  ['Contributor', 'int'],
  ['EdgeWindow', 'int'],
])}
}

// HostPoint is the point the host declares at a placement: its id (the target of a binding is HostOwner, a slash and the id) and the protocol it publishes.
type HostPoint struct {
${fields([
  ['ID', 'string'],
  ['Protocol', 'string'],
])}
}

// ResultMember is one member of what an offer at a host point answers. Type is text, whole or flag, with the bounds that go with it, and Vocabulary names a set of words the host owns (an icon, a tone) that the catalogue does not copy: one of the two is set.
type ResultMember struct {
${fields([
  ['Name', 'string'],
  ['Type', 'string'],
  ['Vocabulary', 'string'],
  ['Min', 'int'],
  ['Max', 'int'],
  ['Optional', 'bool'],
])}
}

// Result is what an offer at a host point answers, as the window checks it.
type Result struct {
${fields([
  ['Name', 'string'],
  ['Members', '[]ResultMember'],
])}
}

// Cell is what an offer of a cell may be at a host point: the longest header, where its value may come from, and the widths it may ask for.
type Cell struct {
${fields([
  ['Label', 'int'],
  ['Sources', '[]string'],
  ['Widths', '[]string'],
])}
}

// Panel is what an offer of a panel may be at a host point: the longest word of its heading, and the heights of its body it may ask for.
type Panel struct {
${fields([
  ['Label', 'int'],
  ['Sizes', '[]string'],
])}
}

// Entry is one placement of the catalogue. Actions lists the kinds of action an offer there may carry, Linked says whether an offer there may read what the subject of the page is linked to, and Scoped whether an outlet there has a scope key.
// Names is "resource" where an outlet there is at one resource, and Connection says whether it is read in a connection: a condition tests only what its outlet has.
// A host point has what an owner's placement has not: HostPoint, the Facts it supplies (name to string, number or list), which of them are Optional, for an item the Result it validates, for a cell what its offers may name (Cell), and for a panel its frame (Panel). All are nil on an owner's placement.
type Entry struct {
${fields([
  ['Placement', 'string'],
  ['Kind', 'string'],
  ['HostPoint', '*HostPoint'],
  ['Facts', 'map[string]string'],
  ['Optional', '[]string'],
  ['Result', '*Result'],
  ['Cell', '*Cell'],
  ['Panel', '*Panel'],
  ['Actions', '[]string'],
  ['Linked', 'bool'],
  ['Scoped', 'bool'],
  ['Names', 'string'],
  ['Connection', 'bool'],
  ['Caps', 'Caps'],
  ['Load', 'string'],
  ['Orderable', 'bool'],
  ['Hideable', 'bool'],
])}
}

// Takes reports whether an offer at the placement may carry an action of this kind.
func (e Entry) Takes(action string) bool {
	return slices.Contains(e.Actions, action)
}

// clone is the entry with nothing shared with the catalogue.
func (e Entry) clone() Entry {
	e.Actions = slices.Clone(e.Actions)
	e.Optional = slices.Clone(e.Optional)
	e.Facts = maps.Clone(e.Facts)
	if e.HostPoint != nil {
		point := *e.HostPoint
		e.HostPoint = &point
	}
	if e.Result != nil {
		result := *e.Result
		result.Members = slices.Clone(result.Members)
		e.Result = &result
	}
	if e.Cell != nil {
		cell := *e.Cell
		cell.Sources = slices.Clone(cell.Sources)
		cell.Widths = slices.Clone(cell.Widths)
		e.Cell = &cell
	}
	if e.Panel != nil {
		panel := *e.Panel
		panel.Sizes = slices.Clone(panel.Sizes)
		e.Panel = &panel
	}
	return e
}

var catalogue = []Entry{
${rows}
}

// All returns every placement, in the order of the catalogue. Nothing the caller changes in it changes the catalogue.
func All() []Entry {
	entries := make([]Entry, len(catalogue))
	for i, entry := range catalogue {
		entries[i] = entry.clone()
	}
	return entries
}

// Lookup returns the entry of a placement id, and false for a name that is not a placement. Nothing the caller changes in it changes the catalogue.
func Lookup(placement string) (Entry, bool) {
	for _, entry := range catalogue {
		if entry.Placement == placement {
			return entry.clone(), true
		}
	}
	return Entry{}, false
}

// LookupHostPoint returns the entry of the point the host declares as an offer's binding names it (HostOwner, a slash and the id of the point), and false for any other name. Nothing the caller changes in it changes the catalogue.
func LookupHostPoint(target string) (Entry, bool) {
	for _, entry := range catalogue {
		if entry.HostPoint != nil && HostOwner+"/"+entry.HostPoint.ID == target {
			return entry.clone(), true
		}
	}
	return Entry{}, false
}

// LookupProtocol returns the entry of the host point that publishes a protocol id, and false for a protocol the host does not publish. Nothing the caller changes in it changes the catalogue.
func LookupProtocol(protocol string) (Entry, bool) {
	for _, entry := range catalogue {
		if entry.HostPoint != nil && entry.HostPoint.Protocol == protocol {
			return entry.clone(), true
		}
	}
	return Entry{}, false
}
`;
}

/** What each output file must hold for the catalogue file as it is on disk. */
export function render() {
  const catalogue = readCatalogue(JSON.parse(readFileSync(SOURCE, 'utf8')));
  return {
    [OUTPUTS.typescript]: renderTypeScript(catalogue),
    [OUTPUTS.outlets]: renderOutlets(catalogue),
    [OUTPUTS.go]: renderGo(catalogue),
  };
}

function main(argv) {
  const check = argv.includes('--check');
  const wanted = render();
  const stale = [];
  for (const [file, text] of Object.entries(wanted)) {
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
    process.stderr.write(`Stale: ${stale.join(', ')}. Run node scripts/gen-placements.mjs\n`);
    process.exitCode = 1;
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2));
}
