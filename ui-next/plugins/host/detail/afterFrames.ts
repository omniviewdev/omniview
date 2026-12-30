/** Give the browser a paint opportunity before starting secondary work. Cancel whichever frame is pending. */
export function afterFrames(then: () => void): () => void {
  let frame = requestAnimationFrame(() => {
    frame = requestAnimationFrame(then);
  });
  return () => {
    cancelAnimationFrame(frame);
  };
}
