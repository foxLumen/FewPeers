import { build } from "esbuild";
import { mkdir, readFile, writeFile } from "node:fs/promises";
const outdir = "build/electron";
await mkdir(outdir, { recursive: true });
await build({
  entryPoints: ["electron/main.ts", "electron/preload.ts"],
  outdir,
  outExtension: { ".js": ".cjs" },
  format: "cjs",
  bundle: true,
  target: "node22",
  platform: "node",
  external: ["electron"],
  legalComments: "eof",
});
const { version } = JSON.parse(await readFile("package.json", "utf8"));
await writeFile(
  outdir + "/package.json",
  JSON.stringify({ name: "fewpeers", productName: "FewPeers", version, main: "main.cjs" }),
);
