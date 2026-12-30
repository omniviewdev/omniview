import {
  Button,
  Field,
  FormActions,
  ListRows,
  Notice,
  SectionCard,
  Select,
  Sheet,
  TextInput,
  type ListRow,
} from '@omniviewdev/kit';
import { useEffect, useState } from 'react';
import {
  claimWords,
  hasIssuedProblems,
  inputChoices,
  pluginsFor,
  problemsOfIssued,
  requestOf,
  tierWords,
  type IssuedDraft,
  type IssuerFacts,
} from './core/issuers';
import type { Declared, SlotDeclaration } from './core/entry';
import type { Presentation } from './core/presentation';
import { NO_SLOTS } from './core/slots';
import type { Row } from './core/types';
import { FORM, ISSUED } from './core/words';
import type { CandidateAnswer, CredentialsStore } from './store';
import { useHeldDraft } from '../useHeldDraft';

// The form that makes an issued credential: a recipe of what an issuer offers, for a plugin whose connections will use it. Kit `Sheet`, in the order a person decides: the issuer (the ones the host does not serve are listed, with why, and cannot be chosen), the plugin it is
// for (only a plugin with a slot that takes what the issuer makes), the candidate (asked of the issuer when the issuer is chosen, which may take as long as the host's deadline, fail in the host's fixed words, and be tried again), the issuer's own settings and the credentials it
// reads, the name and the longest lease. Everything the issuer says is plain text, drawn as text. Nothing is issued by making the recipe: the issuer is asked for a lease when a connection that uses the credential starts, and the main area says so once the host kept it. What was
// typed stays when the host refuses, and no secret is in this form at all: the credentials an issuer reads are chosen, not typed.

type IssuedSheetProps = {
  /** The plugins a credential may be made for: running, and read without a problem. */
  readonly offering: ReadonlyArray<{ readonly id: string; readonly name: string }>;
  /** Every credential the page holds: the ones an issuer reads are the issuer's plugin's. */
  readonly rows: readonly Row[];
  /** What a plugin that runs declares, as the page read it: the slots that take what an issuer makes. */
  readonly declared: (plugin: string) => Declared | undefined;
  /** Every plugin that runs was asked, so that one with no slot for it is known to have none. */
  readonly declaredAll: boolean;
  /** What a type is called to a person. */
  readonly words: Presentation;
  readonly store: Pick<CredentialsStore, 'candidates' | 'createIssued' | 'issuers'>;
  /** The issuer chosen in the gallery before the sheet was opened, by its key, or empty. */
  readonly initialIssuer: string;
  readonly onClose: () => void;
};

/** What a person has typed or chosen, when nothing yet. */
const NOTHING: ReadonlyMap<string, string> = new Map();

/** The longest name, in bytes, the host keeps of a credential's label. */
const LABEL_BYTES = 256;

export function IssuedSheet({
  offering,
  rows,
  declared,
  declaredAll,
  words,
  store,
  initialIssuer,
  onClose,
}: IssuedSheetProps) {
  // `null` while the host is read, `undefined` when it could not say.
  const [issuers, setIssuers] = useState<readonly IssuerFacts[] | undefined | null>(null);
  const [issuerKey, setIssuerKey] = useState(initialIssuer);
  const [plugin, setPlugin] = useState('');
  const [candidate, setCandidate] = useState('');
  const [label, setLabel] = useState('');
  const [leaseChoice, setLeaseChoice] = useState('0');
  const [seconds, setSeconds] = useState('');
  const [parameters, setParameters] = useState(NOTHING);
  const [inputs, setInputs] = useState(NOTHING);
  const [attempt, setAttempt] = useState(0);
  const [answered, setAnswered] = useState<
    { readonly key: string; readonly answer: CandidateAnswer } | undefined
  >(undefined);
  const [tried, setTried] = useState(false);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string | undefined>(undefined);
  const slotsOf = (id: string): readonly SlotDeclaration[] => declared(id)?.slots ?? NO_SLOTS;

  useEffect(() => {
    let live = true;
    void store.issuers().then((read) => {
      if (live) {
        setIssuers(read);
      }
    });
    return () => {
      live = false;
    };
  }, [store]);

  const issuer =
    issuers === null || issuers === undefined
      ? undefined
      : issuers.find((candidate_) => candidate_.key === issuerKey);
  const served = issuer?.serving === true ? issuer : undefined;
  // What the issuer offers is asked when it is chosen, and again when the person asks again: an answer belongs to the ask it answered, so that a slow answer to a ask that was given up is never shown for another.
  const asked = served === undefined ? '' : `${served.key}#${String(attempt)}`;
  useEffect(() => {
    if (served === undefined) {
      return undefined;
    }

    let live = true;
    const controller = new AbortController();
    void store.candidates(served, controller.signal).then((answer) => {
      if (live && answer.kind !== 'cancelled') {
        setAnswered({ key: asked, answer });
      }
    });
    return () => {
      live = false;
      controller.abort();
    };
  }, [served, asked, store]);

  const answer = answered?.key === asked ? answered.answer : undefined;
  const plugins = served === undefined ? [] : pluginsFor(served, offering, slotsOf);
  const takers = plugins.filter((candidate_) => candidate_.takes);
  const chosenPlugin =
    plugins.find((candidate_) => candidate_.id === plugin && candidate_.takes) ??
    (takers.length === 1 ? takers[0] : undefined);
  const choicesOf = (accepts: readonly string[]): readonly Row[] =>
    served === undefined ? [] : inputChoices(rows, served.plugin, accepts);
  const choicesFor = (input: string): readonly Row[] =>
    choicesOf(served?.inputs.find((declared) => declared.name === input)?.accepts ?? []);
  const draft: IssuedDraft = {
    plugin: chosenPlugin?.id ?? '',
    candidate,
    label,
    lease: leaseChoice === 'custom' ? seconds : leaseChoice,
    parameters,
    inputs,
  };
  const problems =
    served === undefined ? undefined : problemsOfIssued(served, draft, choicesFor, LABEL_BYTES);
  // What was typed: the name, the lease's seconds and a setting that is not as its issuer starts it.
  const typedInto =
    label !== '' ||
    seconds !== '' ||
    [...parameters].some(
      ([name, value]) =>
        value !== (served?.parameters.find((parameter) => parameter.name === name)?.initial ?? ''),
    );
  useHeldDraft(typedInto ? (label.trim() === '' ? ISSUED.title : label.trim()) : undefined);
  const issuerName = (id: string): string => offering.find((entry) => entry.id === id)?.name ?? id;

  const blocked =
    issuers === null
      ? ISSUED.reading
      : issuers === undefined
        ? ISSUED.unread
        : issuers.length === 0
          ? ISSUED.nothing
          : served === undefined
            ? ISSUED.choose.issuer
            : !declaredAll
              ? ISSUED.reading
              : chosenPlugin === undefined
                ? takers.length === 0
                  ? ISSUED.noSlot
                  : ISSUED.choose.plugin
                : answer === undefined
                  ? ISSUED.candidates.asking
                  : answer.kind === 'failed'
                    ? ISSUED.candidates.failed
                    : candidate === '' ||
                        (answer.kind === 'ok' &&
                          !answer.candidates.some((offered) => offered.key === candidate))
                      ? ISSUED.choose.candidate
                      : undefined;

  const chooseIssuer = (next: string): void => {
    // Another issuer is another set of settings and inputs, and another list of candidates: what was typed or chosen for the one is not carried to the other.
    setIssuerKey(next);
    setCandidate('');
    setParameters(
      new Map(
        (issuers === null || issuers === undefined
          ? []
          : (issuers.find((listed) => listed.key === next)?.parameters ?? [])
        )
          .filter((parameter) => parameter.initial !== '')
          .map((parameter): [string, string] => [parameter.name, parameter.initial]),
      ),
    );
    setInputs(NOTHING);
    setFailure(undefined);
  };

  const submit = (): void => {
    setTried(true);
    if (
      pending ||
      blocked !== undefined ||
      served === undefined ||
      chosenPlugin === undefined ||
      problems === undefined ||
      hasIssuedProblems(problems)
    ) {
      return;
    }

    setPending(true);
    setFailure(undefined);
    void store.createIssued(chosenPlugin.id, requestOf(served, draft)).then((why) => {
      setPending(false);
      if (why === undefined) {
        onClose();
      } else {
        setFailure(why);
      }
    });
  };

  // Cancel waits for the host as Close and Escape do: a sheet that went while its recipe was being made could not show the host's refusal, and the end would come to a page that has no sheet to close.
  const cancel = (): void => {
    if (!pending) {
      onClose();
    }
  };

  const candidateRows: readonly ListRow[] =
    answer?.kind === 'ok'
      ? answer.candidates.map((offered) => ({
          id: offered.key,
          title: offered.label,
          detail: [
            offered.provenance,
            offered.tier === undefined ? '' : tierWords(offered.tier),
            ...offered.claims.map(claimWords),
          ]
            .filter((part) => part !== '')
            .join(' \u00b7 '),
          selected: offered.key === candidate,
          onActivate: () => {
            setCandidate(offered.key);
          },
        }))
      : [];

  return (
    <Sheet
      title={ISSUED.title}
      icon="key-round"
      size="standard"
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="issued"
      data-ov-form={issuers?.length ? 'issuer' : undefined}
      footer={
        <FormActions
          cancel={{ label: 'Cancel', onSelect: cancel }}
          primary={{
            label: ISSUED.confirm,
            onSelect: submit,
            busy: pending,
            disabledReason: blocked,
          }}
        />
      }
    >
      {issuers === null ? <Notice tone="info">{ISSUED.reading}</Notice> : null}
      {issuers === undefined ? <Notice tone="error">{ISSUED.unread}</Notice> : null}
      {issuers?.length === 0 ? <Notice tone="info">{ISSUED.nothing}</Notice> : null}
      {issuers === null || issuers === undefined || issuers.length === 0 ? null : (
        <>
          <SectionCard title={ISSUED.sections.issuer} level={3} pad>
            <Field
              label={ISSUED.fields.issuer}
              required
              help={
                issuer === undefined || issuer.description === '' ? undefined : issuer.description
              }
            >
              <Select
                value={issuer?.key ?? ''}
                onValueChange={chooseIssuer}
                options={issuers.map((listed) => ({
                  value: listed.key,
                  label: `${issuerName(listed.plugin)} \u00b7 ${listed.title} \u00b7 ${words.typeTitle(listed.produces)}${listed.serving ? '' : ` (${ISSUED.reasons[listed.reason] ?? ISSUED.reasons.unknown ?? ''})`}`,
                  disabled: !listed.serving,
                }))}
                placeholder={ISSUED.pick.issuer}
              />
            </Field>
            {served === undefined ? null : (
              <Field
                label={ISSUED.fields.plugin}
                required
                help={takers.length === 0 && declaredAll ? ISSUED.noSlot : undefined}
              >
                <Select
                  value={chosenPlugin?.id ?? ''}
                  onValueChange={setPlugin}
                  options={plugins.map((listed) => ({
                    value: listed.id,
                    label: listed.name,
                    disabled: !listed.takes,
                  }))}
                  placeholder={ISSUED.pick.plugin}
                />
              </Field>
            )}
          </SectionCard>
          {served === undefined ? null : (
            <SectionCard title={ISSUED.sections.candidate} level={3} pad>
              {answer === undefined ? (
                <Notice tone="info">{ISSUED.candidates.asking}</Notice>
              ) : null}
              {answer?.kind === 'failed' ? (
                <>
                  <Notice tone="error" data-cu-part="candidates-failed">
                    {answer.text}
                  </Notice>
                  <Button
                    size="compact"
                    onClick={() => {
                      setAttempt((current) => current + 1);
                    }}
                  >
                    {ISSUED.candidates.retry}
                  </Button>
                </>
              ) : null}
              {answer?.kind === 'ok' && answer.candidates.length === 0 ? (
                <Notice tone="info">{ISSUED.candidates.none}</Notice>
              ) : null}
              {candidateRows.length === 0 ? null : (
                <ListRows label="Candidates" rows={candidateRows} />
              )}
            </SectionCard>
          )}
          {served === undefined || served.parameters.length === 0 ? null : (
            <SectionCard title={ISSUED.sections.settings} level={3} pad>
              {served.parameters.map((parameter) => {
                const problem = tried ? problems?.parameters.get(parameter.name) : undefined;
                const value = parameters.get(parameter.name) ?? '';
                const change = (next: string): void => {
                  setParameters((current) => new Map(current).set(parameter.name, next));
                };

                // A value the issuer's choices do not list (a default of its own, or one carried over) is still what the field holds, and it says so.
                const held =
                  value === '' || parameter.choices.some((choice) => choice.value === value)
                    ? parameter.choices
                    : [...parameter.choices, { value, label: value }];
                const hint = parameter.placeholder === '' ? undefined : parameter.placeholder;
                return (
                  <Field
                    key={parameter.name}
                    label={parameter.label}
                    required={parameter.required}
                    aside={parameter.format === '' ? undefined : parameter.format}
                    help={parameter.help === '' ? undefined : parameter.help}
                    lane
                    message={problem === undefined ? undefined : { kind: 'error', text: problem }}
                  >
                    {parameter.choices.length === 0 ? (
                      <TextInput value={value} onValueChange={change} placeholder={hint} />
                    ) : (
                      <Select
                        value={value}
                        onValueChange={change}
                        options={
                          parameter.required ? held : [{ value: '', label: FORM.none }, ...held]
                        }
                        placeholder={hint ?? (parameter.required ? FORM.choose : undefined)}
                      />
                    )}
                  </Field>
                );
              })}
            </SectionCard>
          )}
          {served === undefined || served.inputs.length === 0 ? null : (
            <SectionCard title={ISSUED.sections.reads} level={3} pad>
              {served.inputs.map((input) => {
                const choices = choicesFor(input.name);
                const problem = tried ? problems?.inputs.get(input.name) : undefined;
                return (
                  <Field
                    key={input.name}
                    label={input.title}
                    required
                    help={
                      choices.length === 0
                        ? ISSUED.noInput
                        : input.description === ''
                          ? undefined
                          : input.description
                    }
                    lane
                    message={problem === undefined ? undefined : { kind: 'error', text: problem }}
                  >
                    <Select
                      value={inputs.get(input.name) ?? ''}
                      onValueChange={(next) => {
                        setInputs((current) => new Map(current).set(input.name, next));
                      }}
                      options={choices.map((row) => ({
                        value: row.id,
                        label: row.attention ? `${row.label} \u00b7 ${row.face.word}` : row.label,
                      }))}
                      placeholder={ISSUED.pick.input}
                    />
                  </Field>
                );
              })}
            </SectionCard>
          )}
          {served === undefined ? null : (
            <SectionCard title={ISSUED.sections.credential} level={3} pad>
              <Field
                label={ISSUED.fields.name}
                required
                lane
                message={
                  tried && problems?.label !== undefined
                    ? { kind: 'error', text: problems.label }
                    : undefined
                }
              >
                <TextInput value={label} onValueChange={setLabel} />
              </Field>
              <Field label={ISSUED.fields.lease}>
                <Select
                  value={leaseChoice}
                  onValueChange={setLeaseChoice}
                  options={[...ISSUED.leases, ISSUED.custom]}
                />
              </Field>
              {leaseChoice === 'custom' ? (
                <Field
                  label={ISSUED.fields.seconds}
                  required
                  lane
                  message={
                    problems?.lease !== undefined && (tried || seconds !== '')
                      ? { kind: 'error', text: problems.lease }
                      : undefined
                  }
                >
                  <TextInput value={seconds} onValueChange={setSeconds} />
                </Field>
              ) : null}
            </SectionCard>
          )}
        </>
      )}
      {failure === undefined ? null : <Notice tone="error">{failure}</Notice>}
    </Sheet>
  );
}
