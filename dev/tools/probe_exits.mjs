const u = "https://raw.githubusercontent.com/the-hideout/tarkov-dev/main/src/data/maps_static.json";
const t = await (await fetch(u)).text();
console.log("size", t.length, "exits:", t.includes('"exits"'));
const o = JSON.parse(t);
const keys = Object.keys(o).slice(0, 5);
console.log("top keys:", keys.join(","));
let found = null;
for (const [k, v] of Object.entries(o)) {
  if (v && typeof v === "object") {
    const s = JSON.stringify(v);
    if (s.includes('"exits"')) { console.log("map", k, "has exits"); const i = s.indexOf('"exits"'); console.log(s.slice(i, i + 900)); found = k; break; }
  }
}
if (!found) console.log("no exits in any map; sample:", JSON.stringify(o[keys[0]]).slice(0, 400));
