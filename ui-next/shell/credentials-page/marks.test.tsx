import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { marksOf, NO_MARK, PluginMarkIcon, visualOf } from './marks';

// The mark of a plugin on the Credentials page is the rail's: the brand its manifest's icon names is the mark of a plugin whose interface has loaded, of one that is loading or did not load, and of a backend with no interface.

const loading = (id: string, brand?: string): PluginEntry => ({
  id,
  name: id,
  phase: 'loading',
  ...(brand === undefined ? {} : { brand }),
});

describe('the marks of the plugins on the page', () => {
  it('carry the brand of a backend with no interface, read from what its manifest declares', () => {
    const marks = marksOf(
      [],
      [
        { id: 'postgresql', icon: 'SiPostgresql', iconUrl: undefined },
        { id: 'terraform', icon: 'SiTerraform', iconUrl: undefined },
      ],
    );
    expect(marks.get('postgresql')).toMatchObject({ brand: 'postgresql', icon: NO_MARK.icon });
    expect(marks.get('terraform')?.brand).toBeUndefined();
  });

  it('carry the brand of a plugin the window lists, whatever phase it is in', () => {
    const marks = marksOf([
      loading('postgresql', 'postgresql'),
      {
        id: 'failed',
        name: 'Failed',
        phase: 'failed',
        failure: { kind: 'missing', message: 'It could not be read.' },
        brand: 'postgresql',
      },
      loading('plain'),
    ]);
    expect(marks.get('postgresql')?.brand).toBe('postgresql');
    expect(marks.get('failed')?.brand).toBe('postgresql');
    expect(marks.get('plain')?.brand).toBeUndefined();
  });

  it('are drawn as the mark of the brand, in a filter, a picker and a card', () => {
    const [mark] = [...marksOf([loading('postgresql', 'postgresql')]).values()];
    expect(visualOf(mark ?? NO_MARK)).toMatchObject({ brand: 'postgresql' });
    const { container } = render(<PluginMarkIcon mark={mark ?? NO_MARK} size={20} />);
    expect(container.querySelector('[data-ov-brand="postgresql"]')).not.toBeNull();
    expect(container.querySelector('svg')).toBeNull();
  });
});
