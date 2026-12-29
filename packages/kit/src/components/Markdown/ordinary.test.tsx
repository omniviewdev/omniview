import { act, cleanup, render } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { Markdown } from './Markdown';
import './MarkdownContent';

afterEach(cleanup);

const TEXTS = {
  Arabic: ['تبدأ الخدمة ثم تقرأ الإعدادات من المستودع، ', 'مُحَمَّدٌ'],
  Hebrew: ['השירות מתחיל ואז קורא את ההגדרות מהמאגר, ', 'שָׁלוֹם'],
  Hindi: ['सेवा शुरू होती है और फिर सेटिंग पढ़ती है। ', 'नमस्ते'],
  Thai: ['บริการเริ่มทำงานแล้วอ่านการตั้งค่าจากที่เก็บ', 'สวัสดี'],
  Lao: ['ການບໍລິການເລີ່ມຕົ້ນແລ້ວອ່ານການຕັ້ງຄ່າ', 'ສະບາຍດີ'],
  Khmer: ['សេវាកម្មចាប់ផ្តើមហើយអានការកំណត់ពីឃ្លាំង', 'សួស្តី'],
  Burmese: ['ဝန်ဆောင်မှုစတင်ပြီးနောက်ဆက်တင်များကိုဖတ်သည်', 'မင်္ဂလာပါ'],
  Chinese: ['服务启动后从仓库读取设置，然后调用API并写入日志。', '你好'],
  Japanese: ['サービスが起動し、リポジトリから設定を読み込みます。', 'こんにちは'],
  Korean: ['서비스가 시작되면 저장소에서 설정을 읽습니다. ', '안녕하세요'],
  English: ['The service starts and reads its settings from the repository. ', 'Cafe\u0301'],
} as const;

it.each(Object.entries(TEXTS))('leaves %s as it is', async (_, [sentence, word]) => {
  const long = `https://example.com/${'path-to/'.repeat(20)}`;
  const paragraph = [
    sentence.repeat(20),
    `⚠️ 1️⃣ 👨‍👩‍👧 👍🏽 ${sentence}⚠️${sentence.repeat(3)}`,
    `[${word}](${long}) ${sentence}<${long}> \`kubectl get ${word}\``,
    `${word.repeat(12)} ${sentence}**${word}**-v1.2.3 (2.0) ${word}/api/${word}.yaml:12`,
  ].join(' ');
  const source = `# ${word}\n\n${paragraph}\n\n- ${paragraph}\n\n> ${paragraph}\n\n| ${word} | b |\n|-|-|\n| ${paragraph} | ✅ |\n\n<p>${paragraph.replaceAll('<', '&lt;')}</p>\n\n\`\`\`yaml\n${sentence}: 1 # ${paragraph}\n\`\`\``;
  const { container } = render(<Markdown source={source} />);
  await act(async () => vi.dynamicImportSettled());
  await vi.waitFor(async () => {
    await act(async () => Promise.resolve());
    expect(container.querySelector('[data-ov-part=spacer]')).toBeNull();
  });
  expect(container.querySelectorAll('p')).toHaveLength(3);
  expect(container.querySelectorAll('td, h1, code')).not.toHaveLength(0);
  expect(container.querySelector('[data-ov-tangled], [data-ov-unbroken]')).toBeNull();
  // Neither as it is written nor in pieces.
  expect(container.querySelectorAll('pre')).toHaveLength(1);
  expect(container.innerHTML).not.toMatch(/piece|wide|plain/);
});

// These have no space between their words, and a paragraph has none at all.
it.each(['Thai', 'Lao', 'Khmer', 'Burmese', 'Chinese', 'Japanese'] as const)(
  'leaves running text in %s without a space as it is',
  async (language) => {
    const marks = language === 'Japanese' ? 'か\u3099' : '';
    const sentence = (TEXTS[language][0] + marks).replaceAll(' ', '');
    const paragraphs = [200, 1000, 5000].map((length) =>
      sentence.repeat(Math.ceil(length / sentence.length)).slice(0, length),
    );
    const { container } = render(<Markdown source={paragraphs.join('\n\n')} />);
    await vi.waitFor(async () => {
      await act(async () => Promise.resolve());
      expect(container.querySelector('[data-ov-part=spacer]')).toBeNull();
    });
    expect([...container.querySelectorAll('p')].map((one) => one.textContent)).toEqual(paragraphs);
    expect(container.querySelector('pre, [data-ov-tangled], [data-ov-unbroken]')).toBeNull();
  },
);
