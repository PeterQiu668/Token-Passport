import { cp, mkdir, readFile, rm, writeFile } from "node:fs/promises";

await rm("dist", { recursive: true, force: true });
await mkdir("dist", { recursive: true });
await cp("index.html", "dist/index.html");
await cp("src/styles.css", "dist/styles.css");
await cp("src/mobile-fixes.css", "dist/mobile-fixes.css");
const source = await readFile("src/main.ts", "utf8");
const stripped = source
  .replace(/: Record<string, \(\) => string>/g, "")
  .replace(/: string/g, "")
  .replace(/<HTMLDivElement>|<HTMLSelectElement>|<HTMLFormElement>|<HTMLElement>|<HTMLInputElement>/g, "")
  .replace(/ as HTMLSelectElement/g, "")
  .replace(/ as HTMLInputElement/g, "")
  .replace(/!\./g, ".");
await writeFile("dist/main.js", stripped, "utf8");
await cp("src/api/client.ts", "dist/client.js");
console.log("Built Token Passport web console to dist/.");
