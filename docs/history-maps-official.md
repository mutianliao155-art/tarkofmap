# 官方底图切层（v1.2.83 ~ v1.2.84）

**一句话**：底图换成 tarkov.dev 官方图之后，`setSvgGroups` 必须真的切层，否则一张图上
五到七层平面会全部叠着画，地形和道路直接糊掉。

## 为什么会踩到

旧简化底图每张只有一个 `main` 组（海关/森林/零号点/工厂是 `basement` + `main`），
所以「不切层」在视觉上没有代价，`setSvgGroups` 里那句

```js
const groups = ((map && map.Floors) || []).filter(f => f.SvgGroup || f.Group);
if (!groups.length) return;
```

就一直这么挂着，没人发现它是个雷。换成官方图之后，官方把**同一张图的上下各层拆成顶层
`<g id>`**，而 `maps.json` 只有工厂有 `Floors` —— 其余九张图 `groups.length === 0`，
直接 return，于是：

- 海关：`Ground_Level` + `Underground_Level` + `First_Floor` + `Second_Floor` + `Third_Floor` 全显示
- 街区：七层全显示
- 实测读 `#mapsvg svg` 里每个 `g[id].style.display`，全都是 `inherit`

## 官方组的真实结构（实测 10 张 svg）

| 图 | 顶层楼层组 |
| --- | --- |
| Woods / Reserve / Lighthouse | `Ground_Level` |
| Terminal | `Ground_Level`、`First_Floor` |
| Interchange | `Ground_Level`、`First_Floor`、`Second_Floor` |
| Customs / GroundZero / Shoreline | `Ground_Level`、`Underground_Level`、`First_Floor`、`Second_Floor`、`Third_Floor` |
| StreetsOfTarkov | 上述 + `Fourth_Floor`、`Fifth_Floor` |
| Factory | `Basement`、`Ground_Floor`、`Second_Floor`、`Third_Floor`（另有无后缀的 `Floor`/`Wall`/`Obstacles`/`Stairs`） |

**关键坑：`X_Floor` 组本身常常是空壳。** 海关 `Second_Floor` 里几乎没东西，实体在
`Buildings-2`、`Big_Buildings-2`、`Small_Buildings-2`、`Garages-2`、`Ladders-2`、
`Streamers-2f`、`Big_red-2f`、`3s-2f`、`2s-2f`（各带 `-locked` 变体）这些**兄弟组**里。
所以只藏 `X_Floor` 等于没藏，必须按后缀一起判。

官方自己也是这么理解的：`site_maps.json` 里 customs 的 `layers[]` 中
`"2nd Floor"` / `"3rd Floor"` 的 `show` 都是 `false`，默认只看地面。

## 判楼层：`suffixOfGroup(id)`

```js
function suffixOfGroup(id) {
  let s = (id || '').replace(/-locked$/, '').replace(/-(up|down)$/, '');
  const m = s.match(/-(U|b|[1-5])f?$/);
  if (m) return m[1] === 'U' ? 'b' : m[1];
  if (/_(Level|Floor)$/.test(s) || s === 'Basement') return null;
  return '';   // 无后缀 = 地面
}
```

| 写法 | 例子 | 归属 |
| --- | --- | --- |
| `-U` / `-b` | `Floor-U` `Stairs-U` `Tarmac-U` `Wall-b` | 地下 |
| `-1`…`-5` | `Buildings-2` `Garages-2` `Floor-3` | 对应楼层 |
| `-1f`…`-5f` | 海关 `Big_red-2f` `Streamers-1f` `3s-2f` | 对应楼层 |
| `-locked` | `3s-1f-locked` `Floors-Locked-2` | 跟前缀走 |
| `-up` / `-down` | `Stairs-2-down` `Stairs-down` | 剥掉再判 |
| `X_Level` / `X_Floor` / `Basement` | | `null`，由精确匹配处理 |
| 其它 | `Roads` `Buildings` `Rocks` `Trees` | 地面 |

**`-up`/`-down` 必须剥**：工厂有 `Stairs-2-down`、`Stairs-3-down`、`Stairs-down`。
不剥的话前两个被判成地面、一直显示 —— 站二楼就能看见通往三楼的楼梯。

## 两支分支

- **有楼层表**（目前只有工厂，四层）：`groups.find(x => x.SvgGroup === g.id || x.Group === g.id)`
  精确命中就按 `floorKeyOf(f) === floorKey` 判；没命中的再用 `suffixOfGroup` 按 `curSuf` 判。
  `curSuf` 由 `sufOf(f)` 推出：`basement*` → `'b'`、`ground*` → `''`、
  `second|third|fourth|fifth_floor` → `'2'..'5'`。
- **无楼层表**：`setSvgGroundOnly(node)`，`OFF_FLOOR_GROUP_RE` 或后缀属于
  `b/1/2/3/4/5` 的一律 `display:none`，其余保持默认。

## 验收判据（唯一有判别力的那条）

`_probe/official-svg/zonefit-layers.html` —— 任务区块多边形（游戏 zone 数据经 `maps.json`
A..F 投到 uv）压在地形上的覆盖率，对比「旧简化底图」vs「官方图只留地面层」。

| 图 | zones | 旧 | 新（地面层） | Δ |
| --- | --- | --- | --- | --- |
| Customs | 74 | 98.17 | 98.59 | +0.42 |
| GroundZero | 20 | 100 | 99.63 | −0.37 |
| Interchange | 30 | 98.22 | 99.11 | +0.89 |
| Lighthouse | 46 | 100 | 100 | 0 |
| Reserve | 40 | 100 | 100 | 0 |
| Shoreline | 59 | 98.55 | 99.85 | +1.30 |
| StreetsOfTarkov | 74 | 99.17 | 99.66 | +0.49 |
| Woods | 46 | 99.94 | 99.94 | 0 |
| Factory | 35 | 96.50 | **93.83** | **−2.67** |
| Terminal | — | 无 zone 多边形（`task-points.json` 里 0 条） | | |

**工厂那 −2.67 不是回归。** `_probe/official-svg/factory-layers.html` 逐组合回测：

| 保留的层 | 覆盖率 |
| --- | --- |
| 旧简化图 | 96.50 |
| 只留地面（无后缀） | 93.83 |
| 地面 + Basement（`-b`） | **96.53** |
| 地面 + 2 楼 | 95.42 |
| 地面 + 3 楼 | 95.65 |

加回地下层就回到旧图水平 —— 那 2.67% 是地下层的合法贡献。工厂是全项目唯一
「地下层本身就是一整块地图」的图（`Basement` 组自己没有 path，实体在 `Floor-b`/
`Stairs-b`/`Wall-b` 里，而 `Ground_Floor` 的 bbox 已铺满整图 0.982），所以它必须
保留楼层切换 —— 它也确实在 `maps.json` 里有 `Floors`，走的是精确匹配那支，不受影响。

**别用留白量或与官方 SVG 的 IoU 当判据**（见 `AGENTS.md`「任务点位渲染契约」）：
我们是简化重绘，坐标系相同但画法不同，IoU 会给反向结论。

## 探针清单

| 文件 | 作用 |
| --- | --- |
| `_probe/layer_ids.py` | 列新旧底图的顶层层组名，一眼看出哪张图变成了多层 |
| `_probe/layer_kind.py` | 按 bbox 占 viewBox 面积判「整张平面」还是「局部补丁」（Ground_Level 类都在 0.98~1.64，其余 0.002~0.87） |
| `_probe/group_suffix.py` | 把所有 `g[id]` 按后缀分桶，确认切层规则覆盖了哪些写法 |
| `_probe/layer_rule_preview.py` | **离线预演 app.js 的 `suffixOfGroup` + 藏层逻辑**，逐图打印「显示 N / 共 M」和藏了谁。改规则先跑这个，不用重启 exe |
| `_probe/official-svg/zonefit-layers.html` | 覆盖率判据主表（旧 vs 新地面层） |
| `_probe/official-svg/factory-layers.html` | 工厂逐层叠加回归，证明 −2.67 的成因 |

**这些 html 必须用 http 打开**（`python -m http.server 8791`），`file://` 下 `fetch` 被 CORS 拦，
页面永远停在 `running…`。跑完 `document.title === 'zf-done'`，结果在 `#o`。

## 真机验证（v1.2.84）

```
海关：#mapsvg svg 里 Ground_Level=vis，Underground_Level/First_Floor/Second_Floor/
      Third_Floor/Buildings-2/Big_red-2f/3s-1f/Locked-1/Garages-2 全部 none
工厂二楼：Second_Floor/Floor-2/Obstacles-2/Stairs-2/Wall-2 = vis，
          Ground_Floor/Basement/Third_Floor/Floor/Floor-3/Wall-3/Stairs-b/Wall-b = none
```

截图：`docs/shots/v1.2.84-customs-layers.png`（海关，地形干净、道路不再糊）。

`/manual-map` 与 `/manual-floor` 只注册了 `POST`；楼层 key 形如
`maps/Factory.svg#Second_Floor`（`floorKeyOf` = `Image + '#' + Group`），直接传 `level2`
会报 `Unknown floor`。
