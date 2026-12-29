import type { FieldPath } from '@omniviewdev/runtime/ui/v2';
import { useEffect } from 'react';
import { noteViewPaths } from '../../../shell/plugins-page/viewPathNotes';
import { lacksPath } from './typeSchema';
import type { View } from './view/view';

const keys = (pointer: string): FieldPath =>
  pointer
    .split('/')
    .slice(1)
    .map((step) => step.replaceAll('~1', '/').replaceAll('~0', '~'));

/** The paths of a view that the type's schema does not have, as the file writes them: that of a table's column after that of its list. */
export function missingPaths(view: View, document: unknown): readonly string[] {
  const missing: string[] = [];
  const check = (path: string, list?: string) => {
    if (lacksPath(document, keys(path), list === undefined ? undefined : keys(list))) {
      missing.push(list === undefined ? path : `${list} \u203a ${path}`);
    }
  };

  for (const section of view.sections) {
    switch (section.kind) {
      case 'facts':
        for (const { value } of section.rows) {
          check(value);
        }

        break;
      case 'meters':
        for (const { value, of } of section.meters) {
          check(value);
          if (of !== undefined) {
            check(of);
          }
        }

        break;
      case 'table':
        check(section.items);
        for (const { value } of section.columns) {
          check(value, section.items);
        }

        break;
      case 'tags':
        check(section.items);
        break;
      case 'identity':
      case 'conditions':
      case 'fields':
        break;
    }
  }

  return missing;
}

/** Says which paths of a plugin's file its type does not have, once the schema is read. `view` is given only for a plugin that is being written. */
export function useViewPathCheck(
  plugin: string,
  type: string,
  view: View | undefined,
  document: unknown,
): void {
  useEffect(() => {
    if (view !== undefined && document !== undefined) {
      noteViewPaths(plugin, type, missingPaths(view, document));
    }
  }, [plugin, type, view, document]);
}
