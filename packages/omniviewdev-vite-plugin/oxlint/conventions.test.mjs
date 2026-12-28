import { describe, it } from 'node:test';
import { RuleTester } from 'oxlint/plugins-dev';
import { memberOrdering, namingConvention } from './conventions.mjs';

RuleTester.describe = describe;
RuleTester.it = it;

const tester = new RuleTester({
  languageOptions: { sourceType: 'module', parserOptions: { lang: 'ts' } },
});
const bad = (code, ...messageIds) => ({
  code,
  errors: messageIds.map((messageId) => ({ messageId })),
});

tester.run('naming-convention', namingConvention, {
  valid: [
    'const value = 1; const MAX_SIZE = 2; const ThemeContext = 3; const __typename = 4; const trailing_ = 5;',
    'function useThing() {} const Component = () => null;',
    'const payload = { resource_key: 1, tail_lines: 2, "Retry-After": 3, "core::v1::Pod": 4, 1: 5, run_me: "x" };',
    'class Store { count = 0; #secret = 1; static LIMIT = 2; _cache() {} get size() { return 1; } constructor(readonly name: string) {} }',
    'type Shape = { snake_field: string; onChange: () => void }; interface Thing {} enum Colour { dark_red }',
    'function f<T, TValue, K2>(snake_parameter: T) { return snake_parameter; }',
    'const { snake_source: renamed } = payload;',
    'import { some_name } from "x"; type Mapped<T> = { [key_name in keyof T]: T[key_name] };',
  ],
  invalid: [
    bad('const snake_value = 1;', 'value'),
    bad('const A__B = 1;', 'value'),
    bad('const { snake_value } = payload;', 'value'),
    bad('const [first_item] = list;', 'value'),
    bad('function snake_function() {}', 'value'),
    bad('const a = function snake_function() {};', 'value'),
    bad(
      'class Store { snake_field = 1; snake_method() {} get snake_get() { return 1; } }',
      'value',
      'value',
      'value',
    ),
    bad('class Store { constructor(private snake_property: string) {} }', 'value'),
    bad('const a = { snake_method() {} };', 'value'),
    bad('const a = { snake_arrow: () => 1 };', 'value'),
    bad('const a = { get snake_get() { return 1; } };', 'value'),
    bad('const a = { Mixed_Case: 1 };', 'wireKey'),
    bad('type Shape = { snake_call(): void; snake_handler: () => void };', 'value', 'value'),
    bad('type snake_type = string;', 'type'),
    bad('interface lower {}', 'type'),
    bad('class HTMLThing {}', 'type'),
    bad('enum snake_enum {}', 'type'),
    bad('function f<t_value>() {}', 'type'),
  ],
});

tester.run('member-ordering', memberOrdering, {
  valid: [
    'interface Props { [key: string]: unknown; name: string; new (): Props; run(): void }',
    'class Store { static a = 1; static b() {} c = 2; private d = 3; constructor() {} e() {} private f() {} }',
    'class Store { run() {} get size() { return 1; } set size(v) {} }',
    'type Shape = { name: string; run(): void };',
  ],
  invalid: [
    bad('interface Props { run(): void; name: string }', 'order'),
    bad('type Shape = { run(): void; name: string };', 'order'),
    bad('type Shape = { name: string; [key: string]: unknown };', 'order'),
    bad('class Store { run() {} value = 1 }', 'order'),
    bad('class Store { value = 1; static other = 2 }', 'order'),
    bad('class Store { private a = 1; b = 2 }', 'order'),
    bad('class Store { private a() {} b() {} }', 'order'),
    bad('class Store { run() {} constructor() {} }', 'order'),
    bad('const Store = class { run() {} value = 1 };', 'order'),
    bad('abstract class Store { abstract a(): void; b() {} }', 'order'),
    bad('class Store { a() {} @logged() b() {} }', 'order'),
    bad('class Store { a = 1; @logged() b = 2 }', 'order'),
    // An arrow function in a field is a method.
    bad('class Store { run = () => 1; value = 1 }', 'order'),
  ],
});
