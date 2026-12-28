import { readDependencies } from '@omniviewdev/runtime/internal/bundle-v1';
import { describe, expect, it } from 'vitest';
import { systemJs } from './systemjs';

// The pre-flight reads a bundle's text; SystemJS links what the text registers when it runs. Each sample here is run the way the loader runs a file
// (`new Function('System', source)`, then `getRegister`), and the names read from the text must be the names SystemJS was given.

const F = 'function(){return{execute:function(){}}}';

type Registry = { getRegister: (url: string) => readonly unknown[] | undefined };

function linked(source: string): unknown {
  const Constructor = systemJs.constructor as new () => Registry;
  const registry = new Constructor();
  new Function('System', source)(registry);
  return registry.getRegister('http://localhost/entry.js')?.[0];
}

describe('the names read are the names SystemJS links', () => {
  it.each([
    ['a plain registration', `System.register(["react"],${F});`],
    [
      'a banner comment that shows a registration',
      `/*! System.register(["@acme/old"], fn) */\nSystem.register(["react"],${F});`,
    ],
    [
      'a line comment that shows a registration',
      `// System.register(["@acme/old"], fn)\nSystem.register(["react"],${F});`,
    ],
    [
      'a string that shows a registration before the real one',
      `var note='System.register([])';System.register(["@acme/old"],${F});`,
    ],
    [
      'a comment that shows an empty list before the real one',
      `/* System.register([]) */System.register(["@acme/old"],${F});`,
    ],
    [
      'a template that shows a registration',
      `var note=\`\${'x'} System.register([])\`;System.register(["react"],${F});`,
    ],
    ['space before the parenthesis', `System . register  (\n["react"],${F});`],
    ['a comment between the words', `System/**/.register/* a */(/* b */["react"],${F});`],
    [
      'a regular expression that holds a quote before it',
      `var quote=/'/g,other=/[/"\`]/;System.register(["react"],${F});`,
    ],
    [
      'a regular expression after a condition',
      `var a="";if(a)/"/.test(a);System.register(["react"],${F});`,
    ],
    [
      'divisions before it',
      `var a=4,b=a++/2,c=(a)/2,d=[a][0]/2;System.register(["react"],${F});var e='/';`,
    ],
    ['two anonymous registrations', `System.register(["a"],${F});System.register(["b"],${F});`],
    [
      'a named registration after an anonymous one',
      `System.register(["a"],${F});System.register("x",["b"],${F});`,
    ],
    ['two named registrations', `System.register("x",["a"],${F});System.register('y',["b"],${F});`],
    [
      'a name written as a template',
      `System.register(\`x\`,["a"],${F});System.register(["b"],${F});`,
    ],
    [
      'a registration inside another',
      'System.register(["react"],function(){return{execute:function(){System.register(["b"],function(){})}}});',
    ],
    [
      'an appended script that mentions one',
      `System.register(["react"],${F});\n;(function(){var css="font-family: BlinkMacSystemFont; /* System.register([]) */";})();`,
    ],
    [
      'a registration in a function that runs at once',
      `!function(){System.register(["react"],${F})}();`,
    ],
    ['the escapes of the ascii charset', `System.register(["./\\xDCbersicht-Ab1.js"],${F});`],
    ['an escaped quote', `System.register(['./it\\'s-Ab1.js'],${F});`],
    ['a name the minifier writes as a template', `System.register([\`react\`,\`./a.js\`],${F});`],
    ['comments inside the list', `System.register([/* "x" ] */"react",// "y"\n"./a.js"],${F});`],
    [
      'a named registration in grouping parentheses',
      `(System.register("widget",["a"],${F})); System.register(["b"],${F});`,
    ],
    [
      'a named registration in an array',
      `[System.register("x",["a"],${F})];System.register(["b"],${F});`,
    ],
    [
      'a named registration in a block',
      `if(1){System.register("x",["a"],${F})}System.register(["b"],${F});`,
    ],
    [
      'a named registration in a function that does not run',
      `var u=function(){System.register("x",["x"],${F})};System.register(["a"],${F});`,
    ],
    [
      'a registration in a declared function after the real one',
      `System.register(["a"],${F});function u(){System.register(["x"],${F})}`,
    ],
    [
      'a registration in an arrow body',
      `System.register(["a"],${F});var u=()=>{System.register(["x"],${F})};`,
    ],
    [
      "a registration that is an arrow's whole body",
      `System.register(["a"],${F});var u=()=>System.register(["x"],${F});`,
    ],
    [
      'a registration in a method',
      `System.register(["a"],${F});var o={m(){System.register(["x"],${F})}};`,
    ],
    [
      'a registration in a class',
      `System.register(["a"],${F});class C extends Object{m=System.register(["x"],${F})}`,
    ],
    [
      "a named registration after an arrow's body ends",
      `var u=()=>0,v=System.register("x",["a"],${F});System.register(["b"],${F});`,
    ],
    [
      'a registration after a method named as a keyword',
      `var p=Promise.resolve();p.catch(function(){}),System.register("x",["a"],${F});System.register(["b"],${F});`,
    ],
    ['a name on continued lines', `System.register(["./a\\\nb.js","./c\\\r\nd.js"],${F});`],
    [
      'a template that holds a heading of slashes',
      'System.register(["react"],function(){return{execute:function(){return `\n////////\n// File System\n////////\n`}}});',
    ],
  ])('%s', (_, source) => {
    const given = linked(source);

    expect(given).toBeDefined();
    expect(readDependencies(source)).toEqual(given);
  });
});
