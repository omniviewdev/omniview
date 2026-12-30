import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'control.module.css'), 'utf8');
const face = (selector: string) => declarationsOf(css, selector);

// The face that TextInput, SecretInput, Select and the number field share: the mock's `input` (base.css 1015 to 1044), one stylesheet, so that
// one state is painted one way wherever it appears.
describe('the stylesheet of a field face', () => {
  it('paints invalid with the error role and a warning with the warning role, in the border at rest and in the ring when focused', () => {
    for (const [state, role] of [
      [".face[aria-invalid='true']", 'var(--ov-error-control)'],
      [".face[data-ov-validation='warning']", 'var(--ov-warning-control)'],
    ] as const) {
      expect(face(state)['--_border']).toBe(role);
      expect(face(`${state}:focus-visible`)['outline-color']).toBe(role);
    }
  });

  it('has a fill to type in, and none when it can only be read', () => {
    expect(face('.face')['--_bg']).toBe('var(--ov-fill-quiet)');
    expect(face(".face[readonly]:not([aria-disabled='true'])")['--_bg']).toBe('transparent');
  });
});
