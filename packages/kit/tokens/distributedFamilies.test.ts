import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { compileThemeVariant } from '../src/theme/compiler';

const examples = [
  ['theme-pack', 'arctic', 'night', 'accent', '#486884'],
  ['fjord-theme', 'fjord', 'night', 'focus-ring', '#81A1C1'],
  ['fjord-theme', 'fjord', 'dusk', 'ansi-red', '#B48EAD'],
  ['status-pack', 'signal', 'night', 'graph-edge', '#8EACC8'],
] as const;

describe('distributed author examples', () => {
  it.each(examples)(
    '%s/%s/%s passes plugin admission',
    (directory, owner, variant, role, paint) => {
      const path = join(
        import.meta.dirname,
        '../../../ui-next/plugins/fixture',
        directory,
        'themes',
        `${owner}.theme.json`,
      );
      const family = JSON.parse(readFileSync(path, 'utf8'));
      const result = compileThemeVariant(family, variant, { owner });
      if (!result.ok) {
        throw new Error(JSON.stringify(result.errors));
      }

      expect(result.definition.id).toBe(`plugin:${owner}/${owner}/${variant}`);
      expect(result.definition.colors[role]).toBe(paint);
    },
  );
});
