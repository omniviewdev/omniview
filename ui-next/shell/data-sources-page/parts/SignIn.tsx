import { Field, SecretInput, Select, TextInput } from '@omniviewdev/kit';
import { credentialsFor } from '../../credentials-page/core/bindings';
import type { CredentialsSnapshot } from '../../credentials-page/store';
import { nameOf, type Product, slotOf } from '../model';
import type { SignInChoice } from '../state';

/** What a product can be signed in with: the saved credentials that fit its slot, a new one of each type the slot takes, or none. */
export function signInsOf(
  snapshot: CredentialsSnapshot,
  product: Product,
): ReadonlyArray<{ readonly value: SignInChoice; readonly label: string }> {
  const plugin = product.keeper.target.plugin;
  const declared = snapshot.declared(plugin);
  const slot = declared?.slots.find((each) => each.name === slotOf(product.form, product.type));
  const saved =
    slot === undefined
      ? []
      : credentialsFor(snapshot.rows, plugin, slot).map((row) => ({
          value: `saved:${row.id}`,
          label: nameOf(row.label),
        }));
  const made = (slot?.accepts ?? []).flatMap((id) => {
    const type = declared?.types.find((each) => each.id === id);
    return type === undefined ? [] : [{ value: `new:${id}`, label: `New: ${nameOf(type.word)}` }];
  });
  return [
    ...saved,
    ...made,
    ...(product.type?.signInRequired === true ? [] : [{ value: 'none', label: 'No sign-in' }]),
  ];
}

type Props = {
  readonly snapshot: CredentialsSnapshot;
  readonly product: Product;
  readonly choice: SignInChoice;
  readonly material: ReadonlyMap<string, string>;
  readonly onChoice: (choice: SignInChoice) => void;
  readonly onMaterial: (field: string, value: string) => void;
};

export function SignInFields({ snapshot, product, choice, material, onChoice, onMaterial }: Props) {
  const type = choice.startsWith('new:')
    ? snapshot
        .declared(product.keeper.target.plugin)
        ?.types.find((each) => each.id === choice.slice('new:'.length))
    : undefined;
  return (
    <>
      <Field label="Sign in with" required={product.type?.signInRequired === true}>
        <Select
          value={choice}
          onValueChange={onChoice}
          options={signInsOf(snapshot, product)}
          placeholder="Choose a sign-in"
        />
      </Field>
      {type?.fields.map((field) => (
        <Field
          key={field.name}
          label={field.label}
          required={field.required}
          help={field.help || undefined}
        >
          {field.secret ? (
            <SecretInput
              label={field.label}
              presence="unset"
              changed={material.has(field.name)}
              onValueChange={(value) => {
                onMaterial(field.name, value);
              }}
            />
          ) : (
            <TextInput
              label={field.label}
              value={material.get(field.name) ?? ''}
              onValueChange={(value) => {
                onMaterial(field.name, value);
              }}
              mono
            />
          )}
        </Field>
      ))}
    </>
  );
}
