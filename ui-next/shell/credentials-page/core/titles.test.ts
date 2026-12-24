import { describe, expect, it } from 'vitest';
import { fieldLabel, inSentence, typeTitle } from './titles';
import { TYPE_WORDS } from './words';

describe('typeTitle', () => {
  it('says the host\'s word for each type the table has, AWS included', () => {
    expect(typeTitle('core.aws-credentials/v1')).toBe('AWS credentials');
    for (const [id, word] of Object.entries(TYPE_WORDS)) {
      expect(typeTitle(id), id).toBe(word);
    }
  });

  it('reads any other id as words: the name of the type, in sentence case, with the acronyms in capitals', () => {
    expect(typeTitle('delta.login/v1')).toBe('Login');
    expect(typeTitle('vendor.odd/v1')).toBe('Odd');
    expect(typeTitle('vendor.aws-session/v1')).toBe('AWS session');
    expect(typeTitle('acme.api-key/v1')).toBe('API key');
    expect(typeTitle('acme.ssh_host_key/v1')).toBe('SSH host key');
    expect(typeTitle('acme.accessKeyId/v1')).toBe('Access key ID');
  });

  it('says the version where it is not the first, so that two versions of a type are two titles', () => {
    expect(typeTitle('vendor.custom/v2')).toBe('Custom v2');
    expect(typeTitle('vendor.custom/v1')).toBe('Custom');
  });

  it('reads an id that is not of the shape too, and never gives an empty title for an id', () => {
    expect(typeTitle('plain')).toBe('Plain');
    expect(typeTitle('a.b.c-d/v1')).toBe('C d');
    expect(typeTitle('___')).toBe('___');
    expect(typeTitle('')).toBe('');
  });

  it('does not take a part of a word for an acronym', () => {
    expect(typeTitle('acme.identity/v1')).toBe('Identity');
    expect(typeTitle('acme.cache-key/v1')).toBe('Cache key');
  });

  it('is not fooled by the names an object has', () => {
    expect(typeTitle('constructor')).toBe('Constructor');
    expect(typeTitle('__proto__')).toBe('Proto');
    expect(typeTitle('toString')).toBe('To string');
  });
});

describe('fieldLabel', () => {
  it.each([
    ['access_key_id', 'Access key ID'],
    ['secret_access_key', 'Secret access key'],
    ['session_token', 'Session token'],
    ['username', 'Username'],
    ['password', 'Password'],
    ['private_key', 'Private key'],
    ['certificate_chain', 'Certificate chain'],
    ['token_type', 'Token type'],
    ['accessKeyId', 'Access key ID'],
    ['API_URL', 'API URL'],
    ['HTTPServer', 'HTTP server'],
    ['x509_chain', 'X.509 chain'],
    ['oauth_token', 'OAuth token'],
    ['valid-ca', 'Valid CA'],
    ['école', 'École'],
  ])('reads %s as %s', (name, label) => {
    expect(fieldLabel(name)).toBe(label);
  });

  it('keeps a name that has no word in it, and names the names an object has', () => {
    expect(fieldLabel('___')).toBe('___');
    expect(fieldLabel('')).toBe('');
    expect(fieldLabel('constructor')).toBe('Constructor');
    expect(fieldLabel('__proto__')).toBe('Proto');
  });

  it('is not changed by what a name does not say: a whole word that holds an acronym is not one', () => {
    expect(fieldLabel('identity')).toBe('Identity');
    expect(fieldLabel('cache_key')).toBe('Cache key');
    expect(fieldLabel('pattern')).toBe('Pattern');
  });
});

describe('inSentence', () => {
  it('lowers the first letter of a label that is words, and keeps one that begins with an acronym', () => {
    expect(inSentence('Username')).toBe('username');
    expect(inSentence('Access key ID')).toBe('access key ID');
    expect(inSentence('AWS region')).toBe('AWS region');
    expect(inSentence('ID token')).toBe('ID token');
    expect(inSentence('X.509 chain')).toBe('X.509 chain');
    expect(inSentence('')).toBe('');
  });
});
