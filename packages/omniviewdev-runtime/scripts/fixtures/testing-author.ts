import { admit, CONTRIBUTION_EXPORT_V1, expectNoProse, watchTips, type Admission } from '@omniviewdev/runtime/ui/testing';

// What a plugin's tests write: admit the bundle's exports, and hold a surface to the less-text rule.
export function admitted(exports: unknown, pluginId: string): readonly string[] {
  const admission: Admission = admit({ [CONTRIBUTION_EXPORT_V1]: exports }, pluginId);
  return admission.ok ? [] : admission.problems;
}

export function carriesNoSentence(root: Element): readonly string[] {
  expectNoProse(root, { tips: true, names: ['Runs on'] });
  const watch = watchTips(root, { within: 'main' });
  return watch.stop().map((entry) => entry.text);
}
