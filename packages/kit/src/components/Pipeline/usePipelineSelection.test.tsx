import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { FollowLive } from '../TimeAxis/FollowLive';
import { Pipeline, type PipelineProps } from './Pipeline';
import { usePipelineSelection } from './usePipelineSelection';

const columns: PipelineProps['columns'] = [
  [{ id: '', label: 'Prepare', status: 'Done', role: 'healthy' }],
  [{ id: 'check', label: 'Check', status: 'Testing', role: 'progress' }],
];

function Run({ currentId }: { readonly currentId: string }) {
  const { selectedId, onSelect, following, onFollowingChange } = usePipelineSelection(currentId);
  return (
    <>
      <FollowLive following={following} onFollowingChange={onFollowingChange} />
      <Pipeline label="Stages" columns={columns} selectedId={selectedId} onSelect={onSelect} />
    </>
  );
}

describe('usePipelineSelection', () => {
  it('pins even the current empty-string ID until Follow live resumes or a new run mounts', () => {
    const { rerender } = render(<Run key="first" currentId="" />);
    const follow = screen.getByRole('button', { name: 'Follow live', pressed: true });
    const prepare = screen.getByRole('button', { name: /^Prepare/, pressed: true });
    fireEvent.click(prepare);
    rerender(<Run key="first" currentId="check" />);
    expect(prepare.getAttribute('aria-pressed')).toBe('true');
    expect(follow.getAttribute('aria-pressed')).toBe('false');

    fireEvent.click(follow);
    expect(prepare.getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(follow);
    rerender(<Run key="first" currentId="" />);
    expect(prepare.getAttribute('aria-pressed')).toBe('false');
    rerender(<Run key="second" currentId="" />);
    expect(screen.getByRole('button', { name: /^Prepare/, pressed: true })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Follow live', pressed: true })).toBeTruthy();
  });

  it('pins the displayed step when a new observation arrives in the same batch', () => {
    const { result } = renderHook(() => {
      const [cursor, advance] = useState('compile');
      return { ...usePipelineSelection(cursor), advance };
    });
    act(() => {
      result.current.onFollowingChange(false);
      result.current.advance('test');
    });
    expect(result.current.selectedId).toBe('compile');
    act(() => {
      result.current.onFollowingChange(true);
    });
    expect(result.current.selectedId).toBe('test');
  });

  it('freezes the latest cursor, preserves a deliberate selection in the same batch and resumes on clear', () => {
    const { result, rerender } = renderHook(usePipelineSelection, { initialProps: 'start' });
    const { onSelect, onFollowingChange } = result.current;
    rerender('test');
    act(() => {
      onFollowingChange(false);
    });
    rerender('publish');
    expect(result.current.selectedId).toBe('test');

    act(() => {
      onSelect('start');
      onFollowingChange(false);
    });
    expect(result.current.selectedId).toBe('start');
    act(() => {
      onSelect(undefined);
    });
    expect(result.current.selectedId).toBe('publish');
    rerender('finish');
    expect(result.current.selectedId).toBe('finish');
    expect(result.current.following).toBe(true);
  });
});
