import { build } from "esbuild";
import { execFileSync } from "node:child_process";
import { copyFile, mkdir, readFile, readdir, writeFile } from "node:fs/promises";
import path from "node:path";

const out = "build/ui";
await mkdir(out, { recursive: true });
const result = await build({
  entryPoints: ["ui/main.tsx"],
  outfile: path.join(out, "app.js"),
  bundle: true,
  minify: true,
  platform: "browser",
  format: "iife",
  target: "safari16.4",
  define: { "process.env.NODE_ENV": '"production"' },
  legalComments: "eof",
  metafile: true,
  logLevel: "info",
});
await copyFile("ui/index.html", path.join(out, "index.html"));

// Collect the notice files for the packages actually embedded in the app.
const packages = new Set();
for (const file of Object.keys(result.metafile.inputs)) {
  const match = file.match(/^(.*node_modules\/(?:@[^/]+\/)?[^/]+)\//);
  if (match) packages.add(match[1]);
}
const notices = [];
for (const dir of [...packages].sort()) {
  const info = JSON.parse(await readFile(path.join(dir, "package.json"), "utf8"));
  const licenseFile = (await readdir(dir)).find((file) => /^licen[cs]e(\..*)?$/i.test(file));
  const license = licenseFile ? await readFile(path.join(dir, licenseFile), "utf8") : info.license;
  notices.push([info.name + " " + info.version, license].join("\n\n"));
}
// Include the Unicode normalization code linked into the companion Go binary.
const unicode = JSON.parse(execFileSync("go", ["mod", "download", "-json", "golang.org/x/text"], { encoding: "utf8" }));
notices.push([unicode.Path + " " + unicode.Version, await readFile(path.join(unicode.Dir, "LICENSE"), "utf8")].join("\n\n"));
await writeFile(path.join(out, "NOTICES.txt"), notices.join("\n\n------------------\n\n"));
