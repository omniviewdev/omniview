import type { ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import type { VisualSubject } from './core/tabs';

/** What an entry of the sidebar is, for its glyph wherever else it is listed (`SubjectGlyph`): the tile of its connection, else its own visual, with its icon until the window has one. As the sidebar's tree draws it. */
export const entrySubject = ({
  icon,
  visual,
  identity,
}: Pick<ShellTreeNode, 'icon' | 'visual' | 'identity'>): VisualSubject =>
  identity === undefined ? { visual, fallback: icon } : { identity };
