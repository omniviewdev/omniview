import { ConnectionLabel } from '../../ConnectionLabel';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Button,
  Checkbox,
  Field,
  Notice,
  RovingGroup,
  Stack,
  Text,
  TextInput,
} from '@omniviewdev/kit';
import { samePlace } from '../found';
import {
  addressOf,
  addressProblem,
  fieldsOf,
  givesOf,
  hostOf,
  keyOf,
  makerOf,
  nameOf,
  plainSwitch,
  productName,
  slotOf,
  sourceKey,
  startsAnAddress,
  toldOf,
  wantsSignIn,
  type Product,
  type ProductField,
  wholeOf,
} from '../model';
import type { Page } from '../page';
import {
  forgetSecrets,
  NEW_DRAFT,
  signInOf,
  startOfDraft,
  type Draft,
  type Step,
  type Tried,
} from '../state';
import type { Datasource } from '../types';
import { refusedFields, sentenceOf, sharedWords } from '../words';
import { ChoiceCard } from './ChoiceCard';
import { useRefusal } from './refusal';
import { SignInFields, signInsOf } from './SignIn';
import { TestOutcome } from './TestOutcome';
import { TypeField } from './TypeFields';
import { readersOf } from './UsedBy';

// The four steps that add a source, without a frame: what each shows, what it can do and what it says once it is done. Cards frames them as a wizard, the Workbench as parts that close; neither holds anything of its own.

export const STEPS: ReadonlyArray<{ readonly id: Step; readonly label: string }> = [
  { id: 'type', label: 'Choose a type' },
  { id: 'address', label: 'Address and sign-in' },
  { id: 'test', label: 'Test' },
  { id: 'use', label: 'Use it for' },
];

/** The draft a product starts with: its own name, and no sign-in, or none chosen where it must have one. A credential is never chosen for a person. */
export function draftOf(page: Page, product: Product): Draft {
  const names = new Set(page.sources.map((source) => source.datasource.name));
  const base = productName(product);
  let name = base;
  for (let at = 2; names.has(name); at += 1) {
    name = `${base} ${String(at)}`;
  }

  // The only connection there is comes ticked: the last step says what its plugin is told, and the save is the yes.
  const [only, second] = readersOf(page.snapshot, page.connections, product.keeper.target);
  const share = new Set(
    only === undefined || second !== undefined
      ? []
      : [keyOf({ plugin: only.plugin, connection: only.key })],
  );
  return startOfDraft({
    ...NEW_DRAFT,
    product: product.key,
    step: 'address',
    name,
    signIn: product.type?.signInRequired === true ? '' : 'none',
    share,
  });
}

function datasourceOf(product: Product, draft: Draft): Datasource {
  const signs = signInOf(draft.signIn, draft.material, draft.name) !== null;
  // A product that tries a sign-in takes its slot with one and none without; another plugin's sign-in is bound to the slot after the save.
  const slot =
    product.type?.triesSignIn === true
      ? signs
        ? slotOf(product.form, product.type)
        : ''
      : slotOf(product.form, product.type);
  return {
    id: '',
    name: draft.name.trim(),
    type: product.type?.id ?? '',
    credentialSlot: slot,
    settings: fieldsOf(product.form, product.type).flatMap((field) => {
      const value = draft.values.get(field.name) ?? '';
      return value === '' ? [] : [{ name: field.name, value }];
    }),
  };
}

/** The words of a draft's sign-in: a saved one's label, the name of a typed one, or none. */
function signInWords(page: Page, product: Product, draft: Draft): string {
  if (draft.signIn === 'none' || draft.signIn === '') {
    return 'None';
  }

  return draft.signIn.startsWith('new:')
    ? 'New sign-in'
    : (signInsOf(page.credentials, product).find((choice) => choice.value === draft.signIn)
        ?.label ?? 'Saved');
}

/** Everything the step on screen is drawn from, for a frame of either layout. There is a draft while this is used. */
export function useAdding(page: Page, onSaved: (made: Datasource, product: Product) => void) {
  const { state, store, client } = page;
  const draft = state.draft!;
  const product = page.products.find((each) => each.key === draft.product);
  const step: Step = product === undefined ? 'type' : draft.step;
  const go = (next: Step) => {
    store.write(() => ({ step: next, refused: undefined }));
  };

  const overview = () => {
    forgetSecrets(store);
    store.set(() => ({ view: { kind: 'overview' } }));
  };

  const cancel = () => {
    // A test that runs is stopped with the draft it was of: nothing waits for it. So is a save whose question is still open, of which nothing was done.
    if (draft.tried?.running === true || draft.saving) {
      page.stop();
    }

    // Where nothing was typed for, the first source takes the focus: what was pressed goes with the steps.
    store.set(() => ({
      view: { kind: 'overview', from: page.ordered[0]?.key ?? '' },
      draft: undefined,
    }));
    page.way.leave();
  };

  const fields = product === undefined ? [] : fieldsOf(product.form, product.type);
  const datasource = product === undefined ? undefined : datasourceOf(product, draft);
  const wrong = fields
    .filter((field) => field.type === 'url')
    .map((field) => addressProblem(draft.values.get(field.name) ?? ''))
    .find((problem) => problem !== undefined);
  // An address that is not one is not repeated anywhere: it may hold a password.
  const address =
    product === undefined || datasource === undefined || wrong !== undefined
      ? ''
      : addressOf(product.form, datasource);
  const sent =
    draft.signIn === '' || draft.signIn === 'none' || product?.type?.triesSignIn !== true
      ? undefined
      : signInWords(page, product, draft);
  const typed = draft.signIn.startsWith('new:')
    ? page.credentials
        .declared(product?.keeper.target.plugin ?? '')
        ?.types.find((each) => each.id === draft.signIn.slice('new:'.length))
    : undefined;
  const empty = fields.filter(
    (field) =>
      field.required && field.type !== 'boolean' && (draft.values.get(field.name) ?? '') === '',
  );
  const precheck = useRefusal(
    client,
    product?.keeper.target,
    datasource,
    address,
    draft.precheck,
    (next) => {
      store.write(() => ({ precheck: next }));
    },
  );
  const refusal =
    product === undefined
      ? undefined
      : refusedFields(product.form, draft.tried?.result ?? precheck);
  const unmet = product === undefined ? undefined : refusedFields(product.form, precheck);
  const plain = unmet?.values().next().value;
  // A plain address of this computer or a private network is let through by its switch, which then stands at the address: off, it is the offer, and nothing is red.
  const offered = plainSwitch(address, fields, unmet, draft.values);
  // Nothing is said red of an address that is still being typed.
  const said =
    (draft.left === true || draft.tried !== undefined) &&
    (offered === undefined || draft.values.get(offered.name) === 'true');
  const setting = (field: ProductField) => (
    <TypeField
      key={field.name}
      field={field}
      value={draft.values.get(field.name) ?? ''}
      error={said ? refusal?.get(field.name) : undefined}
      onChange={(value) => {
        store.write((now) => ({
          values: new Map(now.values).set(field.name, value),
          tried: undefined,
        }));
      }}
    />
  );
  const signInNeeded =
    product?.type?.signInRequired === true &&
    product.type.triesSignIn &&
    (draft.signIn === '' || draft.signIn === 'none')
      ? 'Choose a sign-in.'
      : typed?.fields.some(
            (field) => field.required && (draft.material.get(field.name) ?? '') === '',
          ) === true
        ? 'Fill the sign-in.'
        : undefined;
  // A test needs the name, the address and the sign-in. Every other required setting may be one that the test offers the values of (the SDK holds a test to the addresses alone); a save needs them all.
  const untestable =
    draft.name.trim() === '' || empty.some((field) => field.type === 'url')
      ? 'Fill the required fields.'
      : (wrong ?? plain ?? signInNeeded);
  const later = empty
    .filter((field) => field.type !== 'url')
    .map((field) => nameOf(field.display))
    .join(' and ');
  const unsavable = untestable ?? (later === '' ? undefined : `${later} is needed first.`);

  /** Tries what the draft holds, with the value of one field that was just chosen. */
  const test = (chosen?: readonly [string, string]) => {
    if (product === undefined || datasource === undefined) {
      return;
    }

    const values = chosen === undefined ? draft.values : new Map(draft.values).set(...chosen);
    const current = chosen === undefined ? datasource : datasourceOf(product, { ...draft, values });

    const signIn =
      product.type?.triesSignIn === true
        ? signInOf(draft.signIn, draft.material, current.name)
        : null;
    const tried = signIn === null ? { ...current, credentialSlot: '' } : current;
    const asked = { host: wholeOf(hostOf(address)), signIn: sent ?? '', milliseconds: 0 };
    page.act(async (signal) => {
      store.write(() => ({
        step: 'test',
        values,
        tried: { asked, running: true },
        filled: undefined,
      }));
      const from = performance.now();
      let outcome: Tried;
      try {
        outcome = {
          asked: { ...asked, milliseconds: Math.round(performance.now() - from) },
          running: false,
          result: await client.trySource(product.keeper.target, tried, signIn, signal),
        };
      } catch (error) {
        outcome = { asked, running: false, refused: sentenceOf(error) };
      }

      // A test of values that were changed while it ran says nothing of these.
      store.write((now) => (now.tried?.asked === asked ? { tried: outcome } : {}));
    });
  };

  const save = () => {
    if (product === undefined || datasource === undefined) {
      return;
    }

    const signIn =
      product.type?.triesSignIn === true
        ? signInOf(draft.signIn, draft.material, datasource.name)
        : null;
    const share = readersOf(page.snapshot, page.connections, product.keeper.target)
      .filter((about) => draft.share.has(keyOf({ plugin: about.plugin, connection: about.key })))
      .map((about) => ({ about: { plugin: about.plugin, connection: about.key }, values: [] }));
    page.act(async (signal) => {
      store.write(() => ({ saving: true, refused: undefined }));
      const before = new Set(page.sources.map((source) => source.datasource.id));
      // What was found with an address, and saved with another, is not what the source is of.
      const used = (key: string): void => {
        const { found } = draft;
        if (found !== undefined && (found.address === '' || samePlace(found.address, address))) {
          page.usedFound(found.keys, key);
        }
      };

      let made: Datasource;
      try {
        made = await client.setUp(product.keeper.target, datasource, signIn, share, signal);
      } catch (error) {
        if (signal.aborted) {
          // The yes may have come as the Cancel was pressed: the list says what is saved.
          await page.reread(product.keeper.target);
          return;
        }

        store.write(() => ({ saving: false, refused: sentenceOf(error) }));
        // Whether it was saved may not be known: the list says, and one that was made is opened, so that no second one is.
        const after = await page.reread(product.keeper.target);
        const found = after?.find(
          (source) =>
            !before.has(source.datasource.id) && source.datasource.name === datasource.name,
        );
        if (found !== undefined && store.getSnapshot().view.kind === 'wizard') {
          store.set(() => ({ view: { kind: 'source', key: found.key }, draft: undefined }));
        }

        if (found !== undefined) {
          used(found.key);
        }

        return;
      }

      const key = sourceKey(product.keeper.target, made.id);
      used(key);

      store.set(({ view, tests, untested }) => ({
        // Who went on elsewhere while it ran stays there.
        view: view.kind === 'wizard' ? { kind: 'overview', from: key } : view,
        draft: undefined,
        tests: draft.tried === undefined ? tests : new Map(tests).set(key, draft.tried),
        untested: draft.tried?.result?.ok === true ? untested : new Set(untested).add(made.id),
      }));
      await page.reread(product.keeper.target);
      onSaved(made, product);
    });
  };

  const name = product === undefined ? '' : productName(product);
  const result = draft.tried?.result;
  const wanted = result !== undefined && wantsSignIn(result, draft.tried!.asked.signIn !== '');
  const passed = result?.ok === true && !wanted;
  const failed = draft.tried !== undefined && !draft.tried.running && !passed;
  const stopped = (at: string): boolean =>
    result?.checks?.some((check) => check.step === at && check.result === 'failed') === true;
  const refusedAddress =
    result?.issues.some(
      (issue) => product?.form.fields.find((field) => field.name === issue.field)?.type === 'url',
    ) === true;
  // The server offers what a setting may be: choosing one is the next thing to do, and nothing failed that a button mends.
  const offers =
    failed &&
    !wanted &&
    (result?.choices?.choices.length ?? 0) > 0 &&
    !stopped('answered') &&
    !stopped('signedIn');
  // One button leads, by the step that failed.
  const lead =
    !failed || offers
      ? undefined
      : wanted || stopped('signedIn')
        ? 'signIn'
        : stopped('answered') || refusedAddress
          ? 'address'
          : 'again';
  const working = page.busy ? 'Working' : undefined;
  const readers =
    product === undefined ? [] : readersOf(page.snapshot, page.connections, product.keeper.target);
  const shared = readers.filter((about) =>
    draft.share.has(keyOf({ plugin: about.plugin, connection: about.key })),
  );

  const title =
    step === 'type'
      ? 'What do you want to connect?'
      : step === 'address'
        ? `Where is your ${name}?`
        : step === 'test'
          ? wanted
            ? `${name} needs a sign-in`
            : offers
              ? 'Choose what to read'
              : failed && draft.tried?.refused !== undefined
                ? `${name} was not tested`
                : failed
                  ? `${name} did not pass the test`
                  : passed
                    ? `${name} works`
                    : `Testing ${name}`
          : 'Which connections use it?';
  const body = (
    <>
      {step === 'type' ? (
        <RovingGroup label="Type of source" gap={8} wrap align="stretch">
          {page.products.map((each) => (
            <ChoiceCard
              key={each.key}
              title={productName(each)}
              note={makerOf(each)}
              description={each.type === undefined ? undefined : nameOf(each.type.description)}
              icon={page.iconOf(each)}
              gives={givesOf(each.type?.kinds ?? [])}
              chosen={each.key === draft.product}
              onSelect={() => {
                // Who will read it was chosen before the type where a chart asked for the source: that stays.
                store.write((now) => {
                  if (now.product === each.key) {
                    return {};
                  }

                  // What was chosen stays; else what this product starts with, which is not what the one before did.
                  const made = draftOf(page, each);
                  return startOfDraft({
                    ...made,
                    step: 'type',
                    share: now.ticked === true ? now.share : made.share,
                    ticked: now.ticked,
                  });
                });
              }}
            />
          ))}
        </RovingGroup>
      ) : null}
      {step === 'address' && product !== undefined ? (
        <Stack gap={12}>
          <Stack gap={12}>
            <Text as="h3" variant="title">
              Where it is
            </Text>
            {draft.from === undefined ? null : (
              <Text as="p" variant="caption" tone="muted">
                {draft.from}
              </Text>
            )}
            {fields
              .filter((field) => field.type === 'url')
              .map((field) => {
                const value = draft.values.get(field.name) ?? '';
                return (
                  <TypeField
                    key={field.name}
                    field={field}
                    value={value}
                    error={
                      said
                        ? ((startsAnAddress(value) ? undefined : addressProblem(value)) ??
                          refusal?.get(field.name))
                        : undefined
                    }
                    onBlur={() => {
                      store.write(() => ({ left: true }));
                    }}
                    onChange={(next) => {
                      store.write((now) => ({
                        values: new Map(now.values).set(field.name, next),
                        tried: undefined,
                      }));
                    }}
                  />
                );
              })}
            {offered === undefined ? null : setting(offered)}
            <Field label="Name" required>
              <TextInput
                label="Name"
                value={draft.name}
                onValueChange={(value) => {
                  store.write(() => ({ name: value, tried: undefined }));
                }}
              />
            </Field>
            {fields.filter((field) => field.type !== 'url' && field !== offered).map(setting)}
          </Stack>
          {slotOf(product.form, product.type) === '' ||
          product.type?.triesSignIn !== true ? null : (
            <Stack gap={12}>
              <Text as="h3" variant="title">
                Sign-in
              </Text>
              <SignInFields
                snapshot={page.credentials}
                product={product}
                choice={draft.signIn}
                material={draft.material}
                onChoice={(signIn) => {
                  store.write(() => ({ signIn, material: new Map(), tried: undefined }));
                }}
                onMaterial={(field, value) => {
                  store.write((now) => ({
                    material: new Map(now.material).set(field, value),
                    tried: undefined,
                  }));
                }}
              />
            </Stack>
          )}
          {address === '' ? null : (
            <Text as="p" variant="caption" tone="muted">
              {`Test contacts ${wholeOf(hostOf(address))}${sent !== undefined ? ` and sends \u201c${sent}\u201d` : signInNeeded === undefined ? ' and sends no sign-in' : ''}.`}
            </Text>
          )}
        </Stack>
      ) : null}
      {step === 'test' && product !== undefined ? (
        draft.tried === undefined ? (
          <Text as="p" tone="muted">
            Nothing was tested since the last change.
          </Text>
        ) : (
          <TestOutcome
            form={product.form}
            tried={draft.tried}
            asking={page.asking}
            onChoose={(field, value) => {
              test([field, value]);
            }}
          />
        )
      ) : null}
      {step === 'use' && product !== undefined ? (
        <Stack gap={8}>
          {readers.length === 0 ? (
            <Text as="p" tone="muted">
              No connection can read it yet.
            </Text>
          ) : null}
          {readers.map((about) => {
            const key = keyOf({ plugin: about.plugin, connection: about.key });
            return (
              <Checkbox
                key={key}
                label={nameOf(about.name)}
                identity={connectionIdentity({
                  plugin: about.plugin,
                  key: about.key,
                  name: nameOf(about.name),
                })}
                checked={draft.share.has(key)}
                onCheckedChange={(on) => {
                  store.write((now) => {
                    const share = new Set(now.share);
                    if (on) {
                      share.add(key);
                    } else {
                      share.delete(key);
                    }

                    return { share, ticked: true };
                  });
                }}
              />
            );
          })}
          {shared.length === 0 ? null : (
            <Text as="p" variant="caption" tone="muted">
              {sharedWords(
                toldOf(product),
                shared.map((about) => nameOf(about.name)).join(', '),
                ', until you stop sharing',
              )}
            </Text>
          )}
        </Stack>
      ) : null}
      {draft.refused === undefined ? null : (
        <Notice tone="error" live="alert">
          {draft.refused}
        </Notice>
      )}
    </>
  );
  const back =
    step === 'type' || (failed && step === 'test') ? null : (
      <Button
        disabledReason={working}
        onClick={() => {
          go(step === 'address' ? 'type' : step === 'test' ? 'address' : 'test');
        }}
      >
        Back
      </Button>
    );
  const actions = (
    <>
      {step === 'type' ? (
        <Button
          variant="primary"
          disabledReason={product === undefined ? 'Choose a type.' : undefined}
          onClick={() => {
            go('address');
          }}
        >
          Next
        </Button>
      ) : null}
      {step === 'address' ? (
        <Button
          variant="primary"
          disabledReason={working ?? untestable}
          onClick={() => {
            test();
          }}
        >
          Test
        </Button>
      ) : null}
      {step === 'test' && failed ? (
        <>
          <Button
            disabledReason={unsavable}
            onClick={() => {
              go('use');
            }}
          >
            Save anyway
          </Button>
          {offers ? null : (
            <Button
              variant={lead === 'again' ? 'primary' : undefined}
              disabledReason={working ?? untestable}
              onClick={() => {
                test();
              }}
            >
              Test again
            </Button>
          )}
          {lead === 'signIn' ? (
            <Button
              variant="primary"
              onClick={() => {
                go('address');
              }}
            >
              Change sign-in
            </Button>
          ) : (
            <Button
              variant={lead === 'address' ? 'primary' : undefined}
              onClick={() => {
                go('address');
              }}
            >
              Change the address
            </Button>
          )}
        </>
      ) : null}
      {step === 'test' && (!failed || offers) ? (
        <Button
          variant="primary"
          disabledReason={
            working ??
            (offers ? 'Choose one from the list.' : passed ? unsavable : 'Test it first.')
          }
          onClick={() => {
            go('use');
          }}
        >
          Next
        </Button>
      ) : null}
      {step === 'use' ? (
        <Button
          variant="primary"
          disabledReason={working ?? unsavable}
          busy={draft.saving}
          onClick={save}
        >
          Save source
        </Button>
      ) : null}
    </>
  );
  const address_ = wholeOf(hostOf(address));
  const signs =
    product?.type?.triesSignIn === true ? signInWords(page, product, draft) : 'After saving';
  const tested =
    result === undefined || offers
      ? undefined
      : wanted
        ? 'Sign-in needed'
        : result.ok
          ? 'Passed'
          : 'Failed';
  /** What a step that is done says of itself, and what the whole draft holds so far. */
  const summaries: Readonly<Record<Step, string | undefined>> = {
    type: name,
    address: [address_, signs === 'None' || signs === 'After saving' ? '' : signs]
      .filter((each) => each !== '')
      .join(', '),
    test: tested,
    use: undefined,
  };
  return {
    draft,
    product,
    step,
    title,
    maker: product === undefined ? undefined : makerOf(product),
    body,
    back,
    actions,
    go,
    leave: overview,
    cancel,
    address: address_,
    signs,
    tested,
    gives: givesOf(product?.type?.kinds ?? []),
    shared:
      shared.length === 1 ? (
        <ConnectionLabel connection={{ ...shared[0], name: nameOf(shared[0].name) }} />
      ) : (
        shared.map((about) => nameOf(about.name)).join(', ')
      ),
    summaries,
  };
}
