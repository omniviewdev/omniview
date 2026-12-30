// The two buttons the column workloads press (columns.mjs clicks them with the mouse, as a person would press a chooser's control): one
// hides and shows a column, one moves a column along its row and back. They sit in the empty strip at the left of the stage, outside the table.
export function BenchControls({
  onToggle,
  onMove,
}: {
  readonly onToggle: () => void;
  readonly onMove: () => void;
}) {
  return (
    <div
      data-bench-controls=""
      style={{
        position: 'fixed',
        insetBlockStart: 64,
        insetInlineStart: 8,
        zIndex: 50,
        display: 'flex',
        flexDirection: 'column',
        gap: 8,
        width: 160,
      }}
    >
      <button type="button" data-bench-op="toggle" onClick={onToggle}>
        Hide or show a column
      </button>
      <button type="button" data-bench-op="move" onClick={onMove}>
        Move a column
      </button>
    </div>
  );
}
