import {
  NumberInput,
  SecretInput,
  SegmentedControl,
  Select,
  SettingsRow,
  Slider,
  TextInput,
  Toggle,
  type IconName,
  type Matcher,
} from '@omniviewdev/kit';
import {
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import type {
  CommitResult,
  FieldState,
  FormStore,
  Json,
  Option,
  Scalar,
  SetResult,
} from '../../core/fields';
import { useLivePreview, type LivePreview, type SaveOutcome } from '../../../livePreview';
import { SettingsWindowShown } from '../context';
import { PROMPTNESS_FIELD } from '../model/adapter';
import { SURFACE_OF } from '../model/material';
import type { ScopeSession } from '../model/session';
import { ColorControl } from './ColorControl';
import { ListControl } from './ListControl';
import { MultiselectControl } from './MultiselectControl';
import styles from './SettingRow.module.css';
import { SurfaceHelp } from './SurfaceHelp';
import { elsewhereNote, laneOf, resetLabel, SECRET_ELSEWHERE } from './words';

/** The glyphs of the choices of a field drawn as a segmented control, where a choice has one: the words of a choice are its tip, and its accessible name is its label. */
const OPTION_GLYPHS: Readonly<Record<string, Readonly<Record<string, IconName>>>> = {
  [PROMPTNESS_FIELD]: { live: 'activity', economy: 'hard-drive' },
};

// One setting, drawn from its declared field: the kit's `SettingsRow` (the label column and the control column, the help and the one message lane under the control, the modified bar and the reset slot at the row's end) around the kit part its kind asks for,
// bound to the form model and to nothing else. The model decides every state of the row (S126, S127); this puts them on screen. A row subscribes to its own field and to the notes of what changed elsewhere, so a keystroke
// in one field draws that one row.

/** What the field model holds for a number, as the text a person would have typed. */
const numberText = (value: Json | undefined): string =>
  typeof value === 'number' || typeof value === 'string' ? String(value) : '';

/** The text typed into a number field stays in the field while the model's value is what it reads as: the model holds `1` for `1.` and `001`, and the part must not take a character away from a person who is typing. */
function NumberControl({ field, form }: { readonly field: FieldState; readonly form: FormStore }) {
  const [typed, setTyped] = useState<string | undefined>(undefined);
  const shown =
    typed !== undefined && (typed === field.value || Number(typed) === field.value)
      ? typed
      : numberText(field.value);
  return (
    <NumberInput
      value={shown}
      min={field.spec.min}
      max={field.spec.max}
      step={field.spec.step}
      unit={field.spec.unit === '' ? undefined : field.spec.unit}
      dirty={field.dirty}
      onValueChange={(text) => {
        setTyped(text);
        form.setValue(field.id, text);
      }}
      onCommit={() => {
        setTyped(undefined);
        void form.commit(field.id);
      }}
      onBlur={() => {
        setTyped(undefined);
        void form.blur(field.id);
      }}
      onRevert={() => {
        setTyped(undefined);
        form.revert(field.id);
      }}
    />
  );
}

type Choose = (value: Scalar | readonly Scalar[]) => void;
type UnavailableOption = (value: Scalar) => boolean;

function RangeControl({
  field,
  choose,
  live,
}: {
  readonly field: FieldState;
  readonly choose: Choose;
  readonly live: LivePreview | undefined;
}) {
  const shown = useContext(SettingsWindowShown);
  if (typeof field.value !== 'number') {
    return null;
  }

  // The kit owns the gesture. The form auto-commits sliders, so only the final value reaches it. A setting the window can paint live also shows each step of the drag through the window's sink, and tells it when a gesture ends with nothing
  // to save; the steps are never sent to the form.
  const previews = live?.supports(field.id) === true;
  return (
    <Slider
      value={field.value}
      min={field.spec.min}
      max={field.spec.max}
      step={field.spec.step}
      unit={field.spec.unit}
      readOnly={!shown}
      onValueChange={
        previews
          ? (value) => {
              live?.preview(field.id, value);
            }
          : undefined
      }
      onCancel={
        previews
          ? () => {
              live?.end(field.id);
            }
          : undefined
      }
      onCommit={choose}
    />
  );
}

/** The native range moves by index. The field always holds the host option's actual value, never an intermediate percentage. */
function ChoiceRange({
  options,
  index,
  choose,
}: {
  readonly options: readonly Option[];
  readonly index: number;
  readonly choose: Choose;
}) {
  const shown = useContext(SettingsWindowShown);
  return (
    <Slider
      min={0}
      max={options.length - 1}
      step={1}
      value={index}
      stopLabels={options.map((option) => option.label)}
      readOnly={!shown}
      onCommit={(stop) => {
        const option = options[stop];
        if (option) {
          choose(option.value);
        }
      }}
    />
  );
}

function Control({
  field,
  form,
  choose,
  unavailableOption,
  live,
  browse,
  browsing,
}: {
  readonly browse?: (() => void) | undefined;
  readonly browsing?: boolean | undefined;
  readonly field: FieldState;
  readonly form: FormStore;
  readonly choose: Choose;
  readonly unavailableOption?: UnavailableOption | undefined;
  readonly live?: LivePreview | undefined;
}) {
  const { id } = field;
  switch (field.kind) {
    case 'boolean':
      return <Toggle checked={field.value === true} onCheckedChange={choose} />;
    case 'select': {
      const options = field.options ?? [];
      const value =
        typeof field.value === 'string' ||
        typeof field.value === 'number' ||
        typeof field.value === 'boolean'
          ? String(field.value)
          : '';
      const disabled = (option: Option) =>
        Boolean(option.disabled) || unavailableOption?.(option.value) === true;
      const chooseOption = (next: string) => {
        const option = options.find((candidate) => String(candidate.value) === next);
        if (option && !disabled(option)) {
          choose(option.value);
        }
      };

      if (field.spec.display === 'segmented') {
        return (
          <SegmentedControl
            label={field.label}
            value={value}
            onValueChange={chooseOption}
            options={options.map((option) => {
              const icon = OPTION_GLYPHS[id]?.[String(option.value)];
              return {
                value: String(option.value),
                label: option.label,
                ...(icon === undefined ? {} : { icon }),
                ...(option.description === undefined || option.description === ''
                  ? {}
                  : { tip: option.description }),
                disabledReason:
                  typeof option.disabled === 'string'
                    ? option.disabled
                    : disabled(option)
                      ? 'Unavailable.'
                      : undefined,
              };
            })}
          />
        );
      }

      if (field.spec.display === 'slider' && options.length > 1 && !options.some(disabled)) {
        const index = options.findIndex((option) => option.value === field.value);
        if (index >= 0) {
          return <ChoiceRange options={options} index={index} choose={choose} />;
        }
      }

      return (
        <Select
          value={value}
          options={options.map((option) => ({
            value: String(option.value),
            label: option.label,
            disabled: disabled(option),
          }))}
          placeholder="Choose a value"
          width="normal"
          onValueChange={chooseOption}
        />
      );
    }

    case 'number':
      if (field.spec.display === 'slider') {
        return <RangeControl field={field} choose={choose} live={live} />;
      }

      return <NumberControl field={field} form={form} />;
    case 'secret':
      return (
        <SecretInput
          presence={field.secret?.presence ?? 'unset'}
          changed={field.secret?.changed === true}
          width="normal"
          onValueChange={(text) => {
            form.setValue(id, text);
          }}
          onCommit={() => {
            void form.commit(id);
          }}
          onBlur={() => {
            void form.blur(id);
          }}
          onRevert={() => {
            form.revert(id);
          }}
        />
      );
    case 'list':
      return <ListControl field={field} form={form} browse={browse} browsing={browsing} />;
    case 'color':
      return <ColorControl field={field} form={form} />;
    case 'multiselect':
      return <MultiselectControl field={field} choose={choose} />;
    case 'unsupported':
      // The adapter omits kinds for which Settings has no control.
      return null;
    case 'text':
    case 'path':
    case 'url':
      return (
        <TextInput
          value={typeof field.value === 'string' ? field.value : ''}
          width="normal"
          mono={field.spec.mono}
          placeholder={field.placeholder === '' ? undefined : field.placeholder}
          dirty={field.dirty}
          onValueChange={(text) => {
            form.setValue(id, text);
          }}
          onCommit={() => {
            void form.commit(id);
          }}
          onBlur={() => {
            void form.blur(id);
          }}
          onRevert={() => {
            form.revert(id);
          }}
        />
      );
  }
}

function saveOutcome(result: CommitResult): SaveOutcome {
  if (result.status === 'applied' || result.status === 'same') {
    return 'saved';
  }

  // The session going (the sheet closed) does not stop a save that was sent.
  return result.status === 'stale' || (result.status === 'refused' && result.reason === 'disposed')
    ? 'unknown'
    : 'failed';
}

type SettingRowProps = {
  readonly form: FormStore;
  readonly session: ScopeSession;
  readonly id: string;
  /** A short row: no help line, no reserved message lane, no "Saved." */
  readonly concise?: boolean;
  /** A concise row that still says its help under its title. */
  readonly helpLine?: boolean;
  readonly rollback?: boolean;
  readonly disabledReason?: string | undefined;
  readonly unavailableOption?: UnavailableOption | undefined;
  /** A dedicated control, using the row's same apply-on-change and rollback path. */
  readonly renderControl?:
    | ((field: FieldState, choose: Choose, standard: () => ReactNode) => ReactNode)
    | undefined;
  /** Where the setting's help stands: a line under its title (default), or a tip behind an info mark, so that the row carries no sentence. */
  readonly helpAs?: 'line' | 'tip' | undefined;
  /** The matches of a search: marked in the label and the help. */
  readonly matcher?: Matcher | undefined;
  /** A divider under the row, to the pane's edge. The list leaves it off its last row. */
  readonly divider?: boolean | undefined;
  /** A link has just opened this setting. */
  readonly flash?: boolean | undefined;
};

/** Use the kit Field's native label association, including the chosen member of a compound control. */
export function focusSetting(row: HTMLElement): void {
  const labelled = row.querySelector<HTMLLabelElement>('[data-ov-part="label"]')?.control;
  const target =
    labelled && !labelled.matches(':disabled')
      ? labelled
      : [
          ...row.querySelectorAll<HTMLElement>(
            '[tabindex="0"]:not(:disabled), input:not([type="hidden"]):not(:disabled), select:not(:disabled), textarea:not(:disabled)',
          ),
        ].find((candidate) => candidate.closest('[data-ov-part="reset-slot"]') === null);
  (target ?? row).focus({ preventScroll: true });
}

export function SettingRow({
  form,
  session,
  id,
  concise,
  helpLine,
  rollback,
  disabledReason,
  unavailableOption,
  renderControl,
  helpAs = 'line',
  matcher,
  divider,
  flash,
}: SettingRowProps) {
  const field = useSyncExternalStore(form.subscribe, () => form.field(id));
  const live = useLivePreview();
  const notes = useSyncExternalStore(session.elsewhere.subscribe, session.elsewhere.getSnapshot);
  const row = useRef<HTMLDivElement>(null);
  const [saveError, setSaveError] = useState('');
  const [browsing, setBrowsing] = useState(false);
  /** The list as it was when the person chose a path that it held already. */
  const [held, setHeld] = useState<FieldState['value']>();
  // Reset leaves the row's control with the focus when the button that was pressed goes with the value that is the default again (S144: an action that removes the control that had focus moves it to a defined target).
  const resetting = useRef(false);
  const modified = field?.modified === true;
  useLayoutEffect(() => {
    if (resetting.current && !modified) {
      resetting.current = false;
      if (row.current) {
        focusSetting(row.current);
      }
    }
  }, [modified]);

  if (!field?.visible) {
    return null;
  }

  const blocked = disabledReason ?? (!field.enabled ? field.lock?.reason : undefined);
  const settle = (attempt: SetResult, value: Json | undefined): void => {
    if (!rollback) {
      return;
    }

    setSaveError('');
    if (attempt.status !== 'set' || !attempt.commit) {
      return;
    }

    void attempt.commit.then((result) => {
      if (
        result.status !== 'failed' &&
        result.status !== 'invalid' &&
        result.status !== 'unchecked'
      ) {
        return;
      }

      // Never overwrite a later choice. Revert reads the latest applied value, including a change from another window.
      const current = form.field(id);
      if (current?.dirty && current.value === value && form.revert(id)) {
        setSaveError(current.message?.text ?? 'Couldn’t save this change.');
      }
    });
  };

  const drafted = field.dirty || field.secret?.changed === true;
  const note =
    held !== undefined && held === field.value
      ? 'It is in the list already.'
      : drafted && Object.hasOwn(notes, id)
        ? field.secret === undefined
          ? elsewhereNote(notes[id])
          : SECRET_ELSEWHERE
        : undefined;
  const help = (!concise || helpLine) && field.help !== '' ? field.help : undefined;
  const choose: Choose = (value) => {
    const gesture = live?.commit(id);
    const attempt = form.setValue(id, value, { commit: true });
    settle(attempt, value);
    if (gesture === undefined) {
      return;
    }

    // Tell the sink how the save of this gesture ended.
    const release = (outcome: SaveOutcome) => {
      live?.release(gesture, outcome);
    };

    if (attempt.status === 'refused') {
      release('failed');
    } else if (attempt.status === 'noop' || !attempt.commit) {
      release('saved');
    } else {
      void attempt.commit.then(
        (result) => {
          release(saveOutcome(result));
        },
        () => {
          release('failed');
        },
      );
    }
  };

  const ask = session.browse?.(id);
  const browse = () => {
    if (browsing) {
      return;
    }

    setSaveError('');
    setHeld(undefined);
    setBrowsing(true);
    void ask?.().then((outcome) => {
      setBrowsing(false);
      if (outcome === 'there') {
        setHeld(form.field(id)?.value);
      } else if (outcome === 'busy') {
        setSaveError('Another dialog is open.');
      } else if (outcome === 'failed' || outcome === 'unavailable') {
        setSaveError('Couldn’t add it.');
      }
    });
  };

  const surface = SURFACE_OF[id];
  const control = (
    <Control
      field={field}
      form={form}
      unavailableOption={unavailableOption}
      choose={choose}
      live={live}
      browse={ask === undefined ? undefined : browse}
      browsing={browsing}
    />
  );
  const drawn = renderControl ? renderControl(field, choose, () => control) : control;

  const stacked = field.kind === 'list' || field.kind === 'multiselect';
  const message =
    saveError !== ''
      ? { kind: 'error' as const, text: saveError }
      : laneOf(concise && field.message?.kind === 'saved' ? undefined : field.message, note);
  const resettable = blocked === undefined && !field.readonly;

  return (
    <div
      ref={row}
      className={styles.row}
      tabIndex={-1}
      data-settings-row={id}
      data-settings-concise={concise ? true : undefined}
    >
      <SettingsRow
        label={field.label}
        layout={stacked ? 'stacked' : 'aligned'}
        help={helpAs === 'line' ? help : undefined}
        info={helpAs === 'tip' ? help : undefined}
        readOnly={field.readonly}
        disabledReason={blocked}
        message={message}
        restart={field.restart === 'none' ? undefined : field.restart}
        lane={!concise}
        modified={modified}
        resetLabel={resetLabel(field.label)}
        onReset={
          resettable
            ? () => {
                resetting.current = true;
                settle(form.reset(id), field.default);
              }
            : undefined
        }
        onRetry={() => {
          void form.retry(id);
        }}
        matcher={matcher}
        divider={divider}
        flash={flash}
      >
        {surface === undefined ? (
          drawn
        ) : (
          <span className={styles.withHelp}>
            <span className={styles.grow}>{drawn}</span>
            <SurfaceHelp surface={surface} label={field.label} description={field.help} />
          </span>
        )}
      </SettingsRow>
    </div>
  );
}
