import { copyFile, mkdir } from "node:fs/promises";

const sdk = new URL("../../sdk/", import.meta.url);
const destination = new URL("../public/sdk/", import.meta.url);
await mkdir(destination, { recursive: true });

const files = ["dalibre.d.ts", "plugin.schema.json", "template/jsconfig.json"];
await Promise.all(files.map(file =>
  copyFile(new URL(file, sdk), new URL(file.split("/").at(-1), destination)),
));
