const fs=require('fs');
const p='C:/Users/XOS/.dsh/profiles/desktop/package.json';
const j=JSON.parse(fs.readFileSync(p,'utf8'));
const b=j.dsh.profile.bundles;
if(!b.includes('dsh-mobile')) b.push('dsh-mobile');
fs.writeFileSync(p, JSON.stringify(j,null,2)+'\n');
console.log('bundles='+b.join(','));
