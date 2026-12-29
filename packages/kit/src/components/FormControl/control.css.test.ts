import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'control.module.css'), 'utf8');
const face = (selector: string) => declarationsOf(css, selector);

// The face that TextInput, SecretInput, Select and the number field share: the mock's `input` (base.css 1015 to 1044), one stylesheet, so that
// one state is painted one way wherever it appears.
describe('the stylesheet of a field face', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^(?:\/\*[\s\S]*?\*\/\s*)?@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it('paints a 2 px focus outline next to its inner border with separate roles', () => {
    const focus = face('.face:focus-visible');
    expect(focus.outline).toBe('2px solid var(--_ring)');
    expect(focus['outline-offset']).toBe('0');
    expect(focus['--_border']).toBe('var(--ov-focus-ring-inner)');
    expect(face('.face')['--_ring']).toBe('var(--ov-focus-ring)');
  });

  it('paints invalid with the error roles and a warning with the warning roles, in the border at rest and in the ring when focused', () => {
    expect(face(".face[aria-invalid='true']")['--_border']).toBe(
      'var(--ov-error-control-inactive)',
    );
    expect(face(".face[aria-invalid='true']:focus-visible")['--_ring']).toBe(
      'var(--ov-error-control)',
    );
    expect(face(".face[aria-invalid='true']:focus-visible")['--_border']).toBe(
      'var(--ov-bg-island)',
    );
    expect(face(".face[data-ov-validation='warning']")['--_border']).toBe(
      'var(--ov-warning-control-inactive)',
    );
    expect(face(".face[data-ov-validation='warning']:focus-visible")['--_ring']).toBe(
      'var(--ov-warning-control)',
    );
    expect(face(".face[data-ov-validation='warning']:focus-visible")['--_border']).toBe(
      'var(--ov-bg-island)',
    );
  });
});
