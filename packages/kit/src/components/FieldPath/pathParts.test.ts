import { describe, expect, it } from 'vitest';
import { fitPath, parsePath, type FieldPathParts } from './pathParts';

const text = ({ lead, holder, bracket, domain, key, mid, leaf }: FieldPathParts) =>
  `${lead}${holder}${bracket ? `[${domain}${key}]` : ''}${mid}${leaf}`;
const at = (path: string, columns: number) => text(fitPath(parsePath(path), columns));

const WEBHOOK = 'webhooks[prometheusrulemutate.monitoring.coreos.com].clientConfig.caBundle';
const ANNOTATION = 'spec.template.metadata.annotations[tools.example.io/restartedAt]';

describe('a field path', () => {
  it('reads containers, the key with its domain, and the leaf, and loses nothing', () => {
    expect(parsePath(ANNOTATION)).toEqual({
      lead: 'spec.template.metadata.',
      holder: 'annotations',
      bracket: true,
      domain: 'tools.example.io/',
      key: 'restartedAt',
      mid: '',
      leaf: '',
    });
    expect(parsePath(WEBHOOK)).toMatchObject({
      holder: 'webhooks',
      mid: '.clientConfig.',
      leaf: 'caBundle',
    });
    for (const path of [WEBHOOK, ANNOTATION, 'spec.replicas', 'data[a.b]', 'a[b].c[d].e', 'x']) {
      expect(text(parsePath(path))).toBe(path);
    }
  });

  it('gives way in order: containers, then the holder, then the domain of the key, then the end of the key', () => {
    expect(at(ANNOTATION, ANNOTATION.length)).toBe(ANNOTATION);
    expect(at(ANNOTATION, 60)).toBe('…annotations[tools.example.io/restartedAt]');
    expect(at(ANNOTATION, 37)).toBe('…[tools.example.io/restartedAt]');
    expect(at(ANNOTATION, 20)).toBe('…[…/restartedAt]');
    expect(at(ANNOTATION, 12)).toBe('…[…/restar…]');
  });

  it('never cuts the leaf', () => {
    expect(at(WEBHOOK, 62)).toBe('webhooks[prometheusrulemutate.monitoring.coreos.com]….caBundle');
    expect(at(WEBHOOK, 30)).toBe('…[prometheusrulemu…]….caBundle');
    expect(at(WEBHOOK, 1)).toBe('…[p…]….caBundle');
    expect(at('spec.replicas', 3)).toBe('…replicas');
  });
});
