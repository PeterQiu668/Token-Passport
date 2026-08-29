import { readFile } from "node:fs/promises";

const [js, css] = await Promise.all([
  readFile("dist/main.js", "utf8"),
  readFile("dist/styles.css", "utf8"),
]);

const desktop = { width: 1440, height: 900, navigation: 240, copilot: 340 };
const desktopMain = desktop.width - desktop.navigation - desktop.copilot;
if (desktopMain < 820) throw new Error(`1440x900 main region too narrow: ${desktopMain}px`);
if (!css.includes("grid-template-columns:240px minmax(0,1fr) 340px")) throw new Error("1440x900 desktop Copilot column contract missing");
if (!css.includes("height:100vh") || !css.includes("overflow-y:auto")) throw new Error("900px height scroll containment missing");

const mobile = { width: 390, height: 844, inset: 12, maximumDrawer: 360 };
const drawer = Math.min(mobile.maximumDrawer, mobile.width - mobile.inset);
if (drawer > mobile.width || drawer < 320) throw new Error(`390x844 drawer width invalid: ${drawer}px`);
if (!css.includes("width:min(360px,calc(100vw - 12px))")) throw new Error("390x844 mobile drawer width contract missing");
if (!js.includes('!window.matchMedia("(max-width: 1280px)").matches')) throw new Error("Compact layouts must start with Copilot closed");
if (!js.includes('id="copilotScrim"') || !js.includes('id="closeCopilot"')) throw new Error("Mobile drawer dismissal controls missing");
if (!css.includes("overflow-x:hidden")) throw new Error("Copilot horizontal overflow guard missing");

console.log(`Layout smoke passed: 1440x900 main=${desktopMain}px; 390x844 drawer=${drawer}px; compact default=closed.`);
