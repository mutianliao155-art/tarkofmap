const fs = require('fs');
const file = process.argv[2];
const src = fs.readFileSync(file, 'utf8');
const re = /<script\b([^>]*)>([\s\S]*?)<\/script>/g;
let m, out = [];
while ((m = re.exec(src))) {
  if (/\bsrc\s*=/.test(m[1])) continue;
  out.push(m[2]);
}
fs.writeFileSync('.build/inline-check.js', out.join('\n;\n'));
console.log('inline blocks:', out.length, 'bytes:', out.join('').length);
