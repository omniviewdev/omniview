// An optional prop is `T | undefined` to the compiler. The table already says it is optional, so drop the `undefined` member.
// Only a member at the top level goes: `(x: string | undefined) => void` keeps its own.
export function withoutUndefined(type: string) {
  const members: string[] = [];
  let depth = 0;
  let quote = '';
  let start = 0;
  for (let index = 0; index < type.length; index++) {
    const char = type[index];
    if (quote) {
      if (char === '\\') index++;
      else if (char === quote) quote = '';
    } else if (char === '"' || char === "'") quote = char;
    else if ('([{<'.includes(char)) depth++;
    else if (')]}'.includes(char) || (char === '>' && type[index - 1] !== '=')) depth--;
    else if (char === '|' && depth === 0) {
      members.push(type.slice(start, index).trim());
      start = index + 1;
    }
  }
  members.push(type.slice(start).trim());
  const kept = members.filter((member) => member !== 'undefined');
  if (kept.length === members.length || kept.length === 0) return type;
  const [only] = kept;
  // A lone function type was parenthesised only to sit beside `undefined`.
  return kept.length === 1 && only.startsWith('(') && only.endsWith(')') && wraps(only)
    ? only.slice(1, -1)
    : kept.join(' | ');
}

// True when the first parenthesis of `text` closes at its last character.
function wraps(text: string) {
  let depth = 0;
  for (let index = 0; index < text.length; index++) {
    if (text[index] === '(') depth++;
    else if (text[index] === ')' && --depth === 0) return index === text.length - 1;
  }
  return false;
}
