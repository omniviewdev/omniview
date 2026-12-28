import type { Value } from './domain.js';
import type { BodyKinds, PlainBody, PlainValue } from './value.js';

function tell(value: Value): { readonly body: PlainValue; readonly kinds?: BodyKinds } {
  switch (value.kind) {
    case 'null':
      return { body: null };
    case 'bool':
    case 'string':
      return { body: value.value };
    case 'timestamp':
      return { body: value.value, kinds: value.kind };
    case 'double':
      return { body: value.value, kinds: Number.isInteger(value.value) ? value.kind : undefined };
    case 'int64':
    case 'uint64': {
      const exact = Number.isSafeInteger(Number(value.value));
      return {
        body: exact ? Number(value.value) : value.value,
        kinds: exact && value.kind === 'int64' ? undefined : value.kind,
      };
    }

    case 'list':
    case 'map': {
      const told = Object.entries<Value>(value.value).map(
        ([name, item]) => [name, tell(item)] as const,
      );
      const kinds = told.flatMap(([name, item]) =>
        item.kinds === undefined ? [] : [[name, item.kinds] as const],
      );
      return {
        body:
          value.kind === 'list'
            ? told.map(([, item]) => item.body)
            : Object.fromEntries(told.map(([name, item]) => [name, item.body])),
        kinds: kinds.length === 0 ? undefined : Object.fromEntries(kinds),
      };
    }
  }
}

/** The body of a record as the host tells it to a window (`viewdata.NewPlainRecord`), for a test that stands in for the host. */
export function tellBody(value: Value): PlainBody {
  const { body, kinds } = tell(value);
  return kinds === undefined ? { body } : { body, bodyKinds: kinds };
}
