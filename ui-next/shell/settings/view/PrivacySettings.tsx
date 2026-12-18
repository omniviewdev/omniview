import { Disclosure, Notice, Stack } from '@omniviewdev/kit';
import { useContext, useEffect, useState } from 'react';
import type { FormStore } from '../../core/fields';
import { SettingsJumpContext } from '../context';
import type { ScopeSession } from '../model/session';
import styles from './Page.module.css';
import { SettingRow } from './SettingRow';
import { LevelReaderContext, type EffectiveLevel } from './telemetryLevel';

// The Privacy & diagnostics page (plan 01 §2.3): what Omniview shares, as one choice, a note when the machine policy or the environment decides the level in
// effect, and the advanced fields for a self-hosted endpoint folded away under it. The buttons of the plan (what is collected, what was sent, delete shared
// data, open the diagnostics folder) come with the diagnostics API they call.

/** The setting the page leads with. */
export const LEVEL_FIELD = 'telemetry.level';

export const POLICY_LOCK = 'Set by your organization.';

/** The order of the advanced fields on the page (plan 01 §2.3): where the data goes, then what is sent there. A field the host adds later comes after them. */
const ADVANCED_ORDER: readonly string[] = ['telemetry.endpoint', 'telemetry.endpoint_header', 'telemetry.profiling', 'telemetry.deployment_tag'];

const rank = (id: string): number => {
  const at = ADVANCED_ORDER.indexOf(id);
  return at === -1 ? ADVANCED_ORDER.length : at;
};

/** What the host's level is called on the page: the label of its option, as the setting declares it. */
function levelLabel(form: FormStore, level: string): string {
  const option = form.field(LEVEL_FIELD)?.options?.find((candidate) => candidate.value === level);
  return typeof option?.label === 'string' && option.label !== '' ? option.label : level;
}

/** The note over the choice, when something other than the person's choice decides the level in effect; nothing when the choice is the level. */
function levelNote(state: EffectiveLevel | undefined, form: FormStore): { readonly title: string; readonly text: string } | undefined {
  if (state === undefined || state.source === 'settings') {
    return undefined;
  }

  const label = levelLabel(form, state.level);
  if (state.source === 'env') {
    return { title: 'Set for this session', text: `An environment variable sets what Omniview shares to ${label} until Omniview restarts.` };
  }

  return state.locked
    ? { title: POLICY_LOCK, text: `Your organization's policy sets what Omniview shares to ${label}.` }
    : { title: 'Limited by your organization', text: `Your organization's policy allows no more than ${label}, so Omniview shares that for now.` };
}

/** Reads the level in effect, and follows it. */
function useEffectiveLevel(): EffectiveLevel | undefined {
  const reader = useContext(LevelReaderContext);
  const [state, setState] = useState<EffectiveLevel>();
  useEffect(() => {
    let live = true;
    let heard = false;
    const stop = reader.subscribe((next) => {
      heard = true;
      setState(next);
    });
    void reader.read().then((first) => {
      // An event that came while the first read was on its way is newer than the read.
      if (live && !heard && first !== undefined) {
        setState(first);
      }
    });
    return () => {
      live = false;
      stop();
    };
  }, [reader]);
  return state;
}

type PrivacyProps = {
  readonly fields: readonly string[];
  readonly form: FormStore;
  readonly session: ScopeSession;
  readonly level: 'h3' | 'h4';
};

export function PrivacySettings({ fields, form, session, level }: PrivacyProps) {
  const state = useEffectiveLevel();
  const note = levelNote(state, form);
  const lead = fields.filter((id) => id === LEVEL_FIELD);
  const advanced = fields.filter((id) => id !== LEVEL_FIELD).toSorted((a, b) => rank(a) - rank(b));
  // Advanced starts open when a field in it is not at its default (someone set up an endpoint), and opens for a search result that names one of its fields,
  // in the same render, so the row is there for the jump to focus: a result on another page mounts this one with its jump, a result on this page brings a
  // new one. A page entered from the sidebar comes with no jump (the body drops it), so a result followed earlier does not open Advanced again.
  const jump = useContext(SettingsJumpContext);
  const names = (target: typeof jump) => target?.field !== undefined && advanced.includes(target.field);
  const [open, setOpen] = useState(() => names(jump) || advanced.some((id) => form.field(id)?.modified === true));
  const [seen, setSeen] = useState(jump);
  if (jump !== seen) {
    setSeen(jump);
    if (names(jump)) {
      setOpen(true);
    }
  }

  // The secret input goes with the body and comes back empty, so while Advanced is folded no secret typed under it waits in the form (one the host refused,
  // or one sent again as the focus left the field, once its answer is in): nothing sits behind an input that reads empty for Enter to send again. A secret
  // already saved stays saved, and the other fields keep their values.
  useEffect(() => {
    if (open) {
      return undefined;
    }

    const folded = fields.filter((id) => id !== LEVEL_FIELD);
    const drop = () => {
      for (const id of folded) {
        if (form.field(id)?.secret?.changed === true) {
          form.revert(id);
        }
      }
    };

    drop();
    return form.subscribe(drop);
  }, [open, fields, form]);

  return (
    <Stack gap={12}>
      {note === undefined ? null : (
        <Notice tone="info" title={note.title} data-settings-part="level-note">
          {note.text}
        </Notice>
      )}
      <div className={styles.rows} data-settings-part="rows">
        {lead.map((id) => (
          <SettingRow key={id} form={form} session={session} id={id} disabledReason={state?.locked === true ? POLICY_LOCK : undefined} />
        ))}
      </div>
      {advanced.length === 0 ? null : (
        <Disclosure title="Advanced" level={level === 'h3' ? 3 : 4} open={open} onOpenChange={setOpen} data-settings-part="advanced">
          <div className={styles.rows} data-settings-part="rows">
            {advanced.map((id) => (
              <SettingRow key={id} form={form} session={session} id={id} />
            ))}
          </div>
        </Disclosure>
      )}
    </Stack>
  );
}
