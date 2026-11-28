const base = 'http://127.0.0.1:59889/';
await page.goto(base);
await new Promise(r => setTimeout(r, 1500));
const info = await page.evaluate(() => {
  const box = document.querySelector('#autoshot');
  const btn = document.querySelector('#asTest');
  return {
    exists: !!box,
    summary: box ? box.querySelector('summary').textContent : null,
    checked: document.querySelector('#asEnabled') ? document.querySelector('#asEnabled').checked : null,
    seconds: document.querySelector('#asSeconds') ? document.querySelector('#asSeconds').value : null,
    status: document.querySelector('#asstatus') ? document.querySelector('#asstatus').textContent : null,
    hasTest: !!btn,
  };
});
console.log(JSON.stringify(info));
await page.evaluate(() => document.querySelector('#asTest').click());
await new Promise(r => setTimeout(r, 1200));
const after = await page.evaluate(() => document.querySelector('#asstatus').textContent);
console.log('after test:', after);
