// The placement catalogue is one data file, `placements.v1.json`: every place the host draws what a plugin offers, the kind of protocol it takes, which action kinds its offers may carry, whether they may ask for the owner's read, whether its outlets have a scope key, and the
// limits that go with it. This script writes the two tables that read it, so that nothing else keeps a list of placements, a table of caps or a test written by hand for what a placement takes:
//
//   packages/omniviewdev-runtime/src/ui/extensions/placements.ts   the runtime's builders and wire decoder, the packager (through the decoder) and the host's extension authority
//   backend/pkg/plugin/extplace/placements_gen.go                   the Go checks of a manifest's command offers
//
//   node scripts/gen-placements.mjs            writes both files
//   node scripts/gen-placements.mjs --check    writes nothing; exits 1 when a file is not what the JSON says
//
// Both files are checked in, and a plain test (`ui-next/plugins/host/placements.test.ts`, `backend/pkg/plugin/extplace/placements_test.go`) fails when one is stale. The output is already in the style of its language's formatter, so
// that running the formatter changes nothing.
import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

export const SOURCE = path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.v1.json');
export const OUTPUTS = Object.freeze({
  typescript: path.join(root, 'packages/omniviewdev-runtime/src/ui/extensions/placements.ts'),
  go: path.join(root, 'backend/pkg/plugin/extplace/placements_gen.go'),
});

/** The closed vocabularies of an entry (docs: the UI placements plan, "The catalogue"). */
const KINDS = ['section', 'menu', 'view', 'item', 'cell'];
const LOADS = ['idle-after-paint', 'visible', 'chosen'];
/** The kinds an offer's `action` can have, and the kinds of offer that have an `action`. */
const ACTIONS = ['info', 'openView', 'command', 'action'];
const CARRIES_ACTION = ['menu', 'item'];
const ENTRY_MEMBERS = ['placement', 'kind', 'actions', 'read', 'scoped', 'caps', 'load', 'orderable', 'hideable'];
const CAPS_MEMBERS = ['surface', 'contributor', 'edgeWindow'];

function fail(at, expected) {
  throw new Error(`placements.v1.json ${at}: expected ${expected}`);
}

function closed(value, at, members) {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    fail(at, 'an object');
  }

  for (const key of Object.keys(value)) {
    if (!members.includes(key)) {
      fail(`${at}.${key}`, `no such member (the members are ${members.join(', ')})`);
    }
  }

  for (const key of members) {
    if (!Object.hasOwn(value, key)) {
      fail(`${at}.${key}`, 'this member');
    }
  }
}

/** The entries of a parsed catalogue, checked: closed members, closed vocabularies, one entry for each placement id, the facts of what its offers may carry and what its outlets have, whole positive caps. */
export function readCatalogue(document) {
  closed(document, 'the document', ['schemaVersion', 'placements']);
  if (document.schemaVersion !== 1) {
    fail('schemaVersion', '1');
  }

  if (!Array.isArray(document.placements) || document.placements.length === 0) {
    fail('placements', 'a non-empty array');
  }

  const seen = new Set();
  return document.placements.map((entry, index) => {
    const at = `placements[${index}]`;
    closed(entry, at, ENTRY_MEMBERS);
    if (typeof entry.placement !== 'string' || !/^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$/.test(entry.placement)) {
      fail(`${at}.placement`, 'a lower-case id of words joined by hyphens');
    }

    if (seen.has(entry.placement)) {
      fail(`${at}.placement`, `one entry for "${entry.placement}"`);
    }

    seen.add(entry.placement);
    if (!KINDS.includes(entry.kind)) {
      fail(`${at}.kind`, `one of ${KINDS.join(', ')}`);
    }

    if (!Array.isArray(entry.actions) || entry.actions.some((action) => !ACTIONS.includes(action)) || new Set(entry.actions).size !== entry.actions.length) {
      fail(`${at}.actions`, `a list of distinct action kinds, each one of ${ACTIONS.join(', ')}`);
    }

    if (entry.actions.length > 0 && !CARRIES_ACTION.includes(entry.kind)) {
      fail(`${at}.actions`, `an empty list: an offer of kind ${entry.kind} has no action`);
    }

    for (const key of ['read', 'scoped']) {
      if (typeof entry[key] !== 'boolean') {
        fail(`${at}.${key}`, 'true or false');
      }
    }

    if (entry.read && entry.kind !== 'view') {
      fail(`${at}.read`, `false: only a view offer asks for a read, and this one is of kind ${entry.kind}`);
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
}

const HEADER = 'Generated by scripts/gen-placements.mjs from placements.v1.json. Do not edit: change the JSON and run `node scripts/gen-placements.mjs`.';

const camel = (id) => id.replace(/-(\w)/g, (_, letter) => letter.toUpperCase());
const pascal = (id) => {
  const word = camel(id);
  return word[0].toUpperCase() + word.slice(1);
};

/** The kinds the catalogue uses, in the order they first appear. */
const kindsOf = (entries) => [...new Set(entries.map((entry) => entry.kind))];

const strings = (values) => values.map((value) => `'${value}'`).join(', ');

/** The TypeScript of the catalogue: the frozen table, the types derived from it and the lookups the decoder and the authority use. */
export function renderTypeScript(entries) {
  const table = entries.map((entry) => [
    `  '${entry.placement}': Object.freeze({`,
    `    placement: '${entry.placement}',`,
    `    kind: '${entry.kind}',`,
    `    actions: Object.freeze([${strings(entry.actions)}] as const),`,
    `    read: ${entry.read},`,
    `    scoped: ${entry.scoped},`,
    `    caps: Object.freeze({ surface: ${entry.caps.surface}, contributor: ${entry.caps.contributor}, edgeWindow: ${entry.caps.edgeWindow} } as const),`,
    `    load: '${entry.load}',`,
    `    orderable: ${entry.orderable},`,
    `    hideable: ${entry.hideable},`,
    '  } as const),',
  ].join('\n')).join('\n');
  const byKind = kindsOf(entries).map((kind) => `  ${kind}: Object.freeze([${strings(entries.filter((entry) => entry.kind === kind).map((entry) => entry.placement))}] as const),`).join('\n');
  return `// ${HEADER}

// Every place the host draws what a plugin offers, with the kind of protocol it takes, the action kinds its offers may carry (\`actions\`), whether they may ask for the owner's declared read (\`read\`), whether an outlet there has a scope key (\`scoped\`) and the limits that go with it.
// The runtime's builders and wire decoder, the packager (through the decoder) and the host's extension authority read it from here, and the Go checks read the same file as placements_gen.go: no other code keeps a list of placements, a table of caps or a test of what a placement takes.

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
`;
}

/** The Go of the catalogue, in gofmt's own layout: names are padded the way it pads them, and every composite literal sits on one line, which it leaves alone. */
export function renderGo(entries) {
  const kinds = kindsOf(entries);
  const loads = [...new Set(entries.map((entry) => entry.load))];
  const block = (names) => {
    const width = Math.max(...names.map(([name]) => name.length));
    return names.map(([name, value]) => `\t${name.padEnd(width)} = "${value}"`).join('\n');
  };
  const fields = (list) => {
    const width = Math.max(...list.map(([name]) => name.length));
    return list.map(([name, type]) => `\t${name.padEnd(width)} ${type}`).join('\n');
  };
  const goStrings = (values) => values.map((value) => `"${value}"`).join(', ');
  const rows = entries.map((entry) => `\t{Placement: "${entry.placement}", Kind: "${entry.kind}", Actions: []string{${goStrings(entry.actions)}}, Read: ${entry.read}, Scoped: ${entry.scoped}, Caps: Caps{Surface: ${entry.caps.surface}, Contributor: ${entry.caps.contributor}, EdgeWindow: ${entry.caps.edgeWindow}}, Load: "${entry.load}", Orderable: ${entry.orderable}, Hideable: ${entry.hideable}},`).join('\n');
  return `// Code generated by scripts/gen-placements.mjs from placements.v1.json; DO NOT EDIT.

// Package extplace is the Go side of the placement catalogue: every place the host draws what a plugin offers, with the kind of protocol it takes, the action kinds its offers may carry and the limits that go with it.
// The renderer reads the same file (packages/omniviewdev-runtime/src/ui/extensions/placements.v1.json) as placements.ts, so Go keeps no list of placements of its own.
// Change the JSON and run \`node scripts/gen-placements.mjs\`; a test fails when this file is stale.
package extplace

import "slices"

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

// Caps are the limits of one placement: the offers it shows in all, the offers one contributor can place there, and how many of a contributor's bindings at one point are considered.
type Caps struct {
${fields([['Surface', 'int'], ['Contributor', 'int'], ['EdgeWindow', 'int']])}
}

// Entry is one placement of the catalogue. Actions lists the kinds of action an offer there may carry, Read says whether an offer there may ask for the owner's declared read, and Scoped whether an outlet there has a scope key.
type Entry struct {
${fields([['Placement', 'string'], ['Kind', 'string'], ['Actions', '[]string'], ['Read', 'bool'], ['Scoped', 'bool'], ['Caps', 'Caps'], ['Load', 'string'], ['Orderable', 'bool'], ['Hideable', 'bool']])}
}

// Takes reports whether an offer at the placement may carry an action of this kind.
func (e Entry) Takes(action string) bool {
	return slices.Contains(e.Actions, action)
}

var catalogue = []Entry{
${rows}
}

// All returns every placement, in the order of the catalogue. Nothing the caller changes in it changes the catalogue.
func All() []Entry {
	entries := slices.Clone(catalogue)
	for i := range entries {
		entries[i].Actions = slices.Clone(entries[i].Actions)
	}
	return entries
}

// Lookup returns the entry of a placement id, and false for a name that is not a placement. Nothing the caller changes in it changes the catalogue.
func Lookup(placement string) (Entry, bool) {
	for _, entry := range catalogue {
		if entry.Placement == placement {
			entry.Actions = slices.Clone(entry.Actions)
			return entry, true
		}
	}
	return Entry{}, false
}
`;
}

/** What each output file must hold for the catalogue file as it is on disk. */
export function render() {
  const entries = readCatalogue(JSON.parse(readFileSync(SOURCE, 'utf8')));
  return { [OUTPUTS.typescript]: renderTypeScript(entries), [OUTPUTS.go]: renderGo(entries) };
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
