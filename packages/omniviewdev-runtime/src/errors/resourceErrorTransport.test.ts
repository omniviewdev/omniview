import { readFile } from 'node:fs/promises';
import { classOf } from './failureClass';
import { parseAppError } from './parseAppError';

const corpusPath = process.env.C02_ERROR_CORPUS;
if (process.env.CI && !corpusPath) {
  throw new Error(
    'C02_ERROR_CORPUS is required in CI; generate the actual Go transport corpus before running this test.',
  );
}

it.skipIf(!corpusPath)(
  'decodes the actual SDK→gRPC→host error corpus without changing meaning',
  async () => {
    const corpus = JSON.parse(await readFile(corpusPath!, 'utf8')) as Array<{
      wire: string;
      code: string;
      class: string;
      type: string;
      status: number;
    }>;
    expect(new Set(corpus.map((item) => item.code))).toEqual(
      new Set([
        'FORBIDDEN',
        'UNAUTHORIZED',
        'INVALID_REQUEST',
        'UNSUPPORTED',
        'PARTIAL_RESULT',
        'RESOURCE_LIMIT',
        'RESET_REQUIRED',
        'PROVIDER_ERROR',
        'CANCELLED',
        'CREDENTIAL_STORE_UNREADABLE',
        'CREDENTIAL_RECORD_DAMAGED',
        'CREDENTIAL_REMOVAL_LIST_UNUSABLE',
        'CREDENTIAL_ISSUER_UNAVAILABLE',
        'CREDENTIAL_UNUSABLE',
      ]),
    );
    const hostWords = [
      'CREDENTIAL_STORE_UNREADABLE',
      'CREDENTIAL_RECORD_DAMAGED',
      'CREDENTIAL_REMOVAL_LIST_UNUSABLE',
      'CREDENTIAL_ISSUER_UNAVAILABLE',
      'CREDENTIAL_UNUSABLE',
    ];
    for (const item of corpus) {
      const error = parseAppError(new Error(item.wire));
      expect(error.code).toBe(item.code);
      expect(error.class).toBe(item.class);
      expect(
        classOf(item.code),
        'the class the runtime gives the code when no envelope of the host came with it',
      ).toBe(item.class);
      expect(error.type).toBe(item.type);
      expect(error.status).toBe(item.status);
      expect(error.requestId).toBeTruthy();
      if (['FORBIDDEN', 'UNAUTHORIZED', 'PROVIDER_ERROR', ...hostWords].includes(item.code))
        expect(JSON.stringify(error)).not.toContain('secret');
      if (hostWords.includes(item.code)) {
        // The words of these classes are the host's, and the parser shows them for the code alone: what a provider says under the code,
        // which is the part of the wire that the host's own envelope does not have, never reaches the user.
        const fromProvider = parseAppError({
          code: item.code,
          title: 'secret-title',
          message: 'secret-detail',
        });
        expect(fromProvider.title).toBe(error.title);
        expect(fromProvider.detail).toBe(error.detail);
      }
    }
  },
);
