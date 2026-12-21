---
"@omniviewdev/kit": minor
---

New part `SchemaForm`: a form drawn from a schema's fields, for an object a page did not shape. The caller owns the draft and the errors; the form keeps no store, makes no call and sends nothing itself: it reports the next draft at every change and the draft to `onSubmit`.

- Takes a neutral field model (`SchemaFormField`: name, label, types, format, enum, required, read-only, write-only, deprecated, default, description, applicability and its conditions, children, list items), a draft and field errors by JSON Pointer.
- Draws writable fields only: read-only fields are not drawn. A write-only field is a secret input and its default is never drawn or kept. A default is the placeholder of any other field and is never put in the draft. A conditional field is drawn while one of its conditions holds in the draft; the value of a field that is not drawn stays in the draft. A field it cannot edit, or a value that is not what the schema says, is named and left alone. Members of the draft that no field describes are kept.
- The field model, the draft and the errors are untrusted. Each is read once, level by level, into plain data of the form's own within `SCHEMA_FORM_BUDGETS` (5,000 fields, 32 levels, 1,048,576 characters of model text, 256 choices; a draft of 50,000 values, 64 levels and 2,097,152 characters; 256 errors). Own enumerable data members only: a getter is refused and never runs, no inherited member is read, and an inconsistent shape is refused with a sentence that says where, never narrowed. A model or a draft over a budget is refused whole. Text a caller wrote is drawn with a control or bidi formatting character as its escape. The draft the form hands out is frozen and shares what did not change with the draft before it.
- A submit with a required field empty, or the text of a number that is not one, is held back with the focus on the first such field. Enter in a text field and the submit command report the draft.
- `NumberInput` gains `placeholder`.

Exports `SchemaForm`, `SCHEMA_FORM_BUDGETS` and the types `SchemaFormProps`, `SchemaFormSubmit`, `SchemaFormField`, `SchemaFormItem`, `SchemaFormValue`, `SchemaFormObject`, `SchemaFormBudgets`, `FormClause`, `FormCondition`, `FormFieldType`, `FormPath` and `FormScalar`.
