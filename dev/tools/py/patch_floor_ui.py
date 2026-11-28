import os
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
P = os.path.join(D, "index.html")
s = open(P, encoding="utf-8").read()

old = '<label id="map-choice" hidden>地图 <select id="manual"><option value="">自动切图</option></select></label>'
assert old in s
s = s.replace(old, old + '\n          <label id="floor-choice" hidden>楼层 <select id="floor"><option value="">自动（按高度）</option></select></label>', 1)

anchor = "const manual = document.querySelector('#manual');"
assert anchor in s
add = anchor + '''
const floorSel = document.querySelector('#floor');
const floorBox = document.querySelector('#floor-choice');
let floorSig = '', manualFloor = '';
function updateFloorSelect(map) {
  const floors = (map && map.Floors) || [];
  if (floors.length < 2) {
    floorBox.hidden = true;
    return;
  }
  const sig = floors.map(f => f.Image + '|' + (f.Name || '')).join(',');
  if (sig !== floorSig) {
    floorSig = sig;
    floorSel.textContent = '';
    floorSel.add(new Option('自动（按高度）', ''));
    for (const f of floors) floorSel.add(new Option(f.Name || f.Image, f.Image));
  }
  floorBox.hidden = false;
  if (!floorSel.disabled) floorSel.value = manualFloor && floors.some(f => f.Image === manualFloor) ? manualFloor : '';
}
floorSel.onchange = async () => {
  floorSel.disabled = true;
  try {
    const response = await fetch('manual-floor?id=' + encodeURIComponent(floorSel.value), {method:'POST'});
    if (!response.ok) throw new Error('HTTP ' + response.status);
    refresh();
  } catch {
    window.alert('楼层切换失败，请检查电脑程序是否还在运行。');
  } finally {
    setTimeout(() => { floorSel.disabled = false; }, 400);
  }
};'''
s = s.replace(anchor, add, 1)

anchor2 = "  renderKeys();\n  floorImage = map.Image || '';"
assert anchor2 in s, "render anchor"
s = s.replace(anchor2, "  renderKeys();\n  updateFloorSelect(map);\n  floorImage = map.Image || '';", 1)

anchor3 = "    const data = await response.json();"
assert anchor3 in s
s = s.replace(anchor3, anchor3 + "\n    manualFloor = sampleMode ? '' : (data.ManualFloor || '');", 1)

open(P, "w", encoding="utf-8", newline="\n").write(s)
print("patched", len(s))
