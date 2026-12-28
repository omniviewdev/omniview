import { render, renderHook, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { describe, expect, it } from 'vitest';
import { PluginRoleProvider, Status, usePluginRole, type PluginRoleOwner } from '../index';

const outline = { id: 'outline', derive: 'accent', default: { light: '#213456' } };
const stall = { id: 'stall', refines: 'status-error', default: { dark: '#B3829AFF' } };
const atlas = { id: 'atlas', roles: [outline, stall] } satisfies PluginRoleOwner;

function scope(owners: readonly PluginRoleOwner[]) {
  return ({ children }: { readonly children: ReactNode }) => (
    <PluginRoleProvider owners={owners}>{children}</PluginRoleProvider>
  );
}

function Stalled() {
  const role = usePluginRole('atlas', 'stall');
  return (
    <Status role="error" refinement={role?.refinement} data-testid="stalled">
      Stalled
    </Status>
  );
}

function statusInk(): string {
  return screen.getByTestId('stalled').style.getPropertyValue('--_status-refinement');
}

describe('manifest theme roles', () => {
  it('gives an installed theme priority and uses the effective derived role in the scheme without a default', () => {
    const { result } = renderHook(() => usePluginRole('atlas', 'outline'), {
      wrapper: scope([atlas]),
    });
    expect(result.current?.color).toBe(
      'var(--ov-plugin-atlas_outline, var(--_ov-plugin-default-light, #213456) var(--_ov-plugin-default-dark, var(--ov-accent)))',
    );
    expect(result.current?.refinement).toBeUndefined();
  });

  it('keeps local names independent and refuses a duplicate rather than choosing either declaration', () => {
    const { result } = renderHook(
      () => [usePluginRole('atlas', 'outline'), usePluginRole('beacon', 'outline')],
      {
        wrapper: scope([
          { ...atlas, roles: [outline, { ...outline, derive: 'fg' }] },
          { id: 'beacon', roles: [{ id: 'outline', derive: 'fg' }] },
        ]),
      },
    );
    expect(result.current[0]).toBeUndefined();
    expect(result.current[1]?.color).toBe('var(--ov-plugin-beacon_outline, var(--ov-fg))');
  });

  it('does not expose undeclared roles or require a provider for a fallback', () => {
    const { result } = renderHook(() => usePluginRole('atlas', 'outline'));
    expect(result.current).toBeUndefined();
    const { result: undeclared } = renderHook(() => usePluginRole('atlas', 'unpublished'), {
      wrapper: scope([atlas]),
    });
    expect(undeclared.current).toBeUndefined();
  });

  it('releases a removed owner from a mounted status without changing the parent glyph', () => {
    const { rerender } = render(
      <PluginRoleProvider owners={[]}>
        <Stalled />
      </PluginRoleProvider>,
    );
    const glyph = screen.getByTestId('stalled').querySelector('svg');
    expect(statusInk()).toBe('');

    rerender(
      <PluginRoleProvider owners={[atlas]}>
        <Stalled />
      </PluginRoleProvider>,
    );
    expect(statusInk()).toBe(
      'var(--ov-plugin-atlas_stall, var(--_ov-plugin-default-light, var(--_status-role-ink)) var(--_ov-plugin-default-dark, #B3829AFF))',
    );
    expect(screen.getByTestId('stalled').querySelector('svg')).toBe(glyph);

    rerender(
      <PluginRoleProvider owners={[{ id: 'beacon', roles: [stall] }]}>
        <Stalled />
      </PluginRoleProvider>,
    );
    expect(statusInk()).toBe('');
    expect(screen.getByTestId('stalled').querySelector('svg')).toBe(glyph);
  });
});
