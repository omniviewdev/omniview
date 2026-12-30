// jsdom has no canvas, and `ui-next/test-setup.ts` makes `getContext` answer null (the kit's table then measures text with an estimate). The 6.1 emulator's DOM renderer builds a width cache that asks for a 2D context when the emulator
// is opened and refuses a missing one ("value must not be falsy"). A test that opens a real emulator imports this module for its side effect: nothing draws in jsdom, so the stand-in context measures every text as 8 px a character.

const context = {
  font: '',
  measureText: (text: string) => ({ width: text.length * 8 }),
  fillRect: () => undefined,
  getImageData: () => ({ data: [0, 0, 0, 0] }),
};

HTMLCanvasElement.prototype.getContext = (() =>
  context) as unknown as HTMLCanvasElement['getContext'];
