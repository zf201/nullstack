// Finds the file behind an import the way TypeScript does, for the layer rules.
// They skip what they cannot find, so an import that tsc accepts, such as
// "./Row.js" for Row.tsx or an alias of tsconfig.json, must be found here too.
import path from "node:path";
import ts from "typescript";

export const interfaceVersion = 2;

const read = new Map(); // the options of each tsconfig.json

function options(tsconfig) {
  if (!read.has(tsconfig)) {
    const { config } = ts.readConfigFile(tsconfig, ts.sys.readFile);
    // Without the list of the files, which is not needed and takes long.
    const host = { ...ts.sys, readDirectory: () => [] };
    read.set(tsconfig, ts.parseJsonConfigFileContent(config, host, path.dirname(tsconfig)).options);
  }
  return read.get(tsconfig);
}

export function resolve(source, file, { tsconfig }) {
  const { resolvedModule } = ts.resolveModuleName(source, file, options(tsconfig), ts.sys);
  if (resolvedModule) return { found: true, path: resolvedModule.resolvedFileName };
  // TypeScript does not look for styles and images. Vite allows "?url" after them.
  if (source.startsWith(".")) {
    const asset = path.resolve(path.dirname(file), source.replace(/\?.*$/, ""));
    if (ts.sys.fileExists(asset)) return { found: true, path: asset };
  }
  return { found: false };
}
