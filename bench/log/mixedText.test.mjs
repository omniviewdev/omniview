// node --test bench/log/mixedText.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';
import {
  GIANT_MARK,
  giantText,
  lengthenLines,
  MAX_LENGTH,
  MIN_LENGTH,
  mixedLength,
  mixedText,
} from './page/mixedText.ts';

const BASE = 'request 3fa91c handled in 12ms';

test('mixedLength: every line is 80 to 2,000 characters, the same for the same line, and the lengths are spread over the range', () => {
  const lengths = Array.from({ length: 20_000 }, (_, index) => mixedLength(index + 1));
  assert.ok(lengths.every((length) => length >= MIN_LENGTH && length <= MAX_LENGTH));
  assert.deepEqual(
    lengths.slice(0, 50),
    Array.from({ length: 50 }, (_, index) => mixedLength(index + 1)),
  );
  const share = (test) => lengths.filter(test).length / lengths.length;
  assert.ok(share((length) => length < 160) > 0.15, 'short lines are a good part of the log');
  assert.ok(share((length) => length > 1000) > 0.15, 'long lines are a good part of the log');
  assert.ok(
    Math.min(...lengths) < 90 && Math.max(...lengths) > 1900,
    'the range is used to its ends',
  );
});

test('mixedText: the line keeps the text the feed made and is padded to its length with printable ASCII, no tab and no escape', () => {
  for (let seq = 1; seq <= 2000; seq += 1) {
    const text = mixedText(BASE, seq);
    assert.ok(text.startsWith(BASE));
    assert.equal(text.length, Math.max(mixedLength(seq), BASE.length));
    assert.match(text, /^[\x20-\x7e]+$/);
    assert.equal(mixedText(BASE, seq), text);
  }
});

test("mixedText: a text longer than its length is left as it is (the feed's long lines are not cut)", () => {
  const long = 'x'.repeat(700);
  for (let seq = 1; seq <= 200; seq += 1) {
    assert.ok(mixedText(long, seq).startsWith(long));
    assert.ok(mixedText(long, seq).length >= 700);
  }
});

test('giantText: exactly the bytes asked for, ASCII, with its mark at the head so that the row can be found', () => {
  const text = giantText(2 ** 20);
  assert.equal(text.length, 2 ** 20);
  assert.equal(new TextEncoder().encode(text).length, 2 ** 20);
  assert.ok(text.startsWith(GIANT_MARK));
  assert.doesNotMatch(text, /[\t\n\r]/);
  assert.equal(giantText(100).length, 100);
});

test('lengthenLines: the lines the feed makes are the lines of mixedText, and a feed that has no makeLine is an error and not a run of short lines', () => {
  let made = 0;
  const feed = {
    makeLine: (at) => ({
      seq: (made += 1),
      source: 's',
      timestamp: String(at),
      text: 'request ab handled',
      level: 'info',
    }),
  };
  lengthenLines(feed);
  const line = feed.makeLine(5);
  assert.equal(line.seq, 1);
  assert.equal(line.timestamp, '5');
  assert.equal(line.text, mixedText('request ab handled', 1));
  assert.throws(() => lengthenLines({}), /makeLine/);
});
