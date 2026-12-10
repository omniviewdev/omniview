import '@omniviewdev/kit/styles.css';
import { MenuHost, Text, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import { useLayoutEffect, useSyncExternalStore } from 'react';
import { createRoot } from 'react-dom/client';

import { editorBridge } from './bridge';
import { Editor } from './Editor';
import styles from './Editor.module.css';
import { createEditorStore, type EditorStore } from './state';

function App({ store }: { readonly store: EditorStore }) {
  const theme = useSyncExternalStore(store.subscribe, () => store.read().document?.session.theme);
  useLayoutEffect(() => store.connect(), [store]);
  return <ThemeProvider themeId={theme}>
    <MenuHost><Editor store={store} /></MenuHost>
    <TooltipHost />
  </ThemeProvider>;
}

const element = document.getElementById('root');
if (element === null) {
  throw new Error('Missing manifest editor root');
}

const root = createRoot(element);
const bridge = editorBridge(window);
root.render(bridge === undefined
  ? <ThemeProvider><div className={styles.loading} role="status"><Text>The protected manifest editor is unavailable.</Text></div></ThemeProvider>
  : <App store={createEditorStore(bridge)} />);
