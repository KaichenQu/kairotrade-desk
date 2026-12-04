import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const cliRoot = process.argv[2];
assert.ok(
  cliRoot,
  "Pass the installed Vercel package directory as the first argument.",
);
const reads = [];
const guard = (filename) => {
  if (typeof filename !== "string") return;
  const parts = filename.split(path.sep);
  assert.ok(
    !parts.some(
      (part) =>
        part.startsWith(".env") || part === ".vercel" || part === ".config",
    ),
    `Forbidden content read: ${filename}`,
  );
  if (filename.startsWith(`${root}${path.sep}`))
    reads.push(path.relative(root, filename));
};
for (const name of ["readFile", "readFileSync"]) {
  const original = fs[name];
  fs[name] = function (filename, ...args) {
    guard(filename);
    return original.call(this, filename, ...args);
  };
}
const readFile = fs.promises.readFile;
fs.promises.readFile = function (filename, ...args) {
  guard(filename);
  return readFile.call(this, filename, ...args);
};
globalThis.fetch = () => {
  throw new Error("Network disabled during upload manifest verification.");
};

const chunks = path.join(cliRoot, "dist/chunks");
const collectorFile = fs.readdirSync(chunks).find((name) => {
  if (!name.endsWith(".js")) return false;
  const source = fs.readFileSync(path.join(chunks, name), "utf8");
  return (
    source.includes("function buildFileTree2(") &&
    /export\{[^}]*require_dist/.test(source)
  );
});
assert.ok(
  collectorFile,
  "Installed CLI does not expose the expected pure file collector.",
);
const { require_dist } = await import(
  pathToFileURL(path.join(chunks, collectorFile))
);
const { buildFileTree, getVercelIgnore } = require_dist();
const { fileList } = await buildFileTree(
  root,
  { isDirectory: true, prebuilt: false },
  () => {},
);
const files = fileList.map((filename) => path.relative(root, filename)).sort();
for (const required of [
  "vercel.json",
  "web/package.json",
  "web/package-lock.json",
  "web/index.html",
  "web/src/main.tsx",
])
  assert.ok(files.includes(required), `Upload is missing ${required}`);
for (const filename of files) {
  assert.ok(
    filename === "vercel.json" || filename.startsWith("web/"),
    `Outside upload allowlist: ${filename}`,
  );
  assert.ok(
    !filename
      .split("/")
      .some(
        (part) =>
          part.startsWith(".env") ||
          [
            "node_modules",
            "dist",
            ".vercel",
            "ios",
            "android",
            ".cache",
          ].includes(part),
      ),
    `Forbidden upload: ${filename}`,
  );
  assert.ok(
    fs.statSync(path.join(root, filename)).isFile(),
    `Upload entry is not a file: ${filename}`,
  );
}
const { ig } = await getVercelIgnore(root, false);
for (const excluded of [
  "web/.env",
  "web/.env.production",
  "web/src/.env.example",
  "web/node_modules",
  "web/dist",
  "web/ios",
  "web/android",
  "web/.vercel",
  ".vercel",
  "internal",
  "notes-vault",
  "tests",
])
  assert.ok(ig.ignores(excluded), `Ignore rule fails for ${excluded}`);
const manifest = {
  cliVersion: JSON.parse(
    fs.readFileSync(path.join(cliRoot, "package.json"), "utf8"),
  ).version,
  fileCount: files.length,
  bytes: files.reduce(
    (sum, filename) => sum + fs.statSync(path.join(root, filename)).size,
    0,
  ),
  contentReads: [...new Set(reads)],
  files,
};
console.log(JSON.stringify(manifest, null, 2));
