import type { Plugin } from 'vite';

export const EDITOR_DIRECTORY = 'editor';
export const EDITOR_RUNTIME_FILE = 'editorRuntime.js';
export const EDITOR_CSS_NAME = 'editorStyles';
export const EDITOR_CSS_URL = 'OV_EDITOR_CSS_URL';

/** Keep the engine and its vendor CSS out of the ordinary kit and examples graph. */
export function editorRuntimeBoundary(): Plugin {
  return {
    name: 'ov-kit-editor-boundary',
    apply: 'build',
    enforce: 'pre',
    resolveId(source, importer) {
      if (source === './runtime' && importer?.endsWith('/CodeEditor/useEditorSurface.ts')) {
        return { id: `./${EDITOR_DIRECTORY}/${EDITOR_RUNTIME_FILE}`, external: true };
      }

      return null;
    },
  };
}

export function editorAssets(): Plugin {
  return {
    name: 'ov-kit-editor-assets',
    enforce: 'pre',
    transform(code, id) {
      // Vendor rules belong to the same layer as other kit parts, below the shell.
      if (id.includes('/node_modules/monaco-editor/') && id.endsWith('.css')) {
        let adjustment = '';
        if (id.endsWith('/editor/contrib/find/browser/findWidget.css')) {
          // Restore Monaco's 22px targets under the host's border-box reset. Center the
          // absolute Close target in the same 25px row (starting 3px from the top).
          adjustment = `
            .monaco-editor .find-widget :is(.find-actions > .button, .replace-actions > .button, .button.codicon-widget-close) {
              box-sizing: content-box;
            }
            .monaco-editor .find-widget > .button.codicon-widget-close {
              top: calc(3px + (25px - 22px) / 2);
              font-size: 22px;
            }`;
        } else if (id.endsWith('/editor/contrib/hover/browser/hover.css')) {
          // Show the content hover as one opaque surface. Fading its backdrop and
          // text together makes the document underneath flash through the new text.
          adjustment = `
            .monaco-editor [widgetid="editor.contrib.resizableContentHoverWidget"] > .monaco-hover {
              animation: none;
            }`;
        }

        return { code: `@layer ov.components {\n${code}${adjustment}\n}`, map: null };
      }

      if (id.endsWith('/monaco-editor/esm/vs/editor/browser/widget/diffEditor/diffEditorViewModel.js')) {
        // The pinned diff view starts an async autorun. Detaching it can cancel the worker
        // before it finishes syncing the model. Handle only that closed-view cancellation.
        const request = 'let result = await documentDiffProvider.diffProvider.computeDiff(';
        const end = '}, this._cancellationTokenSource.token);';
        if (code.split(request).length !== 2 || code.split(end).length !== 2) {
          this.error('The editor diff lifecycle code changed. Recheck cancellation when the view closes.');
        }

        return {
          code: code.replace(request, 'let result; try { result = await documentDiffProvider.diffProvider.computeDiff(')
            .replace(end, `${end} } catch (error) {
              if (error?.name === 'Canceled' && (this._cancellationTokenSource.token.isCancellationRequested ||
                model.original.isDisposed() || model.modified.isDisposed())) return;
              throw error;
            }`),
          map: null,
        };
      }

      return null;
    },
    renderChunk(code) {
      // The CSS is emitted by this build, so it does not exist during source resolution. Keep the
      // final URL relative and statically analyzable by a consuming host's asset bundler.
      return code.includes(EDITOR_CSS_URL)
        ? { code: code.replaceAll(JSON.stringify(EDITOR_CSS_URL), `new URL('./${EDITOR_CSS_NAME}.css', import.meta.url).href`), map: null }
        : null;
    },
  };
}

// Upstream language services prefer author-controlled hints to file associations, even when
// schema requests are off. Only the host's exact association can select a schema in this kit.
// Match the pinned worker entry points, and fail the build rather than silently lose that policy.
export function localEditorSchemas(): Plugin {
  return {
    name: 'ov-kit-local-editor-schemas',
    enforce: 'pre',
    transform(code, id) {
      const file = id.split('?', 1)[0];
      const yaml = file?.endsWith('/monaco-yaml/yaml.worker.js');
      const json = file?.endsWith('/monaco-editor/esm/vs/language/json/json.worker.js');
      if (!yaml && !json) {
        return null;
      }

      const hint = yaml ? 'getSchemaFromModeline(doc);' : 'this.getSchemaFromProperty(resource, document)';
      const sections = code.split(hint);
      if (sections.length !== (yaml ? 2 : 3)) {
        this.error(`The editor schema hint code changed in ${file}. Recheck exact local schema association.`);
      }

      // Both services resolve references in place. postMessage preserves aliases across roots,
      // so detach each association in the worker before either document can resolve it.
      const settings = yaml
        ? 'ls.configure({ ...languageSettings, format: Boolean(format2?.enable) });'
        : 'this._languageSettings = createData.languageSettings;';
      const source = yaml ? 'languageSettings' : 'createData.languageSettings';
      const detached = `...${source}, schemas: ${source}.schemas?.map(entry => ({ ...entry, schema: structuredClone(entry.schema) }))`;
      const hintsRemoved = sections.join(yaml ? 'void 0;' : '(void 0)');
      if (hintsRemoved.split(settings).length !== 2) {
        this.error(`The editor language settings code changed in ${file}. Recheck schema root isolation.`);
      }

      const local = hintsRemoved.replace(settings, yaml
        ? `ls.configure({ ${detached}, format: Boolean(format2?.enable) });`
        : `this._languageSettings = { ${detached} };`);
      if (!yaml) {
        return { code: local, map: null };
      }

      // The YAML server caches parsed documents by URI even after Monaco drops their mirrors.
      // Bound that cache to the current mirror set; the worker itself has an upstream idle timeout.
      const mirrorList = 'const models = ctx.getMirrorModels();';
      if (local.split(mirrorList).length !== 2 || !local.includes('var yamlDocumentsCache = new YamlDocuments();')) {
        this.error(`The editor YAML document cache changed in ${file}. Recheck disposal of parsed documents.`);
      }

      return {
        code: local.replace(mirrorList, `${mirrorList}
          if (yamlDocumentsCache.cache.size > models.length) {
            const live = new Set(models.map(model => String(model.uri)));
            for (const resource of yamlDocumentsCache.cache.keys()) {
              if (!live.has(resource)) yamlDocumentsCache.cache.delete(resource);
            }
          }`),
        map: null,
      };
    },
  };
}
