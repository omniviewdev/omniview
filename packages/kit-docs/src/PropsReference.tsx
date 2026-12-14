import { Fragment } from 'react';
import type { PropGroup } from '../scripts/props';
import { anchors } from './links';
import { withoutUndefined } from './propType';

// Descriptions come from JSDoc, where a `backtick` pair marks code.
function Description({ text }: { text: string }) {
  if (!text) return '—';
  return text.split(/`([^`]+)`/).map((part, index) => (
    index % 2 === 1 ? <code key={index}>{part}</code> : <Fragment key={index}>{part}</Fragment>
  ));
}

/** `target` is the prop an address points at (`#prop-onRowActivate`): its row, the first of that name, is marked and carries the anchor. */
export function PropsReference({ groups, target }: { groups: PropGroup[]; target?: string | undefined }) {
  if (!groups.length) return <p>No public component prop reference.</p>;
  const anchored = new Set<string>();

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
                    {props.map(({ name: prop, type, required, defaultValue, description }) => {
                      const first = !anchored.has(prop);
                      anchored.add(prop);
                      return (
                        <tr key={prop} id={first ? anchors.prop(prop) : undefined} data-target={first && prop === target ? '' : undefined}>
                          <th scope="row"><code>{prop}</code></th>
                          <td><code>{required ? type : withoutUndefined(type)}</code></td>
                          <td>{required ? 'Yes' : 'No'}</td>
                          {hasDefault && <td>{defaultValue ? <code>{defaultValue}</code> : '—'}</td>}
                          <td className="description"><Description text={description} /></td>
                        </tr>
                      );
                    })}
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
