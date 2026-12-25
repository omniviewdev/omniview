import { describe, expect, it } from 'vitest';
import { failureText } from './failure';

describe('the text of a failure', () => {
  it.each([
    ['rpc error: code = Unavailable desc = connection error: desc = "transport: Error while dialing"', 'Connection lost'],
    ['open the archive: rpc error: code = DeadlineExceeded desc = context deadline exceeded', 'No answer in time'],
    ['rpc error: code = Unknown desc = dial tcp 10.0.0.1:443: connect: connection refused', 'Connection lost'],
    ['rpc error: code = Internal desc = The archive is full.', 'The archive is full.'],
    ['rpc error: code = Internal desc = ', 'Failed'],
    ['Get "https://10.0.0.1/list": context deadline exceeded', 'No answer in time'],
  ])('is our words, and keeps what was said: %s', (said, text) => {
    expect(failureText(said)).toEqual({ text, raw: said });
  });

  it('is itself where it was made for a person', () => {
    expect(failureText('The archive did not answer in time.')).toEqual({ text: 'The archive did not answer in time.' });
  });
});
