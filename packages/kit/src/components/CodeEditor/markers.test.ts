// @vitest-environment node
import { describe, expect, it, vi } from 'vitest';
import { dataOf, diagnosticsOf, drawMarkers } from './markers';

const vendor = vi.hoisted(() => ({ setModelMarkers: vi.fn() }));
vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  editor: { setModelMarkers: vendor.setModelMarkers },
  MarkerSeverity: { Hint: 1, Info: 2, Warning: 4, Error: 8 },
}));

describe('the markers of a caller', () => {
  it('give the editor one marker for each, with the severity the editor knows, and an end where the caller gave none: the unit the marker starts at', () => {
    expect(
      dataOf([
        { startLineNumber: 2, startColumn: 5, severity: 'error', message: 'Unexpected character.' },
        {
          startLineNumber: 1,
          startColumn: 1,
          endLineNumber: 3,
          endColumn: 9,
          severity: 'warning',
          message: 'Too long.',
        },
        { startLineNumber: 4, startColumn: 2, endColumn: 4, severity: 'info', message: 'Note.' },
      ]),
    ).toEqual([
      {
        severity: 8,
        message: 'Unexpected character.',
        startLineNumber: 2,
        startColumn: 5,
        endLineNumber: 2,
        endColumn: 6,
      },
      {
        severity: 4,
        message: 'Too long.',
        startLineNumber: 1,
        startColumn: 1,
        endLineNumber: 3,
        endColumn: 9,
      },
      {
        severity: 2,
        message: 'Note.',
        startLineNumber: 4,
        startColumn: 2,
        endLineNumber: 4,
        endColumn: 4,
      },
    ]);
  });

  it('are drawn in a model under one owner of their own, in place of the ones drawn before, and none draws none', () => {
    const model: Parameters<typeof drawMarkers>[0] = Object.create(null);
    drawMarkers(model, [{ startLineNumber: 1, startColumn: 1, severity: 'error', message: 'No.' }]);
    drawMarkers(model, undefined);

    expect(vendor.setModelMarkers).toHaveBeenNthCalledWith(1, model, 'ov-caller-markers', [
      expect.objectContaining({ message: 'No.' }),
    ]);
    expect(vendor.setModelMarkers).toHaveBeenNthCalledWith(2, model, 'ov-caller-markers', []);
  });

  it('turn the diagnostics on by default for a schema or markers, and leave what the caller says about them as it is', () => {
    expect(diagnosticsOf({})).toBe(false);
    expect(diagnosticsOf({ schema: {} })).toBe(true);
    expect(diagnosticsOf({ markers: [] })).toBe(true);
    expect(diagnosticsOf({ markers: [], diagnostics: false })).toBe(false);
    expect(diagnosticsOf({ diagnostics: true })).toBe(true);
  });
});
