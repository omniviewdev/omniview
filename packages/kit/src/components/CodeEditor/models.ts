import { editor, Uri } from 'monaco-editor/esm/vs/editor/editor.api.js';
import { StandaloneServices } from 'monaco-editor/esm/vs/editor/standalone/browser/standaloneServices.js';
import { IUndoRedoService as UndoRedoService } from 'monaco-editor/esm/vs/platform/undoRedo/common/undoRedo.js';
import type { EditorLanguage, EditorSchema, EditorScope } from './editorState';

/** The language of a model: one of the kit's (`yaml`, `json`, `text`), or the name of one a caller defined, which the editor has registered with the engine before it asks for the model. Only `yaml` and `json` have schemas. */
export type ModelLanguage = EditorLanguage | (string & Record<never, never>);

type SchemaAssociation = { uri: string; fileMatch: string[]; schema: EditorSchema };
type Owner = { schema: EditorSchema | undefined };
type ModelEntry = {
  readonly model: editor.ITextModel;
  readonly owners: Set<Owner>;
  readonly schemaURI: string;
  language: ModelLanguage;
  muted: boolean;
  version: number;
  snapshot: string;
};

// Monaco sees only private, non-file URIs. Caller strings cannot affect schema matching or
// make Monaco retain a closed draft's undo history by filename.
type ModelRole = 'source' | 'original' | 'modified';

export type ModelLease = {
  readonly model: editor.ITextModel;
  readonly muted: boolean;
  readonly text: () => string;
  readonly configure: (language: ModelLanguage, schema?: EditorSchema) => boolean;
  readonly sync: (value: string, undoable: boolean) => void;
  readonly release: () => void;
};

const admitted = new WeakMap<EditorSchema, boolean>();
const subschemas = new Set([
  'additionalItems',
  'additionalProperties',
  'contains',
  'contentSchema',
  'else',
  'if',
  'items',
  'not',
  'propertyNames',
  'then',
  'unevaluatedItems',
  'unevaluatedProperties',
  'allOf',
  'anyOf',
  'oneOf',
  'prefixItems',
  'schemaSequence',
]);
const schemaMaps = new Set([
  '$defs',
  'definitions',
  'dependencies',
  'dependentSchemas',
  'patternProperties',
  'properties',
]);

function localSchema(schema: EditorSchema | undefined): EditorSchema | undefined {
  if (!schema) {
    return undefined;
  }

  let valid = admitted.get(schema);
  if (valid === undefined) {
    valid = true;
    const stack: unknown[] = [schema];
    const seen = new Set<unknown>();
    while (valid && stack.length) {
      const node = stack.pop();
      if (node === null || typeof node !== 'object' || seen.has(node)) {
        continue;
      }

      seen.add(node);
      if (Array.isArray(node)) {
        for (const child of node) {
          stack.push(child);
        }

        continue;
      }

      for (const [key, value] of Object.entries(node)) {
        if (
          (key === '$ref' || key === '$dynamicRef' || key === '$recursiveRef') &&
          (typeof value !== 'string' || !value.startsWith('#'))
        ) {
          valid = false;
          break;
        }

        if (value !== null && typeof value === 'object') {
          if (subschemas.has(key)) {
            stack.push(value);
          }

          if (schemaMaps.has(key)) {
            for (const child of Object.values(value)) {
              stack.push(child);
            }
          }
        }
      }
    }

    admitted.set(schema, valid);
  }

  return valid ? schema : undefined;
}

/** The lines that occur once in both ranges, as `[index in old, index in next]`: the longest run of them that is in the same order in both. */
function anchorsOf(
  old: readonly string[],
  next: readonly string[],
  head: number,
  oldEnd: number,
  nextEnd: number,
) {
  const seen = new Map<string, [number, number]>();
  for (let x = head; x < oldEnd; x++) {
    const line = old[x]!;
    const found = seen.get(line);
    if (found) {
      found[0] = -1;
    } else {
      seen.set(line, [x, -2]);
    }
  }

  for (let y = head; y < nextEnd; y++) {
    const found = seen.get(next[y]!);
    if (found) {
      found[1] = found[1] === -2 ? y : -1;
    }
  }

  type Anchor = { readonly at: [number, number]; readonly before: Anchor | undefined };
  const tails: Anchor[] = [];
  // The map is in the order of `old`, so the longest increasing run of `next` indexes is the answer. Lines mostly stay in order: the end is tried first.
  for (const at of seen.values()) {
    const [x, y] = at;
    if (x < 0 || y < 0) {
      continue;
    }

    let low = 0;
    let high = tails.length;
    if (high && tails[high - 1]!.at[1] < y) {
      low = high;
    }

    while (low < high) {
      const middle = (low + high) >>> 1;
      if (tails[middle]!.at[1] < y) {
        low = middle + 1;
      } else {
        high = middle;
      }
    }

    tails[low] = { at, before: tails[low - 1] };
  }

  const anchors = [];
  for (let anchor = tails.at(-1); anchor; anchor = anchor.before) {
    anchors.push(anchor.at);
  }

  return anchors.reverse();
}

/**
 * The edits that turn the lines `old` into the lines `next`, each a whole number of lines, so that none splits a surrogate pair and what the editor tracks between them
 * (caret, selection, fold, decoration) is not touched. Where as many lines replace as many, each is written by itself and keeps what is on it.
 */
function lineEdits(old: readonly string[], next: readonly string[]) {
  const edits: editor.IIdentifiedSingleEditOperation[] = [];
  const count = old.length;
  const span = (
    startLineNumber: number,
    startColumn: number,
    endLineNumber: number,
    endColumn: number,
  ) => ({ startLineNumber, startColumn, endLineNumber, endColumn });

  function between(a: number, aEnd: number, b: number, bEnd: number) {
    while (a < aEnd && b < bEnd && old[a] === next[b]) {
      a++;
      b++;
    }

    while (a < aEnd && b < bEnd && old[aEnd - 1] === next[bEnd - 1]) {
      aEnd--;
      bEnd--;
    }

    if (aEnd - a === bEnd - b) {
      for (; a < aEnd; a++, b++) {
        if (old[a] !== next[b]) {
          edits.push({ range: span(a + 1, 1, a + 1, old[a]!.length + 1), text: next[b]! });
        }
      }

      return;
    }

    const text = next.slice(b, bEnd).join('\n');
    if (aEnd < count) {
      // An insertion moves what starts its line down with the line.
      edits.push({
        range: span(a + 1, 1, aEnd + 1, 1),
        text: b < bEnd ? `${text}\n` : '',
        forceMoveMarkers: a === aEnd,
      });
    } else if (a === 0) {
      edits.push({ range: span(1, 1, count, old[count - 1]!.length + 1), text });
    } else {
      edits.push({
        range: span(a, old[a - 1]!.length + 1, count, old[count - 1]!.length + 1),
        text: b < bEnd ? `\n${text}` : '',
      });
    }
  }

  let head = 0;
  while (head < count && head < next.length && old[head] === next[head]) {
    head++;
  }

  let oldEnd = count;
  let nextEnd = next.length;
  while (oldEnd > head && nextEnd > head && old[oldEnd - 1] === next[nextEnd - 1]) {
    oldEnd--;
    nextEnd--;
  }

  let a = head;
  let b = head;
  for (const [x, y] of anchorsOf(old, next, head, oldEnd, nextEnd)) {
    between(a, x, b, y);
    a = x + 1;
    b = y + 1;
  }

  between(a, oldEnd, b, nextEnd);
  return edits;
}

/** Makes the model hold `value` by writing only the lines that differ: as a step of its own in the history, or as where the history begins. */
function write(model: editor.ITextModel, value: string, undoable: boolean) {
  // As the editor reads a new text: no byte order mark, and the line break that most lines end with.
  const lines = (value.startsWith('\uFEFF') ? value.slice(1) : value).split(/\r\n|\r|\n/);
  const crlf = lines.length > 1 && (value.match(/\r/g)?.length ?? 0) > (lines.length - 1) / 2;
  const eol =
    lines.length > 1 && crlf !== (model.getEOL() === '\r\n')
      ? editor.EndOfLineSequence[crlf ? 'CRLF' : 'LF']
      : undefined;
  const edits = lineEdits(model.getLinesContent(), lines);
  if (!undoable) {
    // A step of the history counts on the text it was made of, so what was there goes with it.
    StandaloneServices.get(UndoRedoService).removeElements(model.uri);
    if (eol !== undefined) {
      model.setEOL(eol);
    }

    model.applyEdits(edits);
    return;
  }

  // The editor would add to these edits its removal of the indentation it made for the person at the caret.
  const { trimAutoWhitespace } = model.getOptions();
  model.updateOptions({ trimAutoWhitespace: false });
  model.pushStackElement();
  if (eol !== undefined) {
    model.pushEOL(eol);
  }

  model.pushEditOperations(null, edits, () => null);
  model.pushStackElement();
  model.updateOptions({ trimAutoWhitespace });
}

export function createModels(
  updateSchemas: (language: ModelLanguage, schemas: SchemaAssociation[]) => void,
) {
  const workspaces = new Map<EditorScope, Map<string, ModelEntry>>();
  const dirty = new Set<ModelLanguage>();
  const pending = new Set<ModelEntry>();
  const applied = new Map<ModelLanguage, SchemaAssociation[]>();
  let id = 0;
  let scheduled = false;

  function schemaOf(entry: ModelEntry) {
    for (const owner of entry.owners) {
      if (owner.schema !== undefined) {
        return owner.schema;
      }
    }

    return undefined;
  }

  function flush() {
    scheduled = false;
    for (const language of dirty) {
      const schemas = [];
      for (const entries of workspaces.values()) {
        for (const entry of entries.values()) {
          const schema = entry.language === language ? schemaOf(entry) : undefined;
          if (schema !== undefined) {
            schemas.push({ uri: entry.schemaURI, fileMatch: [entry.model.uri.toString()], schema });
          }
        }
      }

      const previous = applied.get(language) ?? [];
      if (
        previous.length === schemas.length &&
        schemas.every(
          (schema, index) =>
            schema.uri === previous[index]?.uri && schema.schema === previous[index].schema,
        )
      ) {
        continue;
      }

      applied.set(language, schemas);
      updateSchemas(language, schemas);
    }

    dirty.clear();
    // Apply settings before the first real model can activate a language worker.
    for (const entry of pending) {
      editor.setModelLanguage(
        entry.model,
        entry.language === 'text' ? 'plaintext' : entry.language,
      );
    }

    pending.clear();
  }

  function schedule() {
    if (!scheduled) {
      scheduled = true;
      queueMicrotask(flush);
    }
  }

  function acquire(
    scope: EditorScope,
    role: ModelRole,
    uri: string,
    language: ModelLanguage,
    value: string,
  ): ModelLease {
    let entries = workspaces.get(scope);
    if (!entries) {
      entries = new Map();
      workspaces.set(scope, entries);
    }

    const key = `${role}:${uri}`;
    let found = entries.get(key);
    if (!found) {
      const path = `${++id}.${language}`;
      const model = editor.createModel(
        value,
        'plaintext',
        Uri.from({ scheme: 'inmemory', authority: 'ov-editor', path: `/${path}` }),
      );
      found = {
        model,
        owners: new Set(),
        schemaURI: `inmemory://ov-schema/${id}-${crypto.getRandomValues(new Uint32Array(2)).join('-')}.json`,
        language,
        muted: false,
        version: -1,
        snapshot: '',
      };
      entries.set(key, found);
      pending.add(found);
      schedule();
    }

    const entry = found;
    const owner: Owner = { schema: undefined };
    entry.owners.add(owner);
    const text = () => {
      const version = entry.model.getVersionId();
      if (entry.version !== version) {
        entry.snapshot = entry.model.getValue();
        entry.version = version;
      }

      return entry.snapshot;
    };

    return {
      model: entry.model,
      get muted() {
        return entry.muted;
      },
      text,
      configure(nextLanguage: ModelLanguage, nextSchema?: EditorSchema) {
        const oldSchema = schemaOf(entry);
        const oldLanguage = entry.language;
        // Plain text and a language a caller defined have no schema to check the text against: one that is given is not applied, and the part says so, as it does for a schema it cannot use.
        const schema =
          nextLanguage === 'yaml' || nextLanguage === 'json' ? localSchema(nextSchema) : undefined;
        owner.schema = schema;
        const newSchema = schemaOf(entry);
        if (oldLanguage !== nextLanguage) {
          entry.language = nextLanguage;
          pending.add(entry);
        }

        if (oldLanguage !== nextLanguage || oldSchema !== newSchema) {
          if (oldSchema !== undefined) {
            dirty.add(oldLanguage);
          }

          if (newSchema !== undefined) {
            dirty.add(nextLanguage);
          }

          schedule();
        }

        return nextSchema === undefined || schema !== undefined;
      },
      sync(value: string, undoable: boolean) {
        if (value === text()) {
          return;
        }

        // Echoes reuse the snapshot for the current version and never change the model, caret, or undo stack.
        entry.muted = true;
        try {
          write(entry.model, value, undoable);
        } finally {
          entry.muted = false;
        }
      },
      release() {
        const oldSchema = schemaOf(entry);
        entry.owners.delete(owner);
        if (!entry.owners.size) {
          entries.delete(key);
          if (!entries.size) {
            workspaces.delete(scope);
          }

          pending.delete(entry);
          entry.model.dispose();
        }

        if (oldSchema !== schemaOf(entry)) {
          dirty.add(entry.language);
          schedule();
        }
      },
    };
  }

  return { acquire };
}
