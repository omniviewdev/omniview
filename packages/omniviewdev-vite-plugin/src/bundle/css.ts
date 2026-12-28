import type { Plugin } from 'vite';

/** A comment of a stylesheet, or (kept) what may hold the two characters that open one: a string or an unquoted `url()`. */
const comments =
  /("(?:\\[\s\S]|[^"\\\n])*"|'(?:\\[\s\S]|[^'\\\n])*'|url\([^)"']*\))|\/\*[\s\S]*?\*\//gu;

/**
 * The host loads `assets/entry.js` alone, so the CSS a build emits is folded into it, as a `<style>` named by the plugin
 * that is added when the bundle is evaluated. It sits in the kit's plugin layer: below the kit's components, so a
 * plugin's CSS can style its own elements and never beats a kit part.
 */
export function foldCssIntoLayer(pluginId: () => string): Plugin {
  return {
    name: 'omniview-fold-css',
    apply: 'build',
    enforce: 'post',
    generateBundle(_options, bundle) {
      const sheets = Object.values(bundle).filter(
        (file) => file.type === 'asset' && file.fileName.endsWith('.css'),
      );
      const entry = Object.values(bundle).find((file) => file.type === 'chunk' && file.isEntry);
      if (sheets.length === 0 || entry?.type !== 'chunk') {
        return;
      }

      // Comments go before the sheets become a string of the chunk, where nothing tells them from the code: the build's facts read the host's tokens from that string.
      const css = sheets
        .map((sheet) =>
          sheet.type === 'asset'
            ? String(sheet.source).replace(comments, (_, kept: string | undefined) => kept ?? ' ')
            : '',
        )
        .join('\n');
      for (const sheet of sheets) {
        Reflect.deleteProperty(bundle, sheet.fileName);
      }

      const layered = `@layer ov.plugin {\n${css}\n}`;
      entry.code +=
        `\n;(function(){var id=${JSON.stringify(pluginId())};` +
        "var old=document.querySelector('style[data-omniview-plugin-css=\"'+id+'\"]');if(old)old.remove();" +
        "var s=document.createElement('style');s.setAttribute('data-omniview-plugin-css',id);" +
        `s.textContent=${JSON.stringify(layered)};document.head.appendChild(s);})();\n`;
    },
  };
}
