import { describe, expect, it } from 'vitest';
import { lex, nameOf, nextOf, type LexMode } from './lexer';

// The pieces of a statement as the history's lexer reads them: what is a word, a name in backticks, a string, a number, a parameter, a comment, and what is a character the language has no use for. A piece is shown as `kind:text`, and `*` after the kind says that
// the text ends before it does.

const pieces = (text: string, mode?: LexMode): string[] =>
  lex(text, mode).tokens.map(
    (token) => `${token.kind}${token.open ? '*' : ''}:${text.slice(token.start, token.end)}`,
  );

describe('the words of a statement', () => {
  it('start with a letter or an underscore and go on with letters, digits and underscores, in any script', () => {
    expect(pieces('MATCH _x1 Übung 世界2 a_b')).toEqual([
      'word:MATCH',
      'word:_x1',
      'word:Übung',
      'word:世界2',
      'word:a_b',
    ]);
  });

  it('end at what is no letter, digit or underscore, and a digit does not start one', () => {
    expect(pieces('n.name')).toEqual(['word:n', 'punct:.', 'word:name']);
    expect(pieces('1n')).toEqual(['number:1', 'word:n']);
  });

  it('are the same whatever their case, and are not keywords here: the grammar says which words are', () => {
    expect(pieces('match Match MATCH')).toEqual(['word:match', 'word:Match', 'word:MATCH']);
  });
});

describe('a name in backticks', () => {
  it('holds any character, and two backticks in a row are one that belongs to the name', () => {
    expect(pieces('(n:`acme:/widgets`)')).toEqual([
      'punct:(',
      'word:n',
      'punct::',
      'name:`acme:/widgets`',
      'punct:)',
    ]);
    expect(pieces('`odd``name` x')).toEqual(['name:`odd``name`', 'word:x']);
    expect(pieces('`( ) // \' "`')).toEqual(['name:`( ) // \' "`']);
  });

  it('is its text with the backticks taken off and each pair of them one', () => {
    const text = 'a `odd``name` `plain` `open';
    const read = lex(text).tokens;

    expect(
      read.filter((token) => token.kind === 'name').map((token) => nameOf(text, token)),
    ).toEqual(['odd`name', 'plain', 'open']);
    expect(
      read.filter((token) => token.kind === 'word').map((token) => nameOf(text, token)),
    ).toEqual(['a']);
  });

  it('is open when the text ends before its closing backtick, and the text ends inside it', () => {
    expect(pieces('(n:`acme')).toEqual(['punct:(', 'word:n', 'punct::', 'name*:`acme']);
    expect(lex('(n:`acme').mode).toBe('name');
    expect(lex('`a` b').mode).toBe('root');
  });
});

describe('a string', () => {
  it('is in single or double quotes, and a backslash escapes the character after it', () => {
    expect(pieces('\'a b\' "c d"')).toEqual(["string:'a b'", 'string:"c d"']);
    expect(pieces("'it\\'s' x")).toEqual(["string:'it\\'s'", 'word:x']);
    expect(pieces('"say \\"hi\\"" x')).toEqual(['string:"say \\"hi\\""', 'word:x']);
  });

  it('holds what looks like a comment, a name or a pattern', () => {
    expect(pieces("'// not a comment' `x`")).toEqual(["string:'// not a comment'", 'name:`x`']);
    expect(pieces("'(x:Widget)'")).toEqual(["string:'(x:Widget)'"]);
  });

  it('is open when the text ends before its closing quote, in the mode of the quote it opened with', () => {
    expect(pieces("x = 'abc")).toEqual(['word:x', 'punct:=', "string*:'abc"]);
    expect(lex("'abc").mode).toBe('single');
    expect(lex('"abc').mode).toBe('double');
    expect(lex("'abc\\").mode).toBe('single');
  });
});

describe('a comment', () => {
  it('is `//` to the end of the line, and the line break is not part of it, whichever the line break', () => {
    expect(pieces('a // b\nc')).toEqual(['word:a', 'comment:// b', 'word:c']);
    expect(pieces('a // b\r\nc')).toEqual(['word:a', 'comment:// b', 'word:c']);
    expect(pieces('a // b\rc')).toEqual(['word:a', 'comment:// b', 'word:c']);
  });

  it('is `/* */`, over as many lines as it takes, and is open when it is never closed', () => {
    expect(pieces('a /* b\nc */ d')).toEqual(['word:a', 'comment:/* b\nc */', 'word:d']);
    expect(pieces('a /* b')).toEqual(['word:a', 'comment*:/* b']);
    expect(lex('a /* b').mode).toBe('comment');
    expect(pieces('/**/ x')).toEqual(['comment:/**/', 'word:x']);
  });

  it('is not one inside a string or a name', () => {
    expect(pieces("'a /* b' `c // d`")).toEqual(["string:'a /* b'", 'name:`c // d`']);
  });
});

describe('a number and a parameter', () => {
  it('is digits, a decimal part and an exponent, and a range is two numbers around two points', () => {
    expect(pieces('12 1.5 1e3 1E+3 2.5e-2')).toEqual([
      'number:12',
      'number:1.5',
      'number:1e3',
      'number:1E+3',
      'number:2.5e-2',
    ]);
    expect(pieces('*1..4')).toEqual(['punct:*', 'number:1', 'punct:..', 'number:4']);
    expect(pieces('1.')).toEqual(['number:1', 'punct:.']);
  });

  it('is a parameter when it is `$` and its name, which may be empty while it is typed', () => {
    expect(pieces('$name $n1 $')).toEqual(['param:$name', 'param:$n1', 'param:$']);
  });
});

describe('punctuation', () => {
  it('is one character, or two when two are one operator', () => {
    expect(pieces('(a)-[r]->(b)<-[:t]-(c)')).toEqual([
      'punct:(',
      'word:a',
      'punct:)',
      'punct:-',
      'punct:[',
      'word:r',
      'punct:]',
      'punct:->',
      'punct:(',
      'word:b',
      'punct:)',
      'punct:<-',
      'punct:[',
      'punct::',
      'word:t',
      'punct:]',
      'punct:-',
      'punct:(',
      'word:c',
      'punct:)',
    ]);
    expect(pieces('a<>b <= >= != =~ ..')).toEqual([
      'word:a',
      'punct:<>',
      'word:b',
      'punct:<=',
      'punct:>=',
      'punct:!=',
      'punct:=~',
      'punct:..',
    ]);
    expect(pieces('{a: 1, b | c} ; * + / % ^')).toEqual([
      'punct:{',
      'word:a',
      'punct::',
      'number:1',
      'punct:,',
      'word:b',
      'punct:|',
      'word:c',
      'punct:}',
      'punct:;',
      'punct:*',
      'punct:+',
      'punct:/',
      'punct:%',
      'punct:^',
    ]);
  });

  it('is invalid for a character the language has no use for, which stays where it is', () => {
    expect(pieces('a # b @ c ? d \\ e ~ f & g ‘')).toEqual([
      'word:a',
      'invalid:#',
      'word:b',
      'invalid:@',
      'word:c',
      'invalid:?',
      'word:d',
      'invalid:\\',
      'word:e',
      'invalid:~',
      'word:f',
      'invalid:&',
      'word:g',
      'invalid:‘',
    ]);
    expect(pieces('a ! b')).toEqual(['word:a', 'invalid:!', 'word:b']);
  });

  it('is not made of the spaces between pieces, whatever they are', () => {
    expect(pieces(' \t a \u00a0 b\n')).toEqual(['word:a', 'word:b']);
  });
});

describe('a line that starts inside a token the line before it left open', () => {
  it('begins with the rest of the token, and goes on with what follows it', () => {
    expect(pieces('still */ x', 'comment')).toEqual(['comment:still */', 'word:x']);
    expect(pieces("rest' x", 'single')).toEqual(["string:rest'", 'word:x']);
    expect(pieces('rest" x', 'double')).toEqual(['string:rest"', 'word:x']);
    expect(pieces('rest` x', 'name')).toEqual(['name:rest`', 'word:x']);
    expect(lex('still */ x', 'comment').mode).toBe('root');
  });

  it('is still inside it when the line holds no end of it, and is that token for the whole line', () => {
    expect(pieces('still', 'comment')).toEqual(['comment*:still']);
    expect(lex('still', 'comment').mode).toBe('comment');
    expect(pieces('a "b" c', 'single')).toEqual(['string*:a "b" c']);
    expect(lex('a "b" c', 'single').mode).toBe('single');
    expect(pieces('', 'name')).toEqual([]);
    expect(lex('', 'name').mode).toBe('name');
  });

  it('is read as a statement is read whole, whichever way it is cut into lines: a token that crosses a line break is one piece for each line', () => {
    const text = "MATCH (n:`a\nb`) // c\nRETURN 'd\n\ne' /* f\ng */ LIMIT 1";
    const whole = lex(text).tokens.flatMap((token) =>
      text
        .slice(token.start, token.end)
        .split('\n')
        .filter((segment) => segment !== '')
        .map((segment) => `${token.kind}:${segment}`),
    );
    const cut: string[] = [];
    let mode: LexMode = 'root';
    for (const line of text.split('\n')) {
      const read = lex(line, mode);
      cut.push(
        ...read.tokens.map((token) => `${token.kind}:${line.slice(token.start, token.end)}`),
      );
      mode = read.mode;
    }

    expect(cut).toEqual(whole);
    expect(whole).toContain('name:`a');
    expect(whole).toContain('name:b`');
    expect(whole).toContain('comment:g */');
    expect(mode).toBe('root');
  });
});

describe('what follows a name', () => {
  it('skips whitespace and comments, not punctuation, quotes or the end of the draft', () => {
    const after = (text: string) => nextOf(text, lex(text).tokens, 0);
    expect(after('count \t(n)')).toBe('(');
    expect(after('count // call\r\n(n)')).toBe('(');
    expect(after('count /* end */')).toBe('');
    expect(after('distinct /* alias */ as title')).toBe('as');
    expect(after('distinct `as`')).toBe('`as`');
    expect(after('a /* key */\n:b')).toBe(':');
  });
});
