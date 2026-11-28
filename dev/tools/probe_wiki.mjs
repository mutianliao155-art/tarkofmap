const t = await (await fetch("https://raw.githubusercontent.com/the-hideout/tarkov-api/main/datasources/maps.mjs")).text();
console.log("len", t.length, "exits:", t.includes("exits"), "requirement:", t.toLowerCase().includes("requirement"));
const i = t.indexOf("exits");
console.log(t.slice(0, 400));
console.log("...");
console.log(t.slice(Math.max(0, i - 400), i + 800));
