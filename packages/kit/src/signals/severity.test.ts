// @vitest-environment node
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../scripts/cssRules.ts';
import { GLYPHS } from '../components/Icon/glyphs';
import { STATUS_GLYPHS } from '../components/Status/roles';
import { TOKEN_NAMES } from '../generated/tokenNames';
import { SEVERITY_PRESENTATION, SEVERITY_RANK, formatSeverity } from './severity';
import { SEVERITIES, type Severity } from './vocabulary';

const read = async (relative: string) => readFile(path.join(import.meta.dirname, relative), 'utf8');
const names = SEVERITIES as readonly Severity[];

describe('the severity vocabulary', () => {
  it('has one entry for each step of the scale, and none for anything else', () => {
    expect(Object.keys(SEVERITY_PRESENTATION)).toEqual([...SEVERITIES]);
  });

  it("ranks the steps as the scale does, quietest to loudest, from 1: the numbers a frame's severity column carries", () => {
    expect(names.map((severity) => SEVERITY_RANK[severity])).toEqual([1, 2, 3, 4, 5, 6]);
    expect(SEVERITIES).toEqual(['trace', 'debug', 'info', 'warning', 'error', 'fatal']);
  });

  it('gives every step a glyph of its own from the registry: no two steps draw the same one', () => {
    const glyphs = names.map((severity) => SEVERITY_PRESENTATION[severity].glyph);
    expect(new Set(glyphs).size).toBe(names.length);
    for (const glyph of glyphs) {
      expect(Object.hasOwn(GLYPHS, glyph), glyph).toBe(true);
    }
  });

  it('says every step in a word of its own, the same word on every surface', () => {
    expect(names.map(formatSeverity)).toEqual([
      'Trace',
      'Debug',
      'Info',
      'Warning',
      'Error',
      'Fatal',
    ]);
    expect(new Set(names.map(formatSeverity)).size).toBe(names.length);
  });

  it('has a color from warning up: a quiet step is drawn in the ink of text or of icons, in an outline glyph', () => {
    const quiet = ['trace', 'debug', 'info'] as const;
    expect(quiet.map((severity) => SEVERITY_PRESENTATION[severity].ink)).toEqual([
      'var(--ov-fg-faint)',
      'var(--ov-fg-muted)',
      'var(--ov-icon)',
    ]);
    for (const severity of quiet) {
      const { glyph, fill } = SEVERITY_PRESENTATION[severity];
      expect(fill ?? 'var(--ov-fill-quiet)', severity).toBe('var(--ov-fill-quiet)');
      for (const layer of GLYPHS[glyph].layers) {
        expect([layer.fill, layer.stroke], glyph).toEqual([undefined, 'ink']);
      }
    }
  });

  it("draws a warning and an error with the glyph of their state's role, and the other steps with glyphs of their own", () => {
    expect(SEVERITY_PRESENTATION.info.role).toBe('info');
    for (const [severity, role] of [
      ['warning', 'attention'],
      ['error', 'error'],
    ] as const) {
      expect(SEVERITY_PRESENTATION[severity].role, severity).toBe(role);
      expect(SEVERITY_PRESENTATION[severity].glyph, severity).toBe(STATUS_GLYPHS[role]);
    }

    // A fatal failure is an error where only the seven roles can be drawn, and the octagon where a glyph can; trace and debug are no state of a thing.
    expect(SEVERITY_PRESENTATION.fatal.role).toBe('error');
    expect(SEVERITY_PRESENTATION.fatal.glyph).not.toBe(STATUS_GLYPHS.error);
    expect(SEVERITY_PRESENTATION.trace.role).toBeUndefined();
    expect(SEVERITY_PRESENTATION.debug.role).toBeUndefined();
  });

  it('names tokens that exist: a misspelled colour would paint nothing', () => {
    const tokens = new Set<string>(TOKEN_NAMES);
    for (const severity of names) {
      const { ink, fill, onFill } = SEVERITY_PRESENTATION[severity];
      for (const reference of [ink, fill, onFill]) {
        if (reference !== undefined) {
          const token = /^var\((--ov-[a-z0-9-]+)\)$/.exec(reference)?.[1];
          expect(token !== undefined && tokens.has(token), `${severity}: ${reference}`).toBe(true);
        }
      }
    }
  });

  it('makes each step louder than the one before: trace has no container, debug and info the quiet one, warning and error a soft tint, and only fatal a solid fill with the colour of text over an accent', () => {
    expect(SEVERITY_PRESENTATION.trace.fill).toBeUndefined();
    for (const severity of ['debug', 'info', 'warning', 'error'] as const) {
      expect(SEVERITY_PRESENTATION[severity].fill, severity).toBeDefined();
      expect(SEVERITY_PRESENTATION[severity].onFill, severity).toBe(
        SEVERITY_PRESENTATION[severity].ink,
      );
    }

    expect(SEVERITY_PRESENTATION.fatal.fill).toBe('var(--ov-error-control)');
    expect(SEVERITY_PRESENTATION.fatal.onFill).toBe('var(--ov-fg-over-accent)');
    // No two steps paint the same ink on a plain surface, and no two tints are the same either.
    expect(new Set(names.map((severity) => SEVERITY_PRESENTATION[severity].ink)).size).toBe(
      names.length,
    );
    const tints = (['warning', 'error', 'fatal'] as const).map(
      (severity) => SEVERITY_PRESENTATION[severity].fill,
    );
    expect(new Set(tints).size).toBe(tints.length);
  });
});

// The stylesheets paint a step by its own data attribute and cannot read the table, so what they say is held to it here: a step that changed colour in one place and not the other would be drawn two ways.
describe('the stylesheets that draw a step', () => {
  it('paints a badge from the table: its fill and its ink on that fill', async () => {
    const css = await read('../components/Badge/Badge.module.css');
    const rules = cssRules(css);
    for (const severity of names) {
      const { fill, onFill } = SEVERITY_PRESENTATION[severity];
      const declarations = declarationsOf(css, `.root[data-ov-severity='${severity}']`);
      expect(declarations['--_fg'], `${severity} ink`).toBe(onFill);
      expect(declarations['--_bg'], `${severity} fill`).toBe(fill);
    }

    // The count is the plain text colour, and the colour of text over an accent on the solid fill.
    expect(declarationsOf(css, '.root > b').color).toBe('var(--ov-fg)');
    expect(declarationsOf(css, ".root[data-ov-severity='fatal'] > b").color).toBe(
      SEVERITY_PRESENTATION.fatal.onFill,
    );
    expect(
      rules.some(
        (rule) =>
          rule.selector.includes('data-ov-severity') &&
          rule.declarations.color !== undefined &&
          !rule.selector.endsWith('> b'),
      ),
    ).toBe(false);
  });

  it('paints the gallery of the examples from the table: the glyph and the swatch of each step in its ink', async () => {
    const css = await read('../components/Badge/Badge.examples.module.css');
    for (const severity of names) {
      expect(
        declarationsOf(css, `.glyph[data-ov-severity='${severity}']`)['--_ink'],
        severity,
      ).toBe(SEVERITY_PRESENTATION[severity].ink);
      expect(
        declarationsOf(css, `.swatch[data-ov-severity='${severity}']`)['--_ink'],
        severity,
      ).toBe(SEVERITY_PRESENTATION[severity].ink);
    }
  });

  it('paints the severity of an event from the table', async () => {
    const css = await read('../components/EventList/EventList.module.css');
    for (const severity of names) {
      expect(declarationsOf(css, `.severity[data-ov-severity='${severity}']`).color, severity).toBe(
        SEVERITY_PRESENTATION[severity].ink,
      );
    }
  });

  it('paints a log row from the table: the glyph of each step that is no status glyph in its ink, and the tint and edge of a fatal row in the error roles', async () => {
    const css = await read('../components/LogView/LogView.module.css');
    expect(declarationsOf(css, ".row[data-ov-level='trace'] .level > svg").color).toBe(
      SEVERITY_PRESENTATION.trace.ink,
    );
    expect(declarationsOf(css, ".row[data-ov-level='debug'] .level > svg").color).toBe(
      SEVERITY_PRESENTATION.debug.ink,
    );
    expect(declarationsOf(css, '.level > svg').color).toBe(SEVERITY_PRESENTATION.info.ink);
    expect(declarationsOf(css, ".row[data-ov-level='fatal'] .level > svg").color).toBe(
      SEVERITY_PRESENTATION.fatal.ink,
    );
    // The edge of a warning and of an error is the ink of its step: the two-tone glyph and the edge say one red.
    expect(declarationsOf(css, ".row[data-ov-level='fatal']")['box-shadow']).toContain(
      SEVERITY_PRESENTATION.fatal.ink,
    );
    expect(declarationsOf(css, ".row[data-ov-level='fatal']")['background-color']).toBe(
      'var(--ov-error-bg)',
    );
  });
});
