import { existsSync, readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { frontendSpanSchema, sanitizeFrontendAttributes } from './frontendSpanSchema';

type AttrDef = { type?: string; enum?: string[] };
type HostSchema = {
  properties: { name: { enum: string[] } };
  oneOf: {
    properties: {
      name: { const: string };
      attributes: { properties: Record<string, { $ref: string }> };
    };
  }[];
  $defs: Record<string, AttrDef>;
};

// The host validates what the page sends against telemetry/registry.yaml; the schema generated
// from it (telemetry-codegen) lists the spans the page may send and their attributes.
function hostSchema(): HostSchema {
  const rel = 'telemetry/gen/schema/frontend-span.schema.json';
  const rootPath = resolve(process.cwd(), rel);
  const schemaPath = existsSync(rootPath) ? rootPath : resolve(process.cwd(), '../..', rel);
  return JSON.parse(readFileSync(schemaPath, 'utf8')) as HostSchema;
}

const ruleType: Record<string, string> = {
  enum: 'string',
  id: 'string',
  resource_type: 'string',
  bool: 'boolean',
  int: 'integer',
};

// Spans the host takes from the page that ui-next's own telemetry records (ui-next/telemetry: its binding tracer and interaction latency), never through the runtime.
const PAGE_ONLY: readonly string[] = ['binding.call', 'ui.interaction'];

describe('frontend span schema', () => {
  it('declares only what the host registry accepts from the frontend', () => {
    const host = hostSchema();
    expect(host.properties.name.enum).toEqual(expect.arrayContaining([...PAGE_ONLY]));
    expect(host.properties.name.enum.filter((name) => !PAGE_ONLY.includes(name)).sort()).toEqual(
      Object.keys(frontendSpanSchema).sort(),
    );
    for (const variant of host.oneOf.filter((v) => !PAGE_ONLY.includes(v.properties.name.const))) {
      const name = variant.properties.name.const as keyof typeof frontendSpanSchema;
      const rules: Record<string, { kind: string; values?: readonly string[] }> =
        frontendSpanSchema[name];
      const hostKeys = variant.properties.attributes.properties;
      expect(Object.keys(rules).sort(), name).toEqual(Object.keys(hostKeys).sort());
      for (const [key, rule] of Object.entries(rules)) {
        const def = host.$defs[key];
        expect(def.type, `${name}.${key}`).toBe(ruleType[rule.kind]);
        if (def.enum && rule.values) {
          for (const value of rule.values) expect(def.enum, `${name}.${key}`).toContain(value);
        }
      }
    }
  });
  it('removes unknown and invalid attributes', () => {
    expect(
      sanitizeFrontendAttributes('frontend.resource.call', {
        operation: 'get',
        plugin_id: 'Bad/ID',
        secret: 'token',
      }),
    ).toEqual({ operation: 'get' });
  });
});
