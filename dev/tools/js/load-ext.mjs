// Load an unpacked Chrome extension into the running ego browser via CDP.
// Usage: node load-ext.mjs <extensionDir>
import { readFileSync } from "node:fs";

const statePath = "C:\\Users\\XOS\\AppData\\Local\\ego-lite-linux\\browser.json";
const extDir = process.argv[2];
if (!extDir) {
  console.error("usage: node load-ext.mjs <extensionDir>");
  process.exit(2);
}

const state = JSON.parse(readFileSync(statePath, "utf8"));
const ws = new WebSocket(state.wsUrl);

let nextId = 1;
const pending = new Map();

function call(method, params = {}) {
  const id = nextId++;
  return new Promise((resolve) => {
    pending.set(id, resolve);
    ws.send(JSON.stringify({ id, method, params }));
  });
}

const timeout = setTimeout(() => {
  console.log("TIMEOUT");
  process.exit(3);
}, 20000);

ws.addEventListener("message", (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    pending.get(msg.id)(msg);
    pending.delete(msg.id);
  }
});

ws.addEventListener("open", async () => {
  const list = await call("Target.getTargets");
  console.log("targets before:", JSON.stringify((list.result?.targetInfos ?? []).map((t) => t.url)));

  const r = await call("Extensions.loadUnpacked", { path: extDir });
  console.log("loadUnpacked:", JSON.stringify(r));

  const after = await call("Target.getTargets");
  console.log("targets after:", JSON.stringify((after.result?.targetInfos ?? []).map((t) => t.url)));

  clearTimeout(timeout);
  ws.close();
  process.exit(0);
});

ws.addEventListener("error", (e) => {
  console.log("WS ERROR", String(e.message ?? e));
  process.exit(4);
});
