import { describe, expect, it } from 'vitest';

import { productionPorts } from './api';

const refusal = (code: string) =>
  new Error(
    JSON.stringify({
      type: 'omniview:connection/failed',
      title: 'Source unavailable',
      status: 503,
      detail: 'The source is unavailable.',
      code,
    }),
  );

describe('why a call of the host failed', () => {
  it('is the reason of the plugin in the words of the window, and else the sentence of the host', () => {
    const said = (code: string) => productionPorts.explain(refusal(code)).text;

    expect(said('TARGET_SCALED_TO_ZERO')).toBe('It is scaled to 0.');
    expect(said('TARGET_STARTING')).toBe('It is starting.');
    expect(['UNAVAILABLE', 'LATER', 'constructor', ''].map(said)).toEqual(
      Array.from({ length: 4 }, () => 'The source is unavailable.'),
    );
  });
});
