import * as ThemeService from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/themeservice';
import type { ThemeSelection } from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/settings/models';

/** Save only the compiled colors of a committed, confirmed catalog candidate. */
export async function writeCompiledThemeCache(
  id: string,
  revision: string,
  selection: ThemeSelection,
  colors: Readonly<Record<string, string>>,
): Promise<void> {
  await ThemeService.SetCompiledCache(id, revision, selection, colors);
}

export async function dropCompiledThemeCache(
  id: string,
  revision: string,
  selection: ThemeSelection,
): Promise<void> {
  await ThemeService.DropCompiledCache(id, revision, selection);
}
