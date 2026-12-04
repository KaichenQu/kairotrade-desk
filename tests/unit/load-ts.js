const fs = require('node:fs');
const Module = require('node:module');
const path = require('node:path');
const ts = require('../../web/node_modules/typescript');

// Transpile a web/src TypeScript file and load it; `stubs` maps import specifiers to replacement modules.
function loadTs(file, stubs = {}, source = fs.readFileSync(file, 'utf8')) {
  const loaded = new Module(file, module);
  loaded.paths = Module._nodeModulePaths(path.dirname(file));
  loaded.require = id => stubs[id] ?? Module.prototype.require.call(loaded, id);
  loaded._compile(ts.transpileModule(source, { fileName: file, compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022, jsx: ts.JsxEmit.ReactJSX } }).outputText, file);
  return loaded.exports;
}

module.exports = { loadTs };
