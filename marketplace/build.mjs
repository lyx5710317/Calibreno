// Bundles each plugin's source (src/<name>/main.js, with src/shared and
// npm packages) into plugins/<name>/main.js. marketplace.json is written
// by index.mjs.
//
//   node build.mjs            build every plugin
//   node build.mjs epub-merge build one

import { build } from "esbuild";
import { copyFile, cp, mkdir, readdir, stat, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";


const only = process.argv.slice(2);
const names = (await readdir("plugins")).filter((n) => !n.startsWith(".") && (only.length === 0 || only.includes(n)));

for (const name of names) {
  const entry = `src/${name}/main.js`;
  if (!existsSync(entry)) continue;
  if (name === "chinese-pinyin") {
    const assets = `plugins/${name}/assets`;
    await mkdir(assets, { recursive: true });
    for (const pkg of ["pinyin-pro", "opencc-js", "fflate"]) {
      await copyFile(`node_modules/${pkg}/LICENSE`, `${assets}/${pkg}-license.txt`);
    }
    // The OpenCC dictionaries use Apache 2.0. Reuse the standard license text.
    await copyFile("node_modules/kuromoji/LICENSE-2.0.txt", `${assets}/opencc-license.txt`);
    await copyFile("LICENSE.md", `${assets}/calibreno-license.txt`);

    // GB 2312 level 1, rows 16–55. The final five positions are unassigned.
    // Only the build host needs the legacy decoder.
    const decoder = new TextDecoder("gb18030", { fatal: true });
    let common = "";
    for (let row = 0xb0; row <= 0xd7; row++) {
      for (let col = 0xa1; col <= (row === 0xd7 ? 0xf9 : 0xfe); col++) {
        common += decoder.decode(Uint8Array.of(row, col));
      }
    }
    if (new Set(common).size !== 3755) throw new Error("Invalid GB 2312 level 1 table");
    await writeFile(`src/${name}/common.generated.js`, `export default ${JSON.stringify(common)};\n`);
  }
  if (name === "japanese-furigana") {
    // Keep dictionary data in its original compressed form, outside the
    // script so opening the Plugins window doesn't load the dictionary.
    const assets = `plugins/${name}/assets`;
    await mkdir(assets, { recursive: true });
    await cp("node_modules/kuromoji/dict", `${assets}/ipadic`, { recursive: true });
    await copyFile("node_modules/kuromoji/LICENSE-2.0.txt", `${assets}/kuromoji-license.txt`);
    await copyFile("node_modules/kuromoji/NOTICE.md", `${assets}/ipadic-notice.txt`);
    await copyFile("node_modules/doublearray/LICENSE.txt", `${assets}/doublearray-license.txt`);
  }
  await build({
    entryPoints: [entry],
    bundle: true,
    format: "esm",
    target: "es2023",
    external: ["node:*"],
    outfile: `plugins/${name}/main.js`,
    legalComments: "none",
    banner: { js: `// Built from marketplace/src/${name}. Edit the source, not this file.` },
    logLevel: "warning",
  });
  const { size } = await stat(`plugins/${name}/main.js`);
  console.log(`${name}: ${(size / 1024).toFixed(0)} KB`);
}
