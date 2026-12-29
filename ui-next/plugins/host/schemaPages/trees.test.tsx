import { render, screen } from '@testing-library/react';
import type { Value } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { declaredKey } from './conceal';
import { ObjectSections } from './trees';

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });

describe('the names the trees of an object say', () => {
  it('words the names the schema declares and writes a key of a value as it is', () => {
    const body = map({
      spec: map({ dnsNames: text('a.example') }),
      data: map({ fooBar: text('1') }),
    });
    const declared = new Set([['spec'], ['spec', 'dnsNames'], ['data']].map(declaredKey));
    render(
      <ObjectSections
        body={body}
        covered={[]}
        declared={declared}
        incarnation="one"
        presentation={undefined}
        said={[]}
      />,
    );
    expect(screen.getByText('DNS names')).toBeVisible();
    expect(screen.getByText('fooBar')).toBeVisible();
    expect(screen.queryByText('Foo bar')).toBeNull();
  });
});
