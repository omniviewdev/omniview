import { describe, expect, it } from 'vitest';
import { decodePinnedActionCatalog } from '../../action/catalogJSON';
import type { HostActionRequest } from '../../action/hostTypes';
import {
  assertHostActionRequestBudget,
  encodeActionRequestJSON,
  encodeRequestJSON,
} from './requestJSON';
import type { ActionRequest } from './domain';

/** The descriptor of a declaration, as the catalog of the host gives it. */
const descriptorOf = (declared: string) =>
  decodePinnedActionCatalog(`[{"digest":"d","descriptor":${declared}}]`)[0].descriptor;

describe('exact Wails request text', () => {
  it('preserves negative zero through ordinary outer JSON.stringify', () => {
    const request = {
      input: {
        kind: 'map',
        value: {
          zero: { kind: 'double', value: -0 },
          wide: { kind: 'uint64', value: '18446744073709551615' },
        },
      },
    };
    const args = JSON.parse(JSON.stringify(['plugin', encodeRequestJSON(request, ['plugin'])]));
    const decoded = JSON.parse(args[1]);
    expect(Object.is(decoded.input.value.zero.value, -0)).toBe(true);
    expect(decoded.input.value.wide.value).toBe('18446744073709551615');
  });
  it('admits realistic 8 MiB bodies without shrinking the SDK profile', () => {
    const request = { input: { kind: 'string', value: 'x'.repeat(8 << 20) } };
    expect(JSON.parse(encodeRequestJSON(request)).input.value.length).toBe(8 << 20);
  });
  it('bounds inner bytes, independently expanded outer bytes and structure', () => {
    expect(() => encodeRequestJSON('x'.repeat(32 << 20))).toThrow(RangeError);
    expect(() => encodeRequestJSON('\\'.repeat((16 << 20) - 4))).toThrow(RangeError);
    expect(() => encodeRequestJSON({ input: 1n })).toThrow(TypeError);
    expect(() => encodeRequestJSON({ input: NaN })).toThrow(TypeError);
    expect(() => encodeRequestJSON({ input: '\ud800' })).toThrow(TypeError);
    expect(() => encodeRequestJSON(new Array(1))).toThrow(TypeError);
  });
  it('preserves an advertised descriptor, type target and exact query scope without inventing instance identity', () => {
    const request: ActionRequest = {
      route: { connection: 'route/雪' },
      typeTarget: {
        provider: 'provider',
        authority: 'host-authority',
        type: 'helm:releases',
        scope: [{ dimension: 'namespace', match: 'oneOf', values: ['team/雪'] }],
      },
      action: 'install',
      expectedDescriptor: {
        id: 'install',
        label: 'Install',
        description: 'Install a release',
        icon: '',
        scope: 'type',
        effect: 'write',
        streaming: false,
        paramsSchema: {
          type: 'object',
          properties: { name: { type: 'string' } },
          required: ['name'],
        },
      },
      input: {
        kind: 'map',
        value: {
          name: { kind: 'string', value: 'release' },
          revision: { kind: 'uint64', value: '18446744073709551615' },
        },
      },
    };
    const decoded = JSON.parse(encodeActionRequestJSON(request));
    expect(decoded).toEqual(request);
    expect(decoded).not.toHaveProperty('reference');
  });

  it('admits the native digest envelope around a near-limit descriptor catalog', () => {
    const count = 2048;
    const item = (id: string, description: string) =>
      `{"id":"${id}","label":"Action","description":"${description}","icon":"","scope":"plugin","effect":"read","streaming":false}`;
    const legacyLimit = 32 << 20;
    const description = 'x'.repeat(legacyLimit / count - item('a0000', '').length - 2);
    const digest = 'a'.repeat(64);
    const encoded = `[${Array.from(
      { length: count },
      (_, index) =>
        `{"descriptor":${item(`a${index.toString(16).padStart(4, '0')}`, description)},"digest":"${digest}"}`,
    ).join(',')}]`;

    expect(encoded.length).toBeGreaterThan(legacyLimit);
    const catalog = decodePinnedActionCatalog(encoded);
    expect(catalog).toHaveLength(count);
    expect(catalog.at(-1)?.digest).toBe(digest);
    expect(catalog.at(-1)?.descriptor.description.length).toBe(description.length);
    expect(() => decodePinnedActionCatalog(' '.repeat((37 << 20) + 1))).toThrow(
      'Action catalog JSON byte limit',
    );
  });

  it('round trips nested catalog bounds without changing the reviewed descriptor or user data', () => {
    const catalog = String.raw`{
      "id":"resize","label":"Resize","description":"Example: \"minimum\": 1","icon":"",
      "scope":"instance","effect":"write","streaming":false,
      "paramsSchema":{"type":"object","properties":{
        "maximum":{"type":"array","items":{"type":"integer","minimum":9007199254740993,"maximum":18446744073709551615}},
        "reason":{"type":"string","minLength":0}
      }}
    }`;
    const request: ActionRequest = {
      route: { connection: 'route' },
      reference: {
        address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' },
      },
      action: 'resize',
      expectedDescriptor: descriptorOf(catalog),
      input: { kind: 'map', value: { minimum: { kind: 'string', value: '9007199254740993' } } },
    };
    expect(request.expectedDescriptor?.description).toBe('Example: "minimum": 1');
    expect(request.expectedDescriptor?.paramsSchema?.properties?.maximum).toEqual({
      type: 'array',
      items: { type: 'integer', minimum: '9007199254740993', maximum: '18446744073709551615' },
    });
    const encoded = encodeActionRequestJSON(request);
    expect(encoded).toContain('"minimum":9007199254740993,"maximum":18446744073709551615');
    expect(encoded).toContain('"minLength":0');
    expect(JSON.parse(encoded).input).toEqual(request.input);
  });

  it.each([
    ['plugin', ''],
    ['connection', 'route/雪'],
  ] as const)(
    'preserves an exact %s descriptor without inventing identity',
    (scope, connection) => {
      const expectedDescriptor = descriptorOf(`{
      "id":"rotate","label":"Rotate","description":"","icon":"",
      "scope":"${scope}","effect":"write","streaming":false,
      "paramsSchema":{"type":"object","properties":{"count":{"type":"integer","maximum":18446744073709551615}}}
    }`);
      const request: HostActionRequest = {
        route: { connection },
        action: 'rotate',
        input: { kind: 'null' },
        expectedDescriptor,
      };

      const encoded = encodeActionRequestJSON(request);
      const decoded = JSON.parse(encoded);

      expect(encoded).toContain('"maximum":18446744073709551615');
      if (connection === '') {
        expect(decoded).not.toHaveProperty('route');
      } else {
        expect(decoded.route).toEqual({ connection });
      }
      expect(decoded.expectedDescriptor.scope).toBe(scope);
      expect(decoded).not.toHaveProperty('reference');
      expect(decoded).not.toHaveProperty('typeTarget');
    },
  );

  it('checks the actual nested action descriptor and routing budgets before submitting a batch', () => {
    const request: ActionRequest = {
      route: { connection: 'route' },
      reference: {
        address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'host' },
      },
      action: 'resize',
      expectedDescriptor: {
        id: 'resize',
        label: 'Resize',
        description: '',
        icon: '',
        effect: 'write',
        scope: 'instance',
        streaming: false,
        paramsSchema: { type: 'object', properties: { size: { type: 'integer', maximum: '018' } } },
      },
      input: { kind: 'null' },
    };
    const batch = { lane: 'bulk', request: { requests: [request] } } as const;

    expect(() => assertHostActionRequestBudget('plugin', batch)).toThrow(
      'Invalid action schema number',
    );
    expect(() => assertHostActionRequestBudget('p'.repeat(64 << 10), batch)).toThrow(
      'Request routing byte limit',
    );
  });

  it.each(['01', '1e4097', '1\n', '1,"effect":"read"'])(
    'rejects malformed or unbounded descriptor number %j before encoding a request',
    (minimum) => {
      const request: ActionRequest = {
        route: { connection: 'route' },
        reference: {
          address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' },
        },
        action: 'resize',
        expectedDescriptor: {
          id: 'resize',
          label: 'Resize',
          description: '',
          icon: '',
          scope: 'instance',
          effect: 'write',
          streaming: false,
          paramsSchema: { type: 'object', properties: { size: { type: 'integer', minimum } } },
        },
        input: { kind: 'null' },
      };
      expect(() => encodeActionRequestJSON(request)).toThrow('Invalid action schema number');
    },
  );
});

it('keeps a default as the bytes the host sent, so a run is pinned to the declaration as it is', () => {
  // A number read as a JavaScript number would come back as 1 or 1000, and the host would refuse the pin as another declaration.
  const sent =
    '{"id":"tune","label":"Tune","description":"","icon":"","scope":"instance","streaming":false,"effect":"write","formState":"read",' +
    '"paramsSchema":{"type":"object","properties":{"ratio":{"type":"number","title":"Ratio","default":1.0},"limit":{"type":"integer","default":1e3},' +
    '"mode":{"type":"string","default":"1.0"},"dry":{"type":"boolean","default":false},"default":{"type":"string"}}}}';
  const descriptor = descriptorOf(sent);
  expect(descriptor.paramsSchema?.properties?.ratio?.default).toBe('1.0');
  expect(descriptor.paramsSchema?.properties?.mode?.default).toBe('"1.0"');
  const encoded = encodeActionRequestJSON({
    route: { connection: 'c' },
    action: 'tune',
    input: { kind: 'null' },
    expectedDescriptor: descriptor,
  });
  for (const piece of [
    '"default":1.0',
    '"default":1e3',
    '"default":"1.0"',
    '"default":false',
    '"default":{"type":"string"}',
  ]) {
    expect(encoded).toContain(piece);
  }
});
