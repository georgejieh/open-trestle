// Renders the desktop app's icons from desktop/icons/icon.svg (48 px and up)
// and icon-small.svg (32 px and below). It needs the web UI's packages and
// Playwright's Chromium, or Microsoft Edge on Windows:
//
//   node tools/desktop_icons.mjs
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const root = new URL("../", import.meta.url);
const icons = new URL("desktop/icons/", root);
const require = createRequire(fileURLToPath(new URL("ui/package.json", root)));
const { chromium } = require("@playwright/test");

const pngs = {
  "32x32.png": 32,
  "128x128.png": 128,
  "128x128@2x.png": 256,
  "icon.png": 512,
};
// The first size in the .ico is the icon of the window itself.
const icoSizes = [32, 16, 48, 64, 128, 256];

const channel = existsSync(chromium.executablePath()) ? undefined : "msedge";
// Software rendering, so running this again gives the same files.
const browser = await chromium.launch({
  channel,
  args: ["--disable-gpu", "--force-color-profile=srgb"],
});

async function render(size) {
  const source = size < 48 ? "icon-small.svg" : "icon.svg";
  const svg = readFileSync(new URL(source, icons), "utf8");
  const page = await browser.newPage({
    viewport: { width: size, height: size },
  });
  await page.setContent(
    `<style>body{margin:0}svg{display:block;width:${size}px;height:${size}px}</style>${svg}`,
  );
  const png = await page.screenshot({ omitBackground: true });
  await page.close();
  return png;
}

// An .ico file holding PNG images.
function ico(images) {
  const header = Buffer.alloc(6 + 16 * images.length);
  header.writeUInt16LE(1, 2);
  header.writeUInt16LE(images.length, 4);
  let offset = header.length;
  images.forEach(({ size, png }, index) => {
    const entry = 6 + 16 * index;
    header.writeUInt8(size % 256, entry);
    header.writeUInt8(size % 256, entry + 1);
    header.writeUInt16LE(1, entry + 4);
    header.writeUInt16LE(32, entry + 6);
    header.writeUInt32LE(png.length, entry + 8);
    header.writeUInt32LE(offset, entry + 12);
    offset += png.length;
  });
  return Buffer.concat([header, ...images.map(({ png }) => png)]);
}

for (const [name, size] of Object.entries(pngs)) {
  writeFileSync(new URL(encodeURIComponent(name), icons), await render(size));
}
const images = [];
for (const size of icoSizes) {
  images.push({ size, png: await render(size) });
}
writeFileSync(new URL("icon.ico", icons), ico(images));
await browser.close();
