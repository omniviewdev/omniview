// @vitest-environment node
import { describe, expect, it, vi } from 'vitest';
import { createModels } from './models';

const vendor = vi.hoisted(() => {
  const open = new Set<unknown>();
  const model = vi.fn((initial: string, language: string, uri: { toString(): string }) => {
    let value = initial;
    let version = 1;
    const text = {
      uri,
      language,
      getValue: vi.fn(() => value),
      getVersionId: () => version,
      setValue(next: string) {
        value = next;
        version++;
      },
      dispose() {
        open.delete(text);
      },
    };
    open.add(text);
    return text;
  });
  return { model, open };
});
vi.mock('monaco-editor/esm/vs/editor/standalone/browser/standaloneServices.js', () => ({
  StandaloneServices: { get: () => ({ removeElements: () => undefined }) },
}));
vi.mock('monaco-editor/esm/vs/platform/undoRedo/common/undoRedo.js', () => ({
  // oxlint-disable-next-line conventions/naming-convention -- the engine's name of its service
  IUndoRedoService: {},
}));
vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  editor: {
    createModel: vendor.model,
    setModelLanguage: (model: { language: string }, language: string) => {
      model.language = language;
    },
  },
  Uri: {
    from: ({ scheme, authority, path }: { scheme: string; authority: string; path: string }) => ({
      scheme,
      toString: () => `${scheme}://${authority}${path}`,
    }),
  },
}));

const definitions = {
  first: { type: 'object', properties: { $ref: { type: 'string' }, retries: { type: 'integer' } } },
  second: { type: 'object', properties: { enabled: { type: 'boolean' } } },
};
const first = { definitions, $ref: '#/definitions/first' };
const second = { definitions, $ref: '#/definitions/second' };

describe('editor leases', () => {
  it('isolates equal filenames across workspaces and removes only the released schema root', async () => {
    const update = vi.fn();
    const models = createModels(update);
    const one = models.acquire({}, 'source', '*.yaml', 'yaml', 'retries: wrong');
    const two = models.acquire({}, 'source', '*.yaml', 'yaml', 'enabled: wrong');
    expect(one.configure('yaml', first)).toBe(true);
    expect(two.configure('yaml', second)).toBe(true);
    expect(one.text()).toBe('retries: wrong');
    expect(two.text()).toBe('enabled: wrong');
    expect(one.model.uri.toString()).not.toBe(two.model.uri.toString());
    await Promise.resolve();
    const a = expect.objectContaining({ fileMatch: [one.model.uri.toString()], schema: first });
    const b = expect.objectContaining({ fileMatch: [two.model.uri.toString()], schema: second });
    expect(update.mock.calls).toEqual([['yaml', [a, b]]]);
    const transient = models.acquire({}, 'source', 'hidden.yaml', 'yaml', '');
    transient.configure('yaml', first);
    transient.release();
    await Promise.resolve();
    expect(update).toHaveBeenCalledTimes(1);
    one.release();
    await Promise.resolve();
    expect(update).toHaveBeenLastCalledWith('yaml', [b]);
    expect(vendor.open.has(two.model)).toBe(true);
    two.release();
    await Promise.resolve();
    expect(update).toHaveBeenLastCalledWith('yaml', []);
    expect(vendor.open.size).toBe(0);
  });

  it('retains the source model only while an owner remains and does not reread a controlled echo', () => {
    const models = createModels(vi.fn());
    const scope = {};
    const source = models.acquire(scope, 'source', 'file:///name.yaml', 'yaml', 'retries: 1');
    const review = models.acquire(scope, 'source', 'file:///name.yaml', 'yaml', 'retries: 1');
    const model = source.model;
    expect(review.model).toBe(model);
    model.setValue('retries: 3');
    const reads = vi.mocked(model.getValue).mock.calls.length;
    const value = review.text();
    source.sync(value, true);
    expect(value).toBe('retries: 3');
    expect(model.getValue).toHaveBeenCalledTimes(reads + 1);
    source.release();
    expect(vendor.open.has(model)).toBe(true);
    review.release();
    const reopened = models.acquire(scope, 'source', 'file:///name.yaml', 'yaml', 'retries: 1');
    expect(reopened.model.uri.toString()).not.toBe(model.uri.toString());
    expect(reopened.model.uri.scheme).toBe('inmemory');
    expect(reopened.text()).toBe('retries: 1');
    reopened.release();
    expect(vendor.open.size).toBe(0);
  });

  it('does not register a network ref from a subschema and does not treat example data as a schema', async () => {
    const update = vi.fn();
    const model = createModels(update).acquire({}, 'source', 'document.json', 'json', '{}');
    expect(model.configure('json', { allOf: [{ $ref: 'https://example.invalid/schema' }] })).toBe(
      false,
    );
    await Promise.resolve();
    expect(update).not.toHaveBeenCalled();
    const local = { type: 'object', example: { $ref: 'https://example.invalid/schema' } };
    expect(model.configure('json', local)).toBe(true);
    await Promise.resolve();
    expect(update).toHaveBeenCalledWith('json', [expect.objectContaining({ schema: local })]);
    model.release();
  });
  it('holds plain text as plain text, and applies no schema to it: one that is given is said to be unusable, and nothing is registered', async () => {
    const update = vi.fn();
    const text = createModels(update).acquire(
      {},
      'source',
      'statement',
      'text',
      'MATCH (n) RETURN n',
    );
    await Promise.resolve();

    expect(text.model).toMatchObject({ language: 'plaintext' });
    expect(text.configure('text', { type: 'object' })).toBe(false);
    expect(text.configure('text')).toBe(true);
    await Promise.resolve();
    expect(update).not.toHaveBeenCalled();
    text.release();
  });
});
