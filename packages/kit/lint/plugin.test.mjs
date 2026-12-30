import { RuleTester } from 'oxlint/plugins-dev';
import { describe, it } from 'vitest';
import plugin from './plugin.mjs';

RuleTester.describe = describe;
RuleTester.it = it;
RuleTester.itOnly = it.only;

const tester = new RuleTester({
  languageOptions: { parserOptions: { lang: 'tsx' }, sourceType: 'module' },
});

tester.run('no-static-style', plugin.rules['no-static-style'], {
  valid: [
    { code: 'const a = <i style={{ "--c": color }} />;' },
    {
      code: 'const a = <i style={{ "--swatch": tokenVar("--ov-accent"), "--w": `${width}px` }} />;',
    },
    { code: 'const a = <i style={{ "--c": color } as CSSProperties} />;' },
    { code: 'const a = <i className={styles.root} />;' },
  ],
  invalid: [
    {
      code: 'const a = <i style={{ padding: 8 }} />;',
      errors: [{ messageId: 'notCustomProperty' }],
    },
    {
      code: 'const a = <i style={{ color: tone }} />;',
      errors: [{ messageId: 'notCustomProperty' }],
    },
    { code: 'const a = <i style={{ "--c": "red" }} />;', errors: [{ messageId: 'staticValue' }] },
    { code: 'const a = <i style={{ "--w": 12 * 2 }} />;', errors: [{ messageId: 'staticValue' }] },
    { code: 'const a = <i style={{ "--w": `12px` }} />;', errors: [{ messageId: 'staticValue' }] },
    { code: 'const a = <i style="padding: 8px" />;', errors: [{ messageId: 'notObject' }] },
    {
      code: 'const s = { padding: 8 }; const a = <i style={s} />;',
      errors: [{ messageId: 'notObject' }],
    },
    { code: 'const a = <i style={{ ...rest }} />;', errors: [{ messageId: 'notObject' }] },
    {
      code: 'const a = <i style={{ [name]: value }} />;',
      errors: [{ messageId: 'notCustomProperty' }],
    },
  ],
});

tester.run('closed-props', plugin.rules['closed-props'], {
  valid: [
    { code: 'interface TextProps extends DataAttributes { readonly variant?: string }' },
    {
      code: 'function Text({ variant, ...rest }: TextProps) { return <span {...dataAttributes(rest)} data-ov-variant={variant} />; }',
    },
    {
      code: 'import { menuTrigger as trigger } from "@omniviewdev/kit"; const a = <button {...trigger("actions")} />;',
    },
  ],
  invalid: [
    { code: 'interface P { className?: string }', errors: [{ messageId: 'restyleProp' }] },
    {
      code: 'interface P { readonly style?: CSSProperties }',
      errors: [{ messageId: 'restyleProp' }],
    },
    { code: 'type P = { className: string };', errors: [{ messageId: 'restyleProp' }] },
    {
      code: 'function T({ className, children }: P) { return null; }',
      errors: [{ messageId: 'restyleProp' }],
    },
    { code: 'function T({ style }: P) { return null; }', errors: [{ messageId: 'restyleProp' }] },
    {
      code: 'interface P extends HTMLAttributes<HTMLDivElement> {}',
      errors: [{ messageId: 'attributeTypes' }],
    },
    {
      code: 'interface P extends React.HTMLAttributes<HTMLDivElement> {}',
      errors: [{ messageId: 'attributeTypes' }],
    },
    { code: 'type P = ComponentProps<"div">;', errors: [{ messageId: 'attributeTypes' }] },
    {
      code: 'type P = ComponentPropsWithoutRef<"button"> & { a: 1 };',
      errors: [{ messageId: 'attributeTypes' }],
    },
    {
      code: 'function T(props: P) { return <div {...props} />; }',
      errors: [{ messageId: 'spread' }],
    },
    {
      code: 'function T({ a, ...rest }: P) { return <div {...rest} />; }',
      errors: [{ messageId: 'spread' }],
    },
    {
      code: 'const menuTrigger = () => props; const a = <button {...menuTrigger()} />;',
      errors: [{ messageId: 'spread' }],
    },
    {
      code: 'import { menuTrigger } from "./Other"; const a = <button {...menuTrigger()} />;',
      errors: [{ messageId: 'spread' }],
    },
    {
      code: 'import { menuTrigger } from "@omniviewdev/kit"; function A(menuTrigger) { return <button {...menuTrigger()} />; }',
      errors: [{ messageId: 'spread' }],
    },
  ],
});

tester.run('no-restyle', plugin.rules['no-restyle'], {
  valid: [
    { code: 'import { Text } from "@omniviewdev/kit"; const a = <Text variant="body" />;' },
    {
      code: 'import { Text } from "@omniviewdev/kit"; const a = <main className={styles.window} style={{ "--c": c }} />;',
    },
    { code: 'import { Text } from "./Other"; const a = <Text className="x" />;' },
  ],
  invalid: [
    {
      code: 'import { Stack } from "@omniviewdev/kit"; const a = <Stack className={styles.x} />;',
      errors: [{ messageId: 'restyle', data: { name: 'className', component: 'Stack' } }],
    },
    {
      code: 'import { Text as T } from "@omniviewdev/kit"; const a = <T style={{ "--c": c }} />;',
      errors: [{ messageId: 'restyle', data: { name: 'style', component: 'T' } }],
    },
  ],
});

tester.run('no-boxed-icon-button', plugin.rules['no-boxed-icon-button'], {
  valid: [
    { code: 'const a = <IconButton icon="copy" label="Copy" />;' },
    { code: 'const a = <IconButton icon="copy" label="Copy" variant="primary" />;' },
    { code: 'const a = <Button variant="secondary">Copy</Button>;' },
  ],
  invalid: [
    {
      code: 'const a = <IconButton icon="copy" label="Copy" variant="secondary" />;',
      errors: [{ messageId: 'boxed' }],
    },
  ],
});

tester.run('no-raw-token-string', plugin.rules['no-raw-token-string'], {
  valid: [{ code: "const a = tokenVar('--ov-bg-window');" }],
  invalid: [
    // Only tokenVar() checks the name: no other call takes a literal one.
    { code: "const a = css('--ov-bg-window');", errors: [{ messageId: 'raw' }] },
    { code: 'const a = `var(--ov-${name})`;', errors: [{ messageId: 'raw' }] },
  ],
});

tester.run('one-clock', plugin.rules['one-clock'], {
  valid: [
    { code: "const said = timeText(at, 'near');" },
    { code: 'const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;' },
    { code: "const many = count.toLocaleString('en-US'); const iso = new Date(at).toISOString();" },
  ],
  invalid: [
    'const F = new Intl.DateTimeFormat(undefined, {});',
    'const a = new Date(at).toLocaleTimeString();',
    'const a = date.toLocaleDateString("en-US");',
    'const a = new Date(at).toLocaleString();',
  ].map((code) => ({ code, errors: [{ messageId: 'clock' }] })),
});

tester.run('no-hand-made-identity', plugin.rules['no-hand-made-identity'], {
  valid: [
    { code: 'const a = <Avatar identity={connectionIdentity(connection)} />;' },
    { code: 'const word = "connected"; const other = `type:${plugin}/${type}`;' },
    { code: 'const line = "conn: refused"; const other = `conn: ${reason}`;' },
    { code: 'import { Avatar } from "@omniviewdev/kit"; const a = <Avatar {...props} />;' },
    { code: 'import { Avatar } from "@omniviewdev/kit"; const a = <Avatar person="Ada" />;' },
    { code: 'import { Avatar } from "./people"; const a = <Avatar name="Ada" />;' },
    {
      code: 'const tab = { identity: { title, name } }; const a = <Row visual={{ visual, name }} />;',
    },
  ],
  invalid: [
    {
      code: 'const a = <Avatar identity={{ visual: `${PREFIX}:${id}`, name }} />;',
      errors: [{ messageId: 'handMade' }],
    },
    {
      code: 'const row = { identity: named ? { visual, name } : undefined };',
      errors: [{ messageId: 'handMade' }],
    },
    { code: 'const key = `conn:${plugin}/${id}`;', errors: [{ messageId: 'handMade' }] },
    { code: 'const key = "conn:" + plugin;', errors: [{ messageId: 'handMade' }] },
    {
      code: 'import { connectionVisualKey } from "@omniviewdev/runtime/ui/v2";',
      errors: [{ messageId: 'handMade' }],
    },
    {
      code: 'import { avatarColorOf, type AvatarShape, type TabTooltipConnection } from "@omniviewdev/kit";',
      errors: [{ messageId: 'handMade' }, { messageId: 'handMade' }, { messageId: 'handMade' }],
    },
    {
      code: 'import { Avatar } from "@omniviewdev/kit"; const a = <Avatar name="north" shape="square" color="red" />;',
      errors: [{ messageId: 'handMade' }],
    },
    {
      code: 'import { Avatar as Tile } from "@omniviewdev/kit"; const a = <Tile name="north" />;',
      errors: [{ messageId: 'handMade' }],
    },
    {
      code: 'import * as Kit from "@omniviewdev/kit"; const a = <Kit.Avatar name="north" />;',
      errors: [{ messageId: 'handMade' }],
    },
    {
      code: 'import { Avatar } from "../Avatar"; const a = <Avatar name="north" />;',
      errors: [{ messageId: 'handMade' }],
    },
    {
      code: 'const key = runtime.connectionVisualKey(plugin, id); const color = Kit["avatarColorOf"](name);',
      errors: [{ messageId: 'handMade' }, { messageId: 'handMade' }],
    },
  ],
});
