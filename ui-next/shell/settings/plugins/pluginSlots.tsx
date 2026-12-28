import { Button, EmptyState, Text, usePendingVisible } from '@omniviewdev/kit';
import {
  createElement,
  useEffect,
  useId,
  useMemo,
  useSyncExternalStore,
  type ComponentType,
  type ReactNode,
} from 'react';
import type {
  SettingsEditorMetadataV2,
  SettingsEditorPropsV2,
  SettingsPagePropsV1,
} from '@omniviewdev/runtime/ui/extensions/v2';
import type { FieldState, Scalar } from '../../core/fields';
import type { EditorSlot, PageSlot, PageSlotContext, SlotResolver } from '../view/slots';
import styles from './PluginSlot.module.css';
import { PluginSlotBoundary } from './PluginSlotBoundary';
import type { PluginViews, SlotHandle, SlotState } from './pluginViews';
import { createScopedSettings } from './scopedSettings';
import { parseSlotKey } from './slotIds';

function useSlot(handle: SlotHandle): SlotState {
  const state = useSyncExternalStore(handle.subscribe, handle.getSnapshot);
  // The first thing that asks for a plugin's code is a row or a page being drawn; a fence puts the state back to idle and this asks again.
  useEffect(() => {
    if (state.phase === 'idle') {
      handle.open();
    }
  }, [handle, state.phase]);
  return state;
}

function Notice({
  what,
  standard,
  state,
  handle,
}: {
  readonly what: string;
  readonly standard: string;
  readonly state: Extract<SlotState, { phase: 'failed' | 'disabled' }>;
  readonly handle: SlotHandle;
}) {
  return (
    <span
      className={styles.notice}
      role="status"
      data-settings-part="plugin-slot-notice"
      data-settings-slot-state={state.phase}
    >
      <Text
        variant="caption"
        tone="muted"
      >{`Custom ${what} unavailable: ${state.sentence}. Showing the ${standard}.`}</Text>
      {state.phase === 'failed' ? (
        <Button size="row" variant="ghost" onClick={handle.retry}>
          Retry
        </Button>
      ) : null}
    </span>
  );
}

export const metadataOf = (field: FieldState): SettingsEditorMetadataV2 => ({
  id: field.id,
  label: field.label,
  description: field.help,
  kind: field.kind,
  options: (field.options ?? []).map((option) => ({ value: option.value, label: option.label })),
  sensitive: field.sensitive || field.kind === 'secret',
  requiresRestart: field.restart !== 'none',
});

type EditorProps = {
  readonly handle: SlotHandle;
  readonly field: FieldState;
  readonly choose: (value: Scalar) => void;
  readonly standard: () => ReactNode;
};

function PluginEditor({ handle, field, choose, standard }: EditorProps) {
  const state = useSlot(handle);
  const waiting = usePendingVisible(state.phase === 'idle' || state.phase === 'loading', {
    minVisibleMs: 0,
  });
  const base = useId();
  // The editor's own mount: what it calls after its row has left the screen is the old mount's and changes nothing, though the form and the view's epoch are still current.
  const lease = useMemo(
    () => ({
      live: false,
      bind(live: boolean): void {
        this.live = live;
      },
    }),
    [],
  );
  useEffect(() => {
    lease.bind(true);
    return () => {
      lease.bind(false);
    };
  }, [lease]);
  if (state.phase === 'failed' || state.phase === 'disabled') {
    return (
      <div className={styles.fallback} data-settings-part="plugin-slot-fallback">
        {standard()}
        <Notice what="editor" standard="standard control" state={state} handle={handle} />
      </div>
    );
  }

  if (state.phase !== 'ready') {
    return waiting ? (
      <div
        className={styles.loading}
        role="status"
        aria-label="Loading"
        data-settings-part="plugin-slot-loading"
      />
    ) : null;
  }

  const { epoch } = state;
  const props: SettingsEditorPropsV2 = {
    settingId: field.id,
    setting: metadataOf(field),
    // The form holds no value for a secret (`FieldState.value` is absent), so the editor of one is given none.
    value: field.value,
    disabled: !field.enabled || field.readonly,
    ...(field.message === undefined
      ? {}
      : { validation: { valid: field.validation !== 'invalid', message: field.message.text } }),
    inputId: `${base}-input`,
    labelledBy: `${base}-label`,
    describedBy: `${base}-help`,
    onChange: (value) => {
      // A call from a view of an epoch that ended is the old plugin's: it changes nothing.
      if (lease.live && handle.valid(epoch)) {
        choose(value as Scalar);
      }
    },
    registerFocusTarget: (element) => {
      // The row's own focus (a search result, the keyboard) finds a focusable control in the control column: the view's marked element must be one.
      if (element !== null && element.tabIndex < 0) {
        element.tabIndex = 0;
      }
    },
  };
  return (
    <PluginSlotBoundary key={epoch} onCrash={handle.crashed} fallback={standard()}>
      <span id={`${base}-label`} hidden>
        {field.label}
      </span>
      <span id={`${base}-help`} hidden>
        {field.help}
      </span>
      {createElement(state.component as ComponentType<SettingsEditorPropsV2>, props)}
    </PluginSlotBoundary>
  );
}

export function PluginPage({
  handle,
  context,
}: {
  readonly handle: SlotHandle;
  readonly context: PageSlotContext;
}) {
  const state = useSlot(handle);
  const waiting = usePendingVisible(state.phase === 'idle' || state.phase === 'loading', {
    minVisibleMs: 0,
  });
  const epoch = state.phase === 'ready' ? state.epoch : undefined;
  const { fields, form, session, pluginId } = context;
  // The object is bound to this mount, this form and this session: it is replaced when any of them is, and what it was told is refused from the moment its mount goes (a page of the plugin that kept it cannot write through a form that is no longer on screen).
  const bound = useMemo(() => {
    if (epoch === undefined || pluginId === undefined) {
      return undefined;
    }

    const lease = {
      live: true,
      bind(live: boolean): void {
        this.live = live;
      },
    };
    return {
      lease,
      settings: createScopedSettings({
        pluginId,
        ids: fields,
        form,
        session,
        current: () => lease.live && handle.valid(epoch),
      }),
    };
  }, [epoch, pluginId, fields, form, session, handle]);
  useEffect(() => {
    if (bound === undefined) {
      return undefined;
    }

    // A development double mount runs the cleanup and then the effect again on the same lease.
    bound.lease.bind(true);
    return () => {
      bound.lease.bind(false);
    };
  }, [bound]);
  const settings = bound?.settings;
  const rows = context.pageOnly === true && context.rows !== undefined ? context.rows() : null;
  if (state.phase === 'failed' || state.phase === 'disabled') {
    return (
      <div className={styles.fallback} data-settings-part="plugin-slot-fallback">
        {context.fields.length === 0 ? (
          <EmptyState
            icon="plug"
            title="This page needs the plugin’s interface."
            hint={`Custom page unavailable: ${state.sentence}.`}
            {...(state.phase === 'failed'
              ? { action: { label: 'Retry', onSelect: handle.retry } }
              : {})}
          />
        ) : (
          <Notice what="page" standard="standard settings" state={state} handle={handle} />
        )}
        {rows}
      </div>
    );
  }

  if (state.phase !== 'ready' || settings === undefined) {
    return waiting ? (
      <div
        className={styles.loading}
        role="status"
        aria-label="Loading"
        data-settings-part="plugin-slot-loading"
      />
    ) : null;
  }

  const props: SettingsPagePropsV1 = { pageId: context.declaredId ?? context.pageId, settings };
  return (
    <PluginSlotBoundary key={state.epoch} onCrash={handle.crashed} fallback={rows}>
      <div className={styles.page} data-settings-part="plugin-page">
        {createElement(state.component as ComponentType<SettingsPagePropsV1>, props)}
      </div>
    </PluginSlotBoundary>
  );
}

/** The resolver a window gives its registry for the views of plugins: it makes a slot for a qualified key (`plugin:<pluginId>:<id>`) the first time it is asked, and answers nothing for any other key. Making a slot loads nothing; its component loads on first draw. */
export function createPluginSlotResolver(views: PluginViews): SlotResolver {
  const editors = new Map<string, EditorSlot>();
  const pages = new Map<string, PageSlot>();
  return {
    editor: (key) => {
      const made = editors.get(key);
      if (made !== undefined) {
        return made;
      }

      const named = parseSlotKey(key);
      if (named === undefined) {
        return undefined;
      }

      const handle = views.handle('editor', named.pluginId, named.id);
      const slot: EditorSlot = {
        id: key,
        rollback: true,
        render: ({ field, choose, standard }) => (
          <PluginEditor handle={handle} field={field} choose={choose} standard={standard} />
        ),
      };
      editors.set(key, slot);
      return slot;
    },
    page: (key) => {
      const made = pages.get(key);
      if (made !== undefined) {
        return made;
      }

      const named = parseSlotKey(key);
      if (named === undefined) {
        return undefined;
      }

      const handle = views.handle('page', named.pluginId, named.id);
      const slot: PageSlot = {
        id: key,
        position: 'before-rows',
        render: (context) => <PluginPage handle={handle} context={context} />,
      };
      pages.set(key, slot);
      return slot;
    },
    fence: views.fence,
  };
}
