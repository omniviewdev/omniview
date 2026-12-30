/**
 * The document the emulator is opened with on a Mac: the page's own, except that the textarea the emulator makes for the keyboard is a text input.
 *
 * macOS 27 draws its Siri button at the caret of a focused field, which in a terminal is over the prompt. WebKit refuses the button for a field of one line and for nothing else a page can say
 * (https://bugs.webkit.org/show_bug.cgi?id=317503); the emulator uses the two elements the same way. Only a Mac gets it: on Linux the emulator puts the selection, line breaks and all, in this field for the middle click.
 */
export function lineInputDocument(page: Document): Document {
  const createElement = (name: string, options?: ElementCreationOptions): HTMLElement =>
    page.createElement(name === 'textarea' ? 'input' : name, options);
  return new Proxy(page, {
    get: (_, key) => {
      if (key === 'createElement') {
        return createElement;
      }

      // The page's own members refuse to be called on the proxy.
      const value: unknown = Reflect.get(page, key, page);
      return typeof value === 'function' ? (value.bind(page) as unknown) : value;
    },
  });
}
