// ===== 撤离点与阵营筛选域独立脚本：本局阵营 / 条件出口 / 撤离点短名 / renderExtracts =====
// ===== 本局阵营（PMC / Scav）：路线只挑本阵营能用的撤离点 =====
const SIDE_KEY = 'tarkovmap.side';
let raidSide = 'pmc';
try { if (localStorage.getItem(SIDE_KEY) === 'scav') raidSide = 'scav'; } catch (e) {}
// 服务端从日志读到的阵营（/position 的 Side 字段）：本局用户手动点过，就不再自动覆盖。
let sideAuto = '';
let sideManual = false;
let sideRaid = '';
function sideName(side) { return side === 'scav' ? 'Scav' : 'PMC'; }
function factionOf(pin) { const f = pin && pin.faction; return f === 'scav' || f === 'shared' ? f : 'pmc'; }
function exitUsable(pin) { if (pin && pin.skip) return false; const f = factionOf(pin); return f === 'shared' || f === raidSide; }
// ===== 条件判断：need 里有东西的（合作撤离、要卢布、要纸条、要开关）默认不当终点 =====
function exitNeedOf(pin) {
  const need = pin && pin.need;
  const list = typeof need === 'string' ? (need ? [need] : [])
    : (Array.isArray(need) ? need.filter(n => typeof n === 'string' && n) : []);
  // 数据里有些出口没写 need，但名字就写着「信号弹」：这种也要准备信号枪，按条件出口对待。
  const nm = (pin && pin.name) || '';
  if (/信号弹|信号枪/.test(nm) && !list.length) list.push('需要打信号弹（信号枪）才能撤离');
  return list;
}
function exitUncond(pin) { return exitNeedOf(pin).length === 0; }
// ===== 条件出口：勾一下表示「这局它的条件已经满足」，只在本局有效，换局清零 =====
const condOk = new Set();
let condRaid = '';
function condSatisfied(pin) { return exitUncond(pin) || condOk.has(pin.name); }
function toggleCond(pin) {
  if (exitUncond(pin)) return;
  if (condOk.has(pin.name)) condOk.delete(pin.name);
  else condOk.add(pin.name);
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  planRouteSoon(120);
}
// ===== 手动指定的撤离点：在地图上点一下出口就把它定为路线终点 =====
const PREF_KEY = 'tarkovmap.preferExit';
let preferExit = null;
try { const raw = JSON.parse(localStorage.getItem(PREF_KEY) || 'null'); if (raw && raw.name) preferExit = raw; } catch (e) { preferExit = null; }
function isPreferred(pin) { return !!(preferExit && preferExit.map === mapID && preferExit.name === pin.name); }
function preferExitOnFloor() {
  if (!preferExit || preferExit.map !== mapID) return null;
  const pins = (extractData[mapID] || []).filter(pin => pin.image === floorImage);
  const hit = pins.find(pin => pin.name === preferExit.name);
  return hit && exitUsable(hit) ? hit : null;
}
function setPreferExit(pin) {
  if (isPreferred(pin)) preferExit = null;
  else preferExit = { map: mapID, floor: floorImage, name: pin.name };
  try { localStorage.setItem(PREF_KEY, JSON.stringify(preferExit)); } catch (e) {}
  renderedKey = undefined;
  renderExtracts();
  renderNearby();
  planRouteSoon(120);
}
// 撤离点 / 转移点文字摆放：现在只有一种标签形态 —— `.exit.pin`（17px 圆角胶囊，全名走 title）。
// 点位直接压在坐标上：不往左/往右出、不做贴边夹取、也不参与去冲突 ——
// 原来那套「按 -u/(-u-宽度) 决定左右出 + 贴边 dx 夹取」是给全名字符串标签用的，
// 对 17px 的圆点只会让点位系统性地偏到锚点一侧，那就不是「点位」了。
function placeExitLabel(label) {
  if (!label.classList.contains('pin')) return;
  label.dataset.side = 'c';
  label.style.setProperty('transform', 'translate(-50%, -50%) scale(var(--inv,1))', 'important');
}
// 撤离点的图上短名（`.exit.pin` 只放 1~4 个字符，全名留给 title）。
//
// **这里是人工定稿表，不是算法生成**。全部 132 个唯一出口名逐个过了一遍：
//   - 中文名字的结构是「引导词 + 主体 + 类型词」，该砍的是引导词（通往 / 前往）和
//     类型词（检查站 / 大门 / 载具撤离点 / 合作撤离点），**主体不该被砍一半**；
//   - 「取前两字」跑出来是「军事基」「通往军」「走私者的」「老加」「塔科」这种残词，
//     玩家认不出，等于没有标签；
//   - 括号里的「（信号弹）/（合作撤离点）/（PMC）/（载具撤离点）」是**条件或派系标注**，
//     不是名字的一部分，一律不进短名（对撤离点来说「信号弹」几乎人人都要，写进去等于没写）；
//   - ZB-1011 / ZB-1013 / ZB-014 / ZB-016 只写编号数字（玩家就这么叫，图上也不撞）；
//     D-2 整串保留（光一个「2」等于没写）。
// 表里没有的新名字走 exitShortFallback()，不会静默变成空标签。
//
// **唯一一组「同图同名」是有意的**：灯塔的「通往海岸线的路（PMC）」与「通往海岸线的路」
// 是同一个出口的 PMC/Scav 双记录（u/v 差 0.00002 / 0.00004 ≈ 0.02‰，图上完全重合），
// 两条都叫「海岸线」是正确的 —— 它们本来就是同一个地方，派系差异在 title 里。
const EXIT_SHORT_NAMES = {
  'Primorsky大道出租车载具撤离点': '大道',
  'Pinewood地下室（合作撤离点）': 'Pinewood',
  'Kamchatskaya大街拱门': '拱门',
  '走私者地堡 (ZB-1012)': '1012',
  'Klimov 大街（信号弹）': 'Klimov',
  'Scav 营地（合作撤离点）': 'Scav',
  'Scav检查站（合作撤离点）': 'Scav',
  'Tartowers销售办公室': '销售',
  'Cardinal公寓停车场': '公寓',
  'Nakatani地下室楼梯': '楼梯',
  'Scav之地（合作撤离点）': 'Scav',
  '通往北方的路（载具撤离点）': '北方路',
  'Klimov 商场撤离点': '商场',
  'Mira 大道（信号弹）': 'Mira',
  '地下室锅炉房（合作撤离）': '锅炉房',
  '警方封锁线（载具撤离点）': '警方',
  '走私者之路（合作撤离点）': '走私路',
  '通往军事基地的载具撤离点': '军事基地',
  '通往海岸线的路（PMC）': '海岸线',
  'EMERCOM 检查站': 'EMERCOM',
  'Svetliy死胡同': 'Svetliy',
  '友谊之桥（合作撤离）': '友谊之桥',
  '浮动码头下方的藏身处': '浮动码头',
  '前往塔科夫的铁路桥': '塔科夫桥',
  '拖车停车场工人棚屋': '工人棚屋',
  '河畔之路（信号弹）': '河畔之路',
  '洞穴Scav藏身处': '洞穴',
  '输电通道（信号弹）': '输电通道',
  '通往军事基地的铁路': '铁路',
  '铁路通道（信号弹）': '铁路通道',
  '隧道（合作撤离点）': '隧道',
  '发电站载具撤离点': '发电站',
  '走私者地下室入口': '走私入口',
  '通往塔科夫的铁路': '塔科夫',
  'RUAF 大门': '大门',
  'Scav检查站': 'Scav',
  'ZB-1011': '1011',
  'ZB-1013': '1013',
  '健身房东楼入口': '健身房',
  '军事基地检查站': '检查站',
  '南部大路塌方处': '塌方处',
  '大桥载具撤离点': '大桥',
  '宿舍载具撤离点': '宿舍',
  '毁坏的房屋围栏': '房屋围栏',
  '通往海岸线的路': '海岸线',
  '通往港口的铁路': '港口',
  '阿里阿德涅之线': '阿里',
  'RUAF路障': 'RUAF',
  'Scav地堡': '地堡',
  'Scav小屋': '小屋',
  'ZB-014': '014',
  'ZB-016': '016',
  '下水道检修孔': '检修孔',
  '前往森林的路': '森林路',
  '北部UN路障': '北部路障',
  '医疗帐篷大门': '医疗帐篷',
  '医疗楼外大门': '医疗楼',
  '安全屋撤离点': '安全屋',
  '展览馆检查站': '展览馆',
  '山边围墙缺口': '山边缺口',
  '狙击手撤离点': '狙击手',
  '监控地堡大门': '监控地堡',
  '行政楼地下室': '行政楼',
  '通往海关的路': '海关路',
  '通往灯塔的路': '灯塔路',
  '17号仓库': '17号',
  '临时指挥所': '指挥所',
  '倒塌的吊车': '吊车',
  '停车场大门': '停车场',
  '办公室窗户': '办公室',
  '北部检查站': '北部',
  '医疗区电梯': '医疗区',
  '受损的房屋': '受损屋',
  '地下室入口': '地下入口',
  '地堡密闭门': '地堡门',
  '库房密闭门': '库房门',
  '拖车停车场': '拖车',
  '攀岩者之路': '攀岩者',
  '检查站围墙': '检查站',
  '狙击手路障': '狙击手',
  '行政区大门': '行政区',
  '被毁的道路': '被毁路',
  '走私者小道': '走私小道',
  '走私者的船': '走私船',
  '走私者隧道': '走私隧道',
  '铁路撤离点': '铁路',
  '4号仓库': '4号仓库',
  'UN路障': 'UN路障',
  '东部岩石': '东部岩石',
  '亡者之所': '亡者之所',
  '加热管道': '加热管道',
  '十字路口': '十字路口',
  '南部大路': '南部大路',
  '厂区大门': '厂区',
  '向上通路': '向上通路',
  '围栏破洞': '围栏破洞',
  '坠机现场': '坠机现场',
  '墓穴入口': '墓穴',
  '山边地堡': '山边地堡',
  '山间仓库': '山间仓库',
  '山间小路': '山间',
  '岩石通道': '岩石',
  '峭壁斜坡': '峭壁斜坡',
  '工厂大门': '工厂',
  '工厂棚屋': '工厂棚屋',
  '工厂远角': '工厂远角',
  '库房大门': '库房',
  '旧火车站': '旧火车站',
  '污水管道': '污水管道',
  '湖边小径': '湖边小径',
  '石间小道': '石间小道',
  '码头的船': '码头的船',
  '老加油站': '老加油站',
  '老路大门': '老路大门',
  '装甲列车': '装甲列车',
  '货运电梯': '货运',
  '通风管道': '通风管道',
  '0号门': '0号门',
  '2号门': '2号门',
  '3号门': '3号门',
  'D-2': 'D-2',
  '下水道': '下水道',
  '主电梯': '主电梯',
  '升降梯': '升降梯',
  '地下室': '地下室',
  '污水河': '污水河',
  '那艘船': '那艘船',
  '铁路桥': '铁路桥',
  '灯塔': '灯塔',
  '郊区': '郊区',
  '院子': '院子',
  '隧道': '隧道',
};

// 兜底：先去括号、去引导词，再按「≤4 字原样 / 否则取类型词 / 否则取前 3 字」。
const EXIT_TYPE_WORDS = [
  '载具撤离点', '合作撤离点', '合作撤离', '撤离点', '火车站',
  '检查站', '停车场', '地下室', '办公室', '铁路桥', '藏身处',
  '大门', '仓库', '通道', '铁路', '大路', '小路', '小道', '之路',
  '入口', '楼梯', '围墙', '缺口', '棚屋', '路障', '电梯', '管道', '窗户', '站台'
];
function exitShortFallback(name) {
  const orig = String(name || '').trim();
  const bare = orig.replace(/\s*[（(][^（()）]*[)）]\s*$/, '').trim() || orig;
  const body = bare.replace(/^(通往|前往|去往)/, '').replace(/[的之]/g, '').trim() || bare;
  if (body.length <= 4) return body;
  for (const t of EXIT_TYPE_WORDS) {
    if (body.length > t.length && body.endsWith(t)) return t;
  }
  return body.slice(0, 3);
}

function exitShortName(name) {
  const full = String(name || '').trim();
  return EXIT_SHORT_NAMES[full] || exitShortFallback(full);
}
function renderExtracts() {
  if (!layerOn('extracts')) {
    extracts.replaceChildren();
    document.querySelector('#legend').hidden = true;
    renderedKey = undefined;
    return;
  }
  const key = mapID + '|' + floorImage;
  if (key === renderedKey) return;
  renderedKey = key;
  const pins = (extractData[mapID] || []).filter(pin => pin.image === floorImage);
  const legend = document.querySelector('#legend');
  legend.hidden = pins.length === 0;
  // 短名查表（EXIT_SHORT_NAMES 是人工定稿的 132 条全名 → 短名映射，撞名在表里已经手工分开了）。
  extracts.replaceChildren(...pins.map(pin => {
    const facet = pin.faction === 'scav' || pin.faction === 'shared' ? pin.faction : 'pmc';
    const label = document.createElement('span');
    // 图上只放一个点位小标签（2~4 个字符），全名走 title ——
    // 原来直接把名字写出来，「前往塔科夫的铁路桥」「输电通道（信号弹）」这种一条就横穿半个图，
    // 十几个挤在一起必须靠 deconflict 反复缩字号、上下错位，看着还是一团。
    label.className = 'exit pin ' + facet;
    label.textContent = exitShortName(pin.name);
    const need = Array.isArray(pin.need) ? pin.need : [];
    // 悬停第一行就是全名，后面才是派系与条件。
    label.title = String(pin.name || '')
      + '\n' + (facet === 'shared' ? 'PMC 与 Scav 共用' : facet === 'scav' ? '仅 Scav 可用' : '仅 PMC 可用')
      + (need.length ? '\n' + need.join('\n') : '')
      + (need.length ? (condOk.has(pin.name) ? '\n✓ 本局已勾选：条件已满足' : '\n（条件没勾，路线不会把它当终点；在「最近的撤离点」里点「条件?」）') : '');
    if (!exitUncond(pin)) label.classList.add('cond');
    label.dataset.name = pin.name;
    label.dataset.faction = facet;
    if (need.length) label.dataset.need = JSON.stringify(need);
    if (pin.sw) label.dataset.sw = JSON.stringify(pin.sw);
    const sn = switchNeedOf(pin);
    if (sn.length) {
      label.dataset.swneed = JSON.stringify(sn);
      label.classList.add('swneed');
    }
    label.dataset.u = pin.u;
    label.dataset.v = pin.v;
    if (pin.skip) {
      label.classList.add('other');
      label.title += '\n（数据里标了「不走」，路线不会选它）';
    } else if (!exitUsable(pin)) {
      label.classList.add('other');
      label.title += '（本局' + sideName(raidSide) + '用不上）';
    }
    if (isPreferred(pin)) {
      label.classList.add('pref');
      label.title += '\n★ 已指定为路线终点（再点一次取消）';
    }
    label.onclick = () => setPreferExit(pin);
    label.style.left = (pin.u * 100) + '%';
    label.style.top = (pin.v * 100) + '%';
    placeExitLabel(label);
    return label;
  }));
}
let extractsInited = false;
function initExtracts() {
  if (extractsInited) return;
  extractsInited = true;
  fetch('extracts.json')
    .then(r => (r.ok ? r.json() : null))
    .catch(err => {
      console.error('[extracts] fetch extracts.json failed:', err);
      return null;
    })
    .then(data => {
      if (!data) return;
      extractData = data;
      renderedKey = undefined;
      renderExtracts();
    });
  // 「这个撤离点要先拉闸」：switches.json 里的开关点没有名字（n 只有 Open/Close），
  // 硬绑「最近的开关」会指错方向，所以这里只标出**确定要先动开关**的出口，
  // 闸在哪仍然由「开关」图层自己画（悬停出口时那层会把它点亮）。
  fetch('extract-switchneed.json')
    .then(r => (r.ok ? r.json() : null))
    .catch(err => {
      console.error('[extracts] fetch extract-switchneed.json failed:', err);
      return null;
    })
    .then(d => {
      if (!d) return;
      switchNeed = (d && d.maps) || {};
      renderedKey = undefined;
      renderExtracts();
    });
}
