import {
  brandMarkOfIconName,
  Button,
  Checkbox,
  Field,
  isIconName,
  KeyValue,
  Notice,
  PageHeader,
  SectionCard,
  Stack,
  Text,
  TextInput,
} from '@omniviewdev/kit';
import { useEffect, useRef, useState } from 'react';
import {
  addressOf,
  addressProblem,
  fieldsOf,
  atTheAddress,
  givesOf,
  hostOf,
  nameOf,
  plainSwitch,
  problemOf,
  productName,
  settingOf,
  slotOf,
  startsAnAddress,
  typeOf,
  whenOf,
  type Source,
  wholeOf,
} from '../model';
import type { Page } from '../page';
import { takeFocus } from '../parts/focus';
import { GivesStrip } from '../parts/GivesStrip';
import { sourceMarkImage } from '../parts/marks';
import { ProblemPanel } from '../parts/ProblemPanel';
import { TestOutcome } from '../parts/TestOutcome';
import { useRefusal } from '../parts/refusal';
import { TypeField } from '../parts/TypeFields';
import { UsedBy, type UsedByActions } from '../parts/UsedBy';
import { changed, differs, unsaved } from '../edits';
import { typedInEdit, type Edit, type Tried } from '../state';
import { refusedFields, sentenceOf } from '../words';
import styles from './Cards.module.css';
import { healthOf, stoppedNames } from './Overview';
import { Question } from '../../Question';

type Props = {
  readonly page: Page;
  readonly source: Source;
  readonly actions: UsedByActions;
  /** Takes the focus as it is shown: where it is the page's one view. Beside a list, the list keeps it. */
  readonly takes?: boolean | undefined;
  /** Leaving keeps what is not saved, which the list then marks; else it asks first. */
  readonly keeps?: boolean | undefined;
};

export function SourceView({ page, source, actions, takes = true, keeps = false }: Props) {
  const { state, store, client } = page;
  const { datasource, form, keeper } = source;
  const type = typeOf(form, datasource);
  const name = nameOf(datasource.name);
  const icon = page.iconOf(source);
  const health = healthOf(page, source);
  const edit = state.edits.get(source.key);
  const tried = edit?.tried ?? state.tests.get(source.key);
  const signIn = page.signInOf(source);
  const address = addressOf(form, datasource);
  const standing = page.standing(source);
  const problem = problemOf(health, stoppedNames(page, source), datasource.credentialSlot !== '');
  const slot = slotOf(form, type);
  const top = useRef<HTMLElement>(null);
  useEffect(() => {
    if (takes) {
      takeFocus(top.current);
    }
  }, [source.key, takes]);
  // The form that opens takes the focus, and the source takes it back when the form goes: what was pressed is no longer there to hold it.
  const editor = useRef<HTMLDivElement>(null);
  const editing = edit !== undefined;
  const was = useRef(editing);
  useEffect(() => {
    if (was.current !== editing) {
      was.current = editing;
      takeFocus(editing ? editor.current?.querySelector('input') : top.current);
    }
  }, [editing]);
  const [asking, setAsking] = useState<'leave' | undefined>(undefined);
  const leave = (from = source.key) => {
    if (!keeps) {
      store.edit(source.key, undefined);
    }

    store.set(() => ({ view: { kind: 'overview', from } }));
  };

  const back = () => {
    if (!keeps && unsaved(source, edit)) {
      setAsking('leave');
    } else {
      leave();
    }
  };

  const edited = edit === undefined ? undefined : changed(source, edit);
  const unfit =
    edit === undefined
      ? undefined
      : fieldsOf(form, type)
          .filter((field) => field.type === 'url')
          .map((field) => addressProblem(edit.values.get(field.name) ?? ''))
          .find((each) => each !== undefined);
  const precheck = useRefusal(
    client,
    keeper.target,
    edited,
    edited === undefined || unfit !== undefined ? '' : addressOf(form, edited),
    edit?.precheck,
    (next) => {
      const now = store.getSnapshot().edits.get(source.key);
      if (now !== undefined) {
        store.edit(source.key, { ...now, precheck: next });
      }
    },
  );
  const refusal = refusedFields(form, edit?.tried?.result ?? precheck);
  const unmet = refusedFields(form, precheck);
  const wrong = unfit ?? unmet.values().next().value;
  // As in the form of a new source: the switch for a plain address of this computer stands at it, and nothing is red while the address is typed.
  const offered =
    edit === undefined || edited === undefined
      ? undefined
      : plainSwitch(addressOf(form, edited), fieldsOf(form, type), unmet, edit.values);
  const said =
    (edit?.left === true || edit?.tried !== undefined) &&
    (offered === undefined || edit.values.get(offered.name) === 'true');

  const test = () => {
    const now = edit === undefined ? datasource : changed(source, edit);
    const dirty = edit !== undefined && differs(datasource, now);
    const asked = {
      host: wholeOf(hostOf(addressOf(form, now))),
      signIn: signIn ?? '',
      milliseconds: 0,
    };
    const keep = (outcome: Tried) => {
      const now = store.getSnapshot().edits.get(source.key);
      if (!dirty) {
        store.set((current) => ({ tests: new Map(current.tests).set(source.key, outcome) }));
      } else if (now !== undefined) {
        store.edit(source.key, { ...now, tried: outcome });
      }
    };

    page.act(async (signal) => {
      keep({ asked, running: true });
      // A saved source is tested by its id alone, with its sign-in: the SDK takes a test by id only where nothing else is said, not even the product. Changed values are tried as they are, with the saved sign-in where the product sends one before a save.
      const saved =
        type?.triesSignIn === true && signIn !== undefined
          ? page.boundCredential(source)
          : undefined;
      const from = performance.now();
      try {
        const result = dirty
          ? await client.trySource(
              keeper.target,
              { ...now, id: '', credentialSlot: saved === undefined ? '' : now.credentialSlot },
              saved === undefined ? null : { credential: saved },
              signal,
            )
          : await client.test(
              keeper.target,
              { id: datasource.id, name: '', credentialSlot: '', settings: [], type: '' },
              signal,
            );
        keep({
          asked: { ...asked, milliseconds: Math.round(performance.now() - from) },
          running: false,
          result,
        });
      } catch (error) {
        keep({ asked, running: false, refused: sentenceOf(error) });
      }
    });
  };

  const save = () => {
    if (edit === undefined) {
      return;
    }

    page.act(async () => {
      try {
        await client.save(keeper.target, changed(source, edit));
      } finally {
        await page.reread(keeper.target);
      }

      store.edit(source.key, undefined);
      store.set(({ tests }) => {
        const left = new Map(tests);
        left.delete(source.key);
        return { tests: left };
      });
    });
  };

  const remove = () => {
    // The card that stood beside this one takes the focus once it is gone.
    const at = page.ordered.findIndex((each) => each.key === source.key);
    const beside = (page.ordered[at + 1] ?? page.ordered[at - 1])?.key ?? '';
    page.act(async () => {
      try {
        await client.remove(keeper.target, datasource.id);
      } finally {
        const after = await page.reread(keeper.target);
        const gone = after?.some((each) => each.key === source.key) === false;
        if (gone) {
          page.sourceGone(source.key);
        }

        const { view } = store.getSnapshot();
        // Who went on elsewhere while it ran stays there.
        if (
          gone &&
          (view.kind === 'overview' || (view.kind === 'source' && view.key === source.key))
        ) {
          leave(beside);
        }
      }
    });
  };

  const working = page.busy ? 'Working' : undefined;
  const change = () => {
    page.bindSignIn(source);
  };

  const missing = page.signInMissing(source);
  const kinds = givesOf(type?.kinds ?? []);

  return (
    <section ref={top} tabIndex={-1} aria-label={name} className={styles.source}>
      <Stack gap={12}>
        <PageHeader
          level={2}
          title={name}
          subtitle={productName({ keeper, type })}
          // Beside the list there is nowhere to go back to.
          path={takes ? [{ label: 'Sources', onSelect: back }, { label: name }] : undefined}
          tile={{
            icon: isIconName(icon) ? icon : 'box',
            image: sourceMarkImage(icon),
            brand: brandMarkOfIconName(icon),
          }}
          state={
            standing.role === 'progress' ? undefined : { role: standing.role, label: standing.word }
          }
          facts={[
            ...(address === '' ? [] : [{ text: nameOf(address), mono: true }]),
            ...(health === undefined || health.lastGood === 0
              ? []
              : [{ text: `Read ${whenOf(health.lastGood)}`, icon: 'clock' as const }]),
          ]}
          commands={{
            secondary: [
              {
                id: 'test',
                label: 'Test',
                icon: 'play',
                disabledReason: working ?? wrong,
                onSelect: test,
              },
              ...(edit === undefined
                ? [
                    {
                      id: 'edit',
                      label: 'Edit',
                      icon: 'pencil' as const,
                      disabledReason: working,
                      onSelect: () => {
                        // What is edited is what is open, in either layout.
                        store.set(() => ({ view: { kind: 'source', key: source.key } }));
                        const opened: Edit = {
                          key: source.key,
                          name: datasource.name,
                          slot: datasource.credentialSlot,
                          values: new Map(
                            datasource.settings.map((setting) => [setting.name, setting.value]),
                          ),
                        };
                        store.edit(source.key, { ...opened, opened: typedInEdit(opened) });
                      },
                    },
                  ]
                : []),
            ],
            // The host asks about every delete, and its question names the connections that stop reading.
            danger: {
              id: 'delete',
              label: 'Delete',
              icon: 'trash',
              disabledReason: working,
              onSelect: remove,
            },
          }}
        />
        {page.refused === undefined ? null : (
          <Notice tone="error" live="alert">
            {page.refused}
          </Notice>
        )}
        {missing ? (
          <ProblemPanel
            tone="warning"
            title="This source has no sign-in"
            actions={
              <Button disabledReason={working} onClick={change}>
                Change sign-in
              </Button>
            }
          >{`${productName({ keeper, type })} needs one, so nothing can be read from it.`}</ProblemPanel>
        ) : problem === undefined ? null : (
          <ProblemPanel
            name={name}
            title={problem.title}
            actions={
              slot === '' ? undefined : (
                <Button disabledReason={working} onClick={change}>
                  Change sign-in
                </Button>
              )
            }
            facts={[
              {
                label: 'Last good read',
                value: health!.lastGood === 0 ? 'None' : whenOf(health!.lastGood),
              },
              { label: 'Sign-in', value: signIn ?? 'None' },
            ]}
          >
            {problem.body}
          </ProblemPanel>
        )}
        {edit === undefined ? null : (
          <div ref={editor}>
            <SectionCard title="Edit" pad>
              <Stack gap={12}>
                <Field label="Name" required>
                  <TextInput
                    label="Name"
                    value={edit.name}
                    onValueChange={(value) => {
                      store.edit(source.key, { ...edit, name: value, tried: undefined });
                    }}
                  />
                </Field>
                {atTheAddress(fieldsOf(form, type), offered).map((field) => {
                  const value = edit.values.get(field.name) ?? '';
                  return (
                    <TypeField
                      key={field.name}
                      field={field}
                      value={value}
                      error={
                        said
                          ? ((field.type !== 'url' || startsAnAddress(value)
                              ? undefined
                              : addressProblem(value)) ?? refusal.get(field.name))
                          : undefined
                      }
                      onBlur={
                        field.type !== 'url'
                          ? undefined
                          : () => {
                              const now = store.getSnapshot().edits.get(source.key);
                              if (now !== undefined) {
                                store.edit(source.key, { ...now, left: true });
                              }
                            }
                      }
                      onChange={(next) => {
                        store.edit(source.key, {
                          ...edit,
                          values: new Map(edit.values).set(field.name, next),
                          tried: undefined,
                        });
                      }}
                    />
                  );
                })}
                {slot === '' || type?.signInRequired === true ? null : (
                  <Checkbox
                    label="Send a sign-in"
                    checked={edit.slot !== ''}
                    onCheckedChange={(on) => {
                      store.edit(source.key, { ...edit, slot: on ? slot : '', tried: undefined });
                    }}
                  />
                )}
                {settingOf(datasource, 'url') === (edit.values.get('url') ?? '') ? null : (
                  <Text as="p" variant="caption" tone="muted">
                    A new address forgets the sign-in. Change it again after saving.
                  </Text>
                )}
                <div className={styles.foot}>
                  <Button
                    onClick={() => {
                      if (edit.tried?.running === true) {
                        page.stop();
                      }

                      store.edit(source.key, undefined);
                    }}
                  >
                    Cancel
                  </Button>
                  <Button
                    variant="primary"
                    disabledReason={
                      working ?? (edit.name.trim() === '' ? 'Give it a name.' : wrong)
                    }
                    onClick={save}
                  >
                    Save
                  </Button>
                </div>
              </Stack>
            </SectionCard>
          </div>
        )}
        <div className={styles.columns}>
          <div className={styles.step}>
            <Stack gap={12}>
              <SectionCard title="Last test" pad>
                {tried === undefined ? (
                  <Text tone="muted">Not tested since Omniview started.</Text>
                ) : (
                  <TestOutcome
                    form={form}
                    tried={tried}
                    asking={page.asking}
                    onChoose={
                      edit === undefined
                        ? undefined
                        : (field, value) => {
                            store.edit(source.key, {
                              ...edit,
                              values: new Map(edit.values).set(field, value),
                              tried: undefined,
                            });
                          }
                    }
                  />
                )}
              </SectionCard>
              <UsedBy
                snapshot={page.snapshot}
                provider={keeper.target}
                datasource={datasource.id}
                connections={page.connections}
                names={page.state.names}
                busy={page.busy}
                actions={actions}
              />
            </Stack>
          </div>
          <div className={styles.aside}>
            <Stack gap={12}>
              {kinds.length === 0 ? null : (
                <Stack gap={8}>
                  <Text as="h3" variant="title">
                    What it gives
                  </Text>
                  <GivesStrip gives={kinds} />
                </Stack>
              )}
              <Stack gap={8}>
                <Text as="h3" variant="title">
                  Address and sign-in
                </Text>
                <KeyValue
                  labelWidth={96}
                  rows={[
                    { label: 'Address', value: nameOf(address), mono: true },
                    { label: 'Sign-in', value: signIn ?? 'None' },
                    { label: 'Plugin', value: nameOf(keeper.provider.name) },
                  ]}
                />
                {slot === '' ? null : (
                  <div>
                    <Button disabledReason={working} onClick={change}>
                      Change sign-in
                    </Button>
                  </div>
                )}
              </Stack>
            </Stack>
          </div>
        </div>
      </Stack>
      {asking === undefined ? null : (
        <Question
          of="draft"
          title="Discard your changes?"
          icon="pencil"
          tier="plain"
          tone="danger"
          message={`What you changed of ${name} is not saved.`}
          confirmLabel="Discard"
          onCancel={() => {
            setAsking(undefined);
          }}
          onConfirm={() => {
            setAsking(undefined);
            leave();
          }}
        />
      )}
    </section>
  );
}
