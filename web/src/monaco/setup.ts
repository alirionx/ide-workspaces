// Monaco Editor with YAML highlighting only; loaded on demand, so the dashboard stays small
// (FP5-F-11). The editor worker is a separate file from the app's origin (CSP script-src 'self').
import * as monaco from 'monaco-editor/editor/editor.api';
import 'monaco-editor/languages/definitions/yaml/register';
import EditorWorker from 'monaco-editor/editor/editor.worker?worker';

self.MonacoEnvironment = { getWorker: () => new EditorWorker() };

export { monaco };
