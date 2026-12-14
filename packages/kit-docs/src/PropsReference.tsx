import { Fragment } from 'react';
import type { PropGroup } from '../scripts/props';

// An optional prop is `T | undefined` to the compiler. The table already says it is optional, so drop the `undefined` member.
// Only a member at the top level goes: `(x: string | undefined) => void` keeps its own.
function withoutUndefined(type: string) {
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
  return kept.length === 1 && only.startsWith('(') && only.endsWith(')') && wraps(only) ? only.slice(1, -1) : kept.join(' | ');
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

// Descriptions come from JSDoc, where a `backtick` pair marks code.
function Description({ text }: { text: string }) {
  if (!text) return '—';
  return text.split(/`([^`]+)`/).map((part, index) => (
    index % 2 === 1 ? <code key={index}>{part}</code> : <Fragment key={index}>{part}</Fragment>
  ));
}

export function PropsReference({ groups }: { groups: PropGroup[] }) {
  if (!groups.length) return <p>No public component prop reference.</p>;

  return (
    <div className="props-reference">
      {groups.map(({ name, props }) => {
        const hasDefault = props.some(({ defaultValue }) => defaultValue);
        return (
          <div className="props-group" key={name}>
            <h3>{name}</h3>
            {props.length === 0 ? <p>This component takes no props.</p> : (
              <div className="props-table-scroll" role="region" aria-label={`${name} props`} tabIndex={0}>
                <table className="props-table" aria-label={`${name} props`}>
                  <thead>
                    <tr>
                      <th scope="col" className="col-prop">Prop</th>
                      <th scope="col" className="col-type">Type</th>
                      <th scope="col" className="col-required">Required</th>
                      {hasDefault && <th scope="col" className="col-default">Default</th>}
                      <th scope="col">Description</th>
                    </tr>
                  </thead>
                  <tbody>
                    {props.map(({ name: prop, type, required, defaultValue, description }) => (
                      <tr key={prop}>
                        <th scope="row"><code>{prop}</code></th>
                        <td><code>{required ? type : withoutUndefined(type)}</code></td>
                        <td>{required ? 'Yes' : 'No'}</td>
                        {hasDefault && <td>{defaultValue ? <code>{defaultValue}</code> : '—'}</td>}
                        <td className="description"><Description text={description} /></td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
