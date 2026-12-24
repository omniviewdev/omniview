import { describe, expect, it } from 'vitest';
import { CONTRIBUTION_EXPORT_V1 } from '@omniviewdev/runtime/ui/testing';
import { ContractError } from '../loader/failure';
import { admitOrThrow } from './admit';

describe('admitOrThrow', () => {
  it('throws the problems as one contract error', () => {
    const attempt = () => admitOrThrow({ [CONTRIBUTION_EXPORT_V1]: { plugin: { name: 'Acme' } } });

    expect(attempt).toThrow(ContractError);
    expect(attempt).toThrow(/sidebar is not an object/);
  });
});
