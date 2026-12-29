// Writes what an extension sees in the running editor to /tmp/probe.json (FP16-F-10).
const fs = require('fs');
const vscode = require('vscode');

exports.activate = () => {
  const report = () => {
    const extensions = {};
    for (const e of vscode.extensions.all) {
      extensions[e.id.toLowerCase()] = { version: e.packageJSON.version, path: e.extensionPath };
    }
    const value = (key, languageId) => vscode.workspace.getConfiguration(undefined, languageId && { languageId }).get(key);
    const values = {
      theme: value('workbench.colorTheme'),
      fontSize: value('editor.fontSize'),
      wordWrap: value('editor.wordWrap'),
      yamlTabSize: value('editor.tabSize', 'yaml'),
      proxy: value('http.proxy'),
    };
    fs.writeFileSync('/tmp/probe.tmp', JSON.stringify({ extensions, values }));
    fs.renameSync('/tmp/probe.tmp', '/tmp/probe.json');
  };
  setTimeout(report, 3000);
};
