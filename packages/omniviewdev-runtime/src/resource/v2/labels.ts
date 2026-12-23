import { Call, type CancellablePromise } from '@wailsio/runtime';

// What a window asks about the labels of a resource it shows. It is a module of its own, called by name, so that the
// window's entry does not carry it: only a `label` condition calls it.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';

/**
 * Whether the resource at `key` has each label: 'yes', 'no' or 'unknown'. The window is told when an answer changes (`resource/labels/changed`), until it releases the ask.
 * `number` is the window's count of the ask: a release ends the ask of its number and no later one, whatever order the two arrive in.
 */
export const LabelAnswers = (pluginID: string, connectionID: string, key: string, number: number, tests: ReadonlyArray<{ label: string; equals?: string }>) =>
  Call.ByName(`${service}.LabelAnswers`, pluginID, connectionID, key, number, tests) as CancellablePromise<ReadonlyArray<'yes' | 'no' | 'unknown'>>;
export const LabelRelease = (pluginID: string, connectionID: string, key: string, number: number) =>
  Call.ByName(`${service}.LabelRelease`, pluginID, connectionID, key, number) as CancellablePromise<void>;
