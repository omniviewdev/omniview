import './theme-swatch.css';

/** The look of a theme, painted by the theme itself: an element that carries `data-ov-theme` gets that theme's tokens, so the four bands (window, island, accent, text) are the real ones. */
export function ThemeSwatch({ id }: { id: string }) {
  return (
    <span className="theme-swatch" aria-hidden="true">
      <span data-ov-theme={id}>
        <i />
        <i />
        <i />
        <i />
      </span>
    </span>
  );
}
