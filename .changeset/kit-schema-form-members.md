---
"@omniviewdev/kit": minor
---

`SchemaForm` takes the inputs a schema leaves open:

- `SchemaFormItem.additional` (and the `additional` prop for the top) takes members by name, as JSON Schema `additionalProperties` does: a row of a name and a value for each, with Add and Remove. A name is checked (not empty, not a field of the object, not used twice, a member named `__proto__` is a member); its value is one value (text, a number, a choice, or any JSON value) and counts against `SCHEMA_FORM_BUDGETS.controls`. Under a write-only field the members by name are not edited.
- A field with no `types` takes any JSON value, typed as JSON text and checked as it is typed; a number in it that a JavaScript number cannot keep exactly is refused, never rounded, and a text longer than `SCHEMA_FORM_BUDGETS.valueText` is refused before it is read.
- A whole number past the safe-integer range (`1000000000000000100`, held by a JavaScript number as `1000000000000000128`) is refused in a number field and in a JSON value.
- An error under a write-only field is drawn as "This value was not accepted." even when the field has nothing the form draws.
- An empty text is a value, apart from no value: emptying a text field keeps `""`, and an optional field that has a value (an optional object or list that is there too) has an Unset command that takes the member away, with the text, rows and errors the form held under it. A list emptied of the elements the person added is absent again when the caller's draft did not have it.
- Choices whose labels would read alike (`""` and `"(empty)"`) are written as JSON strings.
- A text field of several lines submits with Ctrl+Enter or Cmd+Enter.
