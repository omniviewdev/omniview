import { editor, Uri } from 'monaco-editor/esm/vs/editor/editor.api.js';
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
const subschemas = new Set(['additionalItems', 'additionalProperties', 'contains', 'contentSchema', 'else', 'if', 'items', 'not',
  'propertyNames', 'then', 'unevaluatedItems', 'unevaluatedProperties', 'allOf', 'anyOf', 'oneOf', 'prefixItems', 'schemaSequence']);
const schemaMaps = new Set(['$defs', 'definitions', 'dependencies', 'dependentSchemas', 'patternProperties', 'properties']);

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
        if ((key === '$ref' || key === '$dynamicRef' || key === '$recursiveRef') && (typeof value !== 'string' || !value.startsWith('#'))) {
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

export function createModels(updateSchemas: (language: ModelLanguage, schemas: SchemaAssociation[]) => void) {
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
      if (previous.length === schemas.length && schemas.every((schema, index) =>
        schema.uri === previous[index]?.uri && schema.schema === previous[index].schema)) {
        continue;
      }

      applied.set(language, schemas);
      updateSchemas(language, schemas);
    }

    dirty.clear();
    // Apply settings before the first real model can activate a language worker.
    for (const entry of pending) {
      editor.setModelLanguage(entry.model, entry.language === 'text' ? 'plaintext' : entry.language);
    }

    pending.clear();
  }

  function schedule() {
    if (!scheduled) {
      scheduled = true;
      queueMicrotask(flush);
    }
  }

  function acquire(scope: EditorScope, role: ModelRole, uri: string, language: ModelLanguage, value: string): ModelLease {
    let entries = workspaces.get(scope);
    if (!entries) {
      entries = new Map();
      workspaces.set(scope, entries);
    }

    const key = `${role}:${uri}`;
    let found = entries.get(key);
    if (!found) {
      const path = `${++id}.${language}`;
      const model = editor.createModel(value, 'plaintext', Uri.from({ scheme: 'inmemory', authority: 'ov-editor', path: `/${path}` }));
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
        const schema = nextLanguage === 'yaml' || nextLanguage === 'json' ? localSchema(nextSchema) : undefined;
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
        const { model } = entry;
        if (value === text()) {
          return;
        }

        entry.muted = true;
        try {
          if (!undoable) {
            model.setValue(value);
            return;
          }

          // Controlled updates are undoable. Echoes reuse the snapshot for the current version
          // and never change the model, caret, or undo stack.
          model.pushStackElement();
          model.pushEditOperations(null, [{ range: model.getFullModelRange(), text: value }], () => null);
          model.pushStackElement();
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
