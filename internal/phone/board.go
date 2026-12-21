package phone

// board.go（原 phone_board.go）：面板类型、攻略/任务/钥匙/目标语义解析、BuildBoard。
//
// 与根目录的两处解耦（T10）：
//   - 原来的 `buildPhoneBoard(env *appEnv, mapID)` 只用到 env.logs，现在收成
//     `BuildBoard(logsDir, mapID)`：本包不认识 appEnv，也不许认识。
//   - 原来的 init() 直接调根目录的 registerDataUpdatedHook(resetPhoneGuideImages)，
//     现在导出 ResetGuideImages()，由根包 phone_bridge.go 的 init() 注册。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tarkovmap/internal/automation"
	"tarkovmap/internal/catalog"
	"tarkovmap/internal/mapstate"
	"tarkovmap/internal/quest"
	"tarkovmap/internal/updater"
)

// ---------------------------------------------------------------------------
// 面板数据
// ---------------------------------------------------------------------------

type Bring struct {
	Kind  string   `json:"kind"` // key / carry
	Name  string   `json:"name"`
	Icon  string   `json:"icon,omitempty"`
	Count int      `json:"count,omitempty"` // 这一局要带几件
	Note  string   `json:"note,omitempty"`  // 目标原文，照着核对
	From  []string `json:"from,omitempty"`
	Done  bool     `json:"done,omitempty"`
}

type Need struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name"`
	Icon    string   `json:"icon,omitempty"`
	Need    int      `json:"need,omitempty"`
	Got     int      `json:"got,omitempty"`
	FIR     bool     `json:"fir,omitempty"`
	Where   string   `json:"where,omitempty"`
	Verdict string   `json:"verdict,omitempty"`
	Tasks   []string `json:"tasks,omitempty"`
}

// Pick 是「这局该捡什么」的一条：任务要的、藏身处缺的、值钱的、能开门的。
type Pick struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name"`
	Icon    string `json:"icon,omitempty"`
	Group   string `json:"group"` // task / house / value / key
	Why     string `json:"why,omitempty"`
	Price   int64  `json:"price,omitempty"`
	PerSlot int64  `json:"perSlot,omitempty"`
	Count   int    `json:"count,omitempty"`
}

type Point struct {
	Floor string `json:"floor,omitempty"`
	Desc  string `json:"desc,omitempty"`
	Img   string `json:"img,omitempty"`
	Step  int    `json:"step,omitempty"`
}

type Goal struct {
	Text string   `json:"text"`
	Tip  string   `json:"tip,omitempty"`
	Imgs []string `json:"imgs,omitempty"`
}

type Task struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Trader string  `json:"trader"`
	Level  any     `json:"level,omitempty"`
	Status string  `json:"status"`
	Intro  string  `json:"intro,omitempty"`
	Needs  []Need  `json:"needs,omitempty"`
	Points []Point `json:"points,omitempty"`
	Goals  []Goal  `json:"goals,omitempty"`
}

type Board struct {
	Map        string    `json:"map"`
	MapName    string    `json:"mapName"`
	Raid       string    `json:"raid"`
	Phase      string    `json:"phase"`
	Elapsed    int       `json:"elapsed"`
	InRaid     bool      `json:"inRaid"`
	Foreground bool      `json:"foreground"`
	SnapKey    string    `json:"snapKey,omitempty"`
	Bring      []Bring   `json:"bring"`
	Needs      []Need    `json:"needs"`
	TurnIn     []Need    `json:"turnIn"`
	Pick       []Pick    `json:"pick"`
	Tasks      []Task    `json:"tasks"`
	Loot       []LootRow `json:"loot"`
	Baseline   bool      `json:"baseline"`
	ScannedAt  int64     `json:"scannedAt"`
	Error      string    `json:"error,omitempty"`
}

type guideGoal struct {
	Text string   `json:"text"`
	Tip  string   `json:"tip"`
	Imgs []string `json:"imgs"`
}

type guideTask struct {
	Intro  string      `json:"intro"`
	Unlock string      `json:"unlock"`
	Goals  []guideGoal `json:"goals"`
}

// guideStore 缓存 task-guides.json 的解析结果，按 sourceStamp 判重。
// 以前是 sync.Once：换掉攻略（/update-data 或手工补）之后，手机上的任务详情还是旧文字。
var guideStore struct {
	sync.Mutex
	guides map[string]guideTask
	stamp  string
}

// LoadGuides 读 task-guides.json 并解析成「任务 id → 攻略」。
func LoadGuides() map[string]guideTask {
	raw := loadLayerFile(AppDir(), "task-guides.json")
	stamp := sourceStamp(raw)
	guideStore.Lock()
	defer guideStore.Unlock()
	if guideStore.guides != nil && guideStore.stamp == stamp {
		return guideStore.guides
	}
	guides := map[string]guideTask{}
	if len(raw) == 0 || json.Unmarshal(raw, &guides) != nil {
		logEvent("phone: task-guides.json 解析失败，任务详情没有攻略文字")
		// 不缓存失败态：文件修好后下一次请求就能用上（调用方对 nil map 是安全的，取值得零值）。
		if guideStore.guides != nil {
			return guideStore.guides
		}
		return guides
	}
	guideStore.guides, guideStore.stamp = guides, stamp
	return guides
}

// GuideImgs 把攻略里的图片 URL 换成本地 guide-images 路径。
// 规则：只取 URL 最后一段当文件名，且文件必须真的在 guide-images 里 ——
// 少一张就让详情页出一个 404 破图，比不显示更糟。
// 相对前缀 `../` 的原因和点位图一样：手机走 /<token>/phone/，绝对路径会绕过令牌。
//
// 文件清单是懒建的缓存：以前用 sync.Once 建一次就钉死，往 guide-images/ 里补一张图
// 必须重启 exe 才认。现在加锁缓存 + 提供 ResetGuideImages()，
// /update-data 收尾（invalidateDataCaches）会清一次，新增的攻略图立刻生效。
var (
	guideImgMu  sync.Mutex
	guideImgSet map[string]bool
)

func guideImgExists(name string) bool {
	guideImgMu.Lock()
	defer guideImgMu.Unlock()
	if guideImgSet == nil {
		dir := filepath.Join(AppDir(), "guide-images")
		ents, err := os.ReadDir(dir)
		if err != nil {
			logEvent("phone: guide-images 读不到：" + err.Error())
			return false
		}
		set := make(map[string]bool, len(ents))
		for _, e := range ents {
			if !e.IsDir() {
				set[e.Name()] = true
			}
		}
		guideImgSet = set
	}
	return guideImgSet[name]
}

// ResetGuideImages 丢掉攻略图清单缓存，下次查询重新扫目录。
//
// 迁移前这里是根目录 phone_board.go 的 init() 注册（registerDataUpdatedHook(resetPhoneGuideImages)）；
// 子包不许依赖根目录，所以只导出这个入口，注册由根包 phone_bridge.go 的 init() 做。
func ResetGuideImages() {
	guideImgMu.Lock()
	guideImgSet = nil
	guideImgMu.Unlock()
}

// GuideImageExists 查攻略图清单里有没有这张图（清单懒建；根目录桥接与用例都走这里）。
func GuideImageExists(name string) bool { return guideImgExists(name) }

// SetGuideImageCacheForTest 预置/清空攻略图清单缓存。
//
// 为什么需要它：清单是包级懒缓存，用例要验「失效之后会重扫」就得先造出「已经扫过一次」
// 的状态。迁移前那几行是用例直接摸 phoneGuideImgMu / phoneGuideImgSet 的；缓存搬进子包后
// 只能经这个显式口子，语义逐字等价（set 为 nil 就是清空）。
func SetGuideImageCacheForTest(set map[string]bool) {
	guideImgMu.Lock()
	if set == nil {
		guideImgSet = nil
	} else {
		guideImgSet = set
	}
	guideImgMu.Unlock()
}

// GuideImgs 是 guideImgs 的导出名：把攻略里的图片 URL 换成本地 guide-images 路径
// （根目录桥接与用例都走这里，实现只留一份）。
func GuideImgs(urls []string) []string { return guideImgs(urls) }

func guideImgs(urls []string) []string {
	var out []string
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		name := u
		if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
			name = name[i+1:]
		}
		if i := strings.IndexAny(name, "?#"); i >= 0 {
			name = name[:i]
		}
		if name == "" || !guideImgExists(name) {
			continue
		}
		out = append(out, "../guide-images/"+name)
	}
	return out
}

// tasksStore 缓存 ParseTasks 的结果。
//
// 为什么值得缓存：tasks.json 354 KB / 719 条任务，json.Unmarshal 一次几十毫秒；
// 而 /phone/board、/phone/snap、/phone/find 每次请求都要一份 *TasksFile，
// 手机端 3 秒一轮就是每 3 秒解一遍。这里照 taskpoints.go 的做法按 sourceStamp 判重：
// 指纹一样就直接返回同一个指针，磁盘上 tasks.json 被热替换了指纹就变、自动重解。
//
// **返回的 *TasksFile 只读，调用方不许改**：目前三处用法都是 range tf.Tasks 只取
// ID / Name / Maps / Objectives（Judge 建 nameOf、BuildBoard 找本图任务），
// 没有一处写入。共享同一份对象因此是安全的；要加写操作必须先深拷贝。
var tasksStore struct {
	sync.Mutex
	file  *updater.TasksFile
	stamp string
}

// ParseTasks 读 tasks.json 并解析成任务表（带按指纹判重的缓存）。
func ParseTasks() *updater.TasksFile {
	raw := loadTasks(AppDir())
	if len(raw) == 0 {
		return nil
	}
	stamp := sourceStamp(raw)
	tasksStore.Lock()
	defer tasksStore.Unlock()
	if tasksStore.file != nil && tasksStore.stamp == stamp {
		return tasksStore.file
	}
	var file updater.TasksFile
	if json.Unmarshal(raw, &file) != nil {
		return nil
	}
	tasksStore.file, tasksStore.stamp = &file, stamp
	return &file
}

// keysForMap 读 keys.json：图 id → 该图钥匙名表。
func keysForMap(mapID string) []string {
	raw := loadKeys(AppDir())
	if len(raw) == 0 {
		return nil
	}
	var all map[string][]string
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	out := all[mapID]
	if len(out) == 0 {
		out = all[updater.DataAlias[mapID]]
	}
	return out
}

var (
	// 数字位数不设上限：以前写死 {2,3}，正则只能从长数字串中间凑够长度，
	// 「1012 号房间」被切成「012 号房间」，1012 号房间钥匙反而一条都命中不了。
	roomRe   = regexp.MustCompile(`(\d+)\s*(?:号)?\s*(?:房间|房|室)`)
	keyRe    = regexp.MustCompile(`([\p{Han}A-Za-z0-9][\p{Han}A-Za-z0-9\-–—· ]{0,20}?钥匙(?:卡)?)`)
	keyParen = regexp.MustCompile(`[（(][^）)]*[)）]`)
	keyNoise = regexp.MustCompile(`^(?:用|使用|找到|取得|拿到|拿走|捡起|带上?|打开|需要|先|再|从|在|把|将|去找)\s*`)
)

// keysIn 照 app.js 的 gearKeysOf 抄过来的：全名命中 → 房间号命中 → 文本里的「XX钥匙」。
func keysIn(desc string, mapKeys []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, k := range mapKeys {
		base := strings.TrimSpace(keyParen.ReplaceAllString(k, ""))
		if quest.RuneLen(base) >= 4 && containsWhole(desc, base) {
			add(k)
		}
	}
	// 房间号：必须按「完整数字」匹配。以前直接 strings.Contains(k, num)，
	// 「12 号房间」会把「1012 号房间钥匙」一起列进来（12 是 1012 的尾巴）。
	for _, m := range roomRe.FindAllStringSubmatchIndex(desc, -1) {
		// 起点紧贴数字 = 号码是从长数字串中间截出来的（防 `\d+` 回溯），不用它配钥匙。
		if m[0] > 0 && isASCIIDigitByte(desc[m[0]-1]) {
			continue
		}
		num := desc[m[2]:m[3]]
		for _, k := range mapKeys {
			if hasNumToken(k, num) {
				add(k)
			}
		}
	}
	for _, m := range keyRe.FindAllStringSubmatch(desc, -1) {
		name := strings.TrimSpace(keyNoise.ReplaceAllString(m[1], ""))
		name = strings.Trim(name, "的、， ")
		// 库里命中才列（换成正式名）。库里没命中的短语一律不塞进必带清单：
		// 「宁可少列，不要列错」—— 从前这里还有一条 `else if runeLen(fixed) >= 3`，
		// 会把「找到并带上那个东西」这类动词短语整句当成物品名加进来。
		if fixed, ok := fixItemName(name); ok {
			add(fixed)
		}
	}
	return out
}

// containsWhole 是带「数字完整」边界的 strings.Contains：base 以数字开头/结尾时，
// 它在 desc 里出现的位置左右不能紧邻别的数字。
// 否则全名命中那一段会把「12号房间钥匙」认成出现在「1012号房间钥匙」里。
func containsWhole(desc, base string) bool {
	if base == "" {
		return false
	}
	headDigit := isASCIIDigitByte(base[0])
	tailDigit := isASCIIDigitByte(base[len(base)-1])
	for from := 0; ; {
		j := strings.Index(desc[from:], base)
		if j < 0 {
			return false
		}
		j += from
		end := j + len(base)
		leftOK := !headDigit || j == 0 || !isASCIIDigitByte(desc[j-1])
		rightOK := !tailDigit || end == len(desc) || !isASCIIDigitByte(desc[end])
		if leftOK && rightOK {
			return true
		}
		from = j + 1
		if from+len(base) > len(desc) {
			return false
		}
	}
}

// hasNumToken 判断 s 里有没有一个「完整的数字」等于 num：前后都不能紧邻别的数字。
// 用来做房间号匹配（"12" 不该命中 "1012"）。
func hasNumToken(s, num string) bool {
	if num == "" || len(num) > len(s) {
		return false
	}
	for from := 0; from <= len(s)-len(num); {
		j := strings.Index(s[from:], num)
		if j < 0 {
			return false
		}
		j += from
		end := j + len(num)
		leftOK := j == 0 || !isASCIIDigitByte(s[j-1])
		rightOK := end == len(s) || !isASCIIDigitByte(s[end])
		if leftOK && rightOK {
			return true
		}
		from = j + 1
	}
	return false
}

func isASCIIDigitByte(b byte) bool { return b >= '0' && b <= '9' }

// leadVerbStrip 是从目标描述里抠出来的名字前面常粘着的动词
// （「上交Shturman的宝箱钥匙」整句抠出来会带上「上交」）。
var leadVerbStrip = []string{
	"上交", "交给", "交付", "出售", "找到并", "并获取", "并找到", "并带回", "并交给",
	"找到", "搜索", "携带", "带去", "带上", "拿出", "取出", "取得", "拿起",
	"使用", "放置", "藏匿", "安放",
}

// ordinalStrip 去掉「第一个/第四辆」这种序数前缀（目标描述里到处是）。
var ordinalStrip = []string{
	"第一个", "第二个", "第三个", "第四个", "第五个", "第六个", "第七个", "第八个",
	"第一辆", "第二辆", "第三辆", "第四辆", "第一块", "第二块", "第三块",
}

// vagueNames 是「看上去像物品、其实啥也没说」的词，不能单独当成一件要带/要找的东西。
var vagueNames = map[string]bool{
	"物品": true, "东西": true, "货物": true, "战利品": true, "物资": true,
	"装备": true, "武器": true, "配件": true, "样本": true, "资料": true,
	"信息": true, "文件": true, "他的": true, "她的": true,
}

// pronounPrefix 是指代人的前缀（「搜索 Shturman 的尸体，找到他的储物箱钥匙」）。
var pronounPrefix = []string{"他的", "她的", "它的", "该", "这个", "那个"}

// fixItemName 把抠出来的名字收拾干净，并尽量换成物品库里的正式名。
// 返回 (名字, 是否在库里命中)；库里没命中且带代词时返回空串（宁可少列，不要列错）。
func fixItemName(name string) (string, bool) {
	s := strings.TrimSpace(name)
	for i := 0; i < 3; i++ {
		changed := false
		for _, v := range leadVerbStrip {
			if strings.HasPrefix(s, v) && quest.RuneLen(s) > quest.RuneLen(v) {
				s = strings.TrimSpace(strings.TrimPrefix(s, v))
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	s = strings.Trim(s, " 的、，。：:　")
	for _, o := range ordinalStrip {
		if strings.HasPrefix(s, o) && quest.RuneLen(s) > quest.RuneLen(o) {
			s = strings.TrimSpace(strings.TrimPrefix(s, o))
		}
	}
	s = strings.Trim(s, " 的、，。：:　")
	if s == "" || vagueNames[s] {
		return "", false
	}
	if it := itemByName(s); it != nil {
		return it.Name, true
	}
	for _, p := range pronounPrefix {
		if strings.HasPrefix(s, p) {
			rest := strings.TrimSpace(strings.TrimPrefix(s, p))
			if it := itemByName(rest); it != nil {
				return it.Name, true
			}
			return "", false
		}
	}
	return s, false
}

var carryKeywords = []struct {
	re    *regexp.Regexp
	name  string
	types string // 空 = 不看类型
}{
	{regexp.MustCompile(`(?i)MS2000`), "MS2000 指示器", `^(mark|useItem|giveItem)$`},
	{regexp.MustCompile(`信号棒|信号弹|照明弹`), "信号棒/信号弹", ""},
	{regexp.MustCompile(`冰镐`), "冰镐", `^(useItem|giveItem)$`},
	{regexp.MustCompile(`(?i)SAS\s*硬盘`), "SAS 硬盘", `^(plantItem|plantQuestItem|giveItem)$`},
	{regexp.MustCompile(`(?i)U\s?盘|闪存盘`), "U 盘", `^(plantItem|plantQuestItem|giveItem)$`},
}

var carryTypeRe = map[string]*regexp.Regexp{
	"plantItem":      regexp.MustCompile(`(?:藏匿|放置|安置|埋设)\s*(?:一个|一支|一把|一枚|一颗|任意一个|任意)?\s*([^，。；]{2,40})`),
	"plantQuestItem": regexp.MustCompile(`(?:藏匿|放置|安置|埋设)\s*(?:一个|一支|一把|一枚|一颗|任意一个|任意)?\s*([^，。；]{2,40})`),
	"useItem":        regexp.MustCompile(`(?:使用|用)\s*(?:一个|一支|一把)?\s*([^，。；]{2,40})`),
	"giveItem":       regexp.MustCompile(`(?:交付|交给|上交)\s*(?:一个|一支|一把|一枚)?\s*([^，。；]{2,40})`),
	// 「在森林找到并获取第一个单轴光纤陀螺仪」「取得物品：青铜怀表」
	"findItem":      regexp.MustCompile(`(?:找到并获取|找到并拿到|找到|取得|获取|获得|寻找|拾取)\s*(?:物品[：:]|该物品)?\s*(?:一个|一支|一把|一枚|任意)?\s*([^，。；]{2,40})`),
	"findQuestItem": regexp.MustCompile(`(?:找到并获取|找到|取得|获取|获得|寻找|拾取)\s*(?:物品[：:]|该物品)?\s*(?:一个|一支|一把|一枚|任意)?\s*([^，。；]{2,40})`),
}

// ---------------------------------------------------------------------------
// 目标语义：一条 objective 是「带进去」「战局里找」还是「回城交」
//
// 全库 1424 条目标（tasks.json，506 个任务）的类型分布：
//
//	giveItem 297 / visit 204 / shoot 196 / findItem 144 / plantItem 127 /
//	findQuestItem 108 / giveQuestItem 95 / extract 86 / mark 76 / buildWeapon 30 /
//	plantQuestItem 15 / traderLevel 10 / useItem 9 / taskStatus 9 /
//	sellItem 5 / skill 5 / globalVariable 4 / experience 2 / traderStanding 1 / dialogue 1
//
// 逐条核过描述文本后的判据：
//
//	plantItem / plantQuestItem / useItem → 带进去（放/用，东西得自己备）
//	mark 且含「放置/安置/埋设/放下/藏匿」→ 带进去（全库仅 5 条：恶意环伺 ×2、信号 - 3 ×3，都是信号干扰器）
//	mark 其余 67 条 → 忽略（用任务发的标记器；顺利搬迁那 3 条英文原文也是 MS2000 标记）
//	findItem / findQuestItem → 战局里找（FIR）
//	giveItem / giveQuestItem 且含「找到/取得」→ 战局里找（全库 156 条，措辞「上交战局中找到的…」= FIR 交付）
//	giveItem / giveQuestItem 其余 → 回城交（可以买、仓库里有就行，不必带进图）
//	visit / shoot / extract / buildWeapon / … → 忽略（没有要带的东西）
const (
	roleCarry  = "carry"  // 带进图
	roleFind   = "find"   // 战局里找
	roleTurnIn = "turnin" // 回城交
	roleSkip   = "skip"   // 与本局无关
)

var (
	placeVerb = regexp.MustCompile(`放置|安置|埋设|放下|藏匿`)
	foundWord = regexp.MustCompile(`找到|取得|获得|获取`)
	countRe   = regexp.MustCompile(`(?:[×xX*]\s*(\d+))|(\d+)\s*(?:个|件|支|枚|瓶|份|把|包|台|张)`)
	cnCountRe = regexp.MustCompile(`(一|二|两|三|四|五|六|七|八|九|十)\s*(?:个|件|支|枚|瓶|份|把|包|台|张)`)
	cnNum     = map[string]int{"一": 1, "二": 2, "两": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9, "十": 10}
	// countSkipRe 标出「这段里的数字不是物品数量」的分句：击杀战果、距离描述。
	countSkipRe = regexp.MustCompile(`消灭|击杀|击毙|杀死|杀掉|射杀|清除|干掉|距离|米外|米处|米内|开外`)
)

// roleOf 判定这条目标属于哪一类。
func roleOf(typ, desc string) string {
	switch typ {
	case "plantItem", "plantQuestItem", "useItem":
		return roleCarry
	case "mark":
		if placeVerb.MatchString(desc) {
			return roleCarry
		}
		return roleSkip
	case "findItem", "findQuestItem":
		return roleFind
	case "giveItem", "giveQuestItem":
		if foundWord.MatchString(desc) {
			return roleFind
		}
		return roleTurnIn
	}
	return roleSkip
}

// countIn 从描述里读数量：「×2」「2 个」「两个」，默认 1。
//
// 只读「物品数量」，不读战果/距离：目标描述里常带「消灭 5 个 Scav」「在距离 100 米处」
// 这类句子，直接正则扫描会把 5 / 100 当成要带的数量，于是清单上写「×5」。
// 做法是按分句切开，击杀/距离类的分句整句跳过。
func countIn(desc string) int {
	for _, clause := range strings.FieldsFunc(desc, func(r rune) bool {
		switch r {
		case '，', '。', '；', '、', ',', ';':
			return true
		}
		return false
	}) {
		if countSkipRe.MatchString(clause) {
			continue
		}
		if n := countInText(clause); n > 0 {
			return n
		}
	}
	return 1
}

// countInText 在一句（或一个分句）里找数量，找不到返回 0。
func countInText(desc string) int {
	if m := countRe.FindStringSubmatch(desc); len(m) == 3 {
		if m[1] != "" {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 50 {
				return n
			}
		}
		if m[2] != "" {
			if n, err := strconv.Atoi(m[2]); err == nil && n > 0 && n <= 50 {
				return n
			}
		}
	}
	if m := cnCountRe.FindStringSubmatch(desc); len(m) == 2 {
		if n, ok := cnNum[m[1]]; ok {
			return n
		}
	}
	return 0
}

// itemInDesc 拿物品全名在描述里做最长匹配（已规范化），命中就返回库里那件，带图标与 id。
// 全库实测：plant 类规范化后 54% 能命中、find 类 63%；命不中的退回正则/原文，不硬凑。
var (
	noiseOnce sync.Once
	noiseSet  map[string]bool
)

// descIndex 是 itemInDesc 的预筛表：别名前两个字 → idx.Sorted 下标。
//
// 为什么需要它：idx.Sorted 有 1.5 万条别名，一条任务目标就要把 1.5 万个字符串各扫一遍
// strings.Contains（每条目标都扫，一屏几十条就是几十万次）。而「某个别名是不是描述的子串」
// 有一个便宜的必要条件：**别名的前两个字符必然在描述里相邻出现**（子串的头部当然也在原文里）。
// 于是按「别名前两字」建倒排表，查的时候把描述的所有相邻两字取出来合并，候选就只剩几百条，
// 再对这几百条做 Contains 并按原顺序取第一个 —— 匹配结果与全扫逐条等价。
//
// 表按物品索引指针判重：items.json 变了 loadItems 会给新指针，这里自动重建。
type descIndex struct {
	idx  *catalog.ItemIndex
	head map[[2]rune][]int32
}

var descIndexStore struct {
	sync.Mutex
	cur *descIndex
}

func descIndexFor(idx *catalog.ItemIndex) *descIndex {
	descIndexStore.Lock()
	defer descIndexStore.Unlock()
	if cur := descIndexStore.cur; cur != nil && cur.idx == idx {
		return cur
	}
	head := make(map[[2]rune][]int32, len(idx.Sorted)/4)
	for i, it := range idx.Sorted {
		var key [2]rune
		n := 0
		for _, r := range it.Norm {
			key[n] = r
			n++
			if n == 2 {
				break
			}
		}
		if n < 2 {
			continue
		}
		head[key] = append(head[key], int32(i))
	}
	cur := &descIndex{idx: idx, head: head}
	descIndexStore.cur = cur
	return cur
}

// descCandidateIdx 返回可能与 nd 匹配的 idx.Sorted 下标（升序，即原扫描顺序）。
// 必要条件：命中项是 nd 的子串 → 它的前两字必是 nd 的某个相邻两字 → 一定在候选里。
func descCandidateIdx(idx *catalog.ItemIndex, nd string) []int32 {
	cur := descIndexFor(idx)
	rs := []rune(nd)
	if len(rs) < 2 {
		return nil
	}
	seen := make(map[int32]struct{}, 64)
	out := make([]int32, 0, 64)
	for i := 0; i+1 < len(rs); i++ {
		for _, j := range cur.head[[2]rune{rs[i], rs[i+1]}] {
			if _, dup := seen[j]; dup {
				continue
			}
			seen[j] = struct{}{}
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func itemInDesc(desc string) *catalog.ItemInfo {
	return itemInDescIdx(loadItems(), desc)
}

// itemInDescIdx 是 itemInDesc 的本体，物品索引由调用方给（单测用合成库比对全扫结果）。
func itemInDescIdx(idx *catalog.ItemIndex, desc string) *catalog.ItemInfo {
	if idx == nil {
		return nil
	}
	nd := catalog.NormName(desc)
	if quest.RuneLen(nd) < 3 {
		return nil
	}
	// 先过预筛表把不可能命中的别名挡掉，再按原顺序对候选做真正的字符串比对。
	for _, i := range descCandidateIdx(idx, nd) {
		it := idx.Sorted[i]
		// 归一化名建库时算好了（it.Norm / it.NormLen），这里不再对全库现算。
		nn := it.Norm
		if it.NormLen < 3 {
			continue
		}
		// 地图名 / 商人名在 items.json 里也有同名道具（「塔科夫街区」「Prapor」），
		// 它们在目标描述里出现得比真物品还勤，必须当噪声跳过，否则「取得记录」会变成「找塔科夫街区」。
		if noiseName(nn) {
			continue
		}
		// 三四个字母的缩写（PRA / ADAR）在中文描述里到处碰巧出现，不能当物品名用。
		if asciiOnly(it.Name) && it.NormLen <= 4 {
			continue
		}
		if strings.Contains(nd, nn) {
			// sorted 里同时存了 n/e/s 三种别名，命中别名要换回官方名（「摄像头」→「WIFI摄像头」）
			if full, ok := idx.ByID[it.ID]; ok {
				return full
			}
			return it
		}
	}
	return nil
}

// itemByName 按名字取库里的物品（先精确、再用「库名包含候选」补全前缀，只补不超过 6 字）。
func itemByName(name string) *catalog.ItemInfo {
	idx := loadItems()
	if idx == nil || name == "" {
		return nil
	}
	nn := catalog.NormName(name)
	if quest.RuneLen(nn) < 2 {
		return nil
	}
	if it, ok := idx.Exact[nn]; ok {
		if full, ok2 := idx.ByID[it.ID]; ok2 {
			return full
		}
		return it
	}
	// 「摄像头」→「WIFI摄像头」是有用的补全；「物品」→「物品箱」不是，所以要求候选够长。
	if quest.RuneLen(nn) < 3 {
		return nil
	}
	for _, it := range idx.Sorted {
		lib := it.Norm
		if it.NormLen < quest.RuneLen(nn) {
			break
		}
		if it.NormLen-quest.RuneLen(nn) > 6 {
			continue
		}
		if strings.Contains(lib, nn) {
			if full, ok := idx.ByID[it.ID]; ok {
				return full
			}
			return it
		}
	}
	return nil
}

// needsMarker 判断一条 mark 类目标是不是「用 MS2000 标记」。
// 全库 30 个任务、67 条目标是这种写法（「使用MS2000指示器标记…」），
// 它们不涉及任何物品清单，但没带标记器就白跑一趟，所以必须进「必带」。
func needsMarker(desc string) bool {
	// 游戏里所有「标记」类目标都用 MS2000 指示器，而任务描述经常省掉工具名
	//（「标记第一辆BMP-2步战车」），所以「标记」本身就是判据。
	if strings.Contains(desc, "标记") {
		return true
	}
	d := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(desc, " ", ""), "-", ""))
	return strings.Contains(d, "MS2000")
}

// noiseName 判断一个规范化后的物品名是不是「地名/商人名」这类假物品。
func noiseName(nn string) bool {
	noiseOnce.Do(func() {
		noiseSet = map[string]bool{}
		for _, m := range mapstate.Maps() {
			noiseSet[catalog.NormName(m.Title)] = true
			noiseSet[catalog.NormName(m.Name)] = true
		}
		for _, nm := range []string{
			"塔科夫街区", "街区", "海关", "海岸线", "森林", "立交桥", "实验室", "储备站",
			"灯塔", "工厂", "塔科夫", "港口", "郊区", "商业区",
			"prapor", "therapist", "fence", "skier", "peacekeeper", "mechanic",
			"ragman", "jaeger", "lightkeeper", "btr",
		} {
			noiseSet[catalog.NormName(nm)] = true
		}
	})
	return noiseSet[nn]
}

// carryName 给一条目标算出「要带的东西叫什么」。
// 优先级：库里命中的物品全名 → 正则抽出的短语 → 目标原文裁短后的名词；
// 最后一步只收「看着像物品」的结果，否则返回空（宁可这条目标不列出，也不编一个假名字）。
func carryName(desc, typ string) (string, string) {
	name, icon, _ := carryItem(desc, typ)
	return name, icon
}

// carryItem 和 carryName 完全一样，只是把「库里命中的那件物品」也带回来。
//
// 为什么要多这个返回值：BuildBoard 先拿名字/图标，紧接着又对同一条 o.Desc 调了一次
// itemInDesc(o.Desc) 去取 itemID —— 那是第二次全库（上万个别名）扫描，
// 每个任务每条目标都要多扫一遍。命中结果本来就产生了，顺手带出去就行。
func carryItem(desc, typ string) (string, string, *catalog.ItemInfo) {
	if it := itemInDesc(desc); it != nil {
		return it.Name, it.Icon, it
	}
	if names := carryIn(desc, typ); len(names) > 0 {
		for _, n := range names {
			if fixed, ok := fixItemName(n); ok {
				return fixed, "", nil
			}
		}
		if fixed, _ := fixItemName(names[0]); fixed != "" {
			return fixed, "", nil
		}
	}
	if s := descShort(desc); s != "" {
		// 只认物品库里真的存在的名字：从整句里截出来的片段（「找到的物品」
		// 「并获取第一个单轴光纤陀螺仪」）宁可这一条不列，也不往清单里塞假名字。
		if fixed, ok := fixItemName(s); ok && plausibleNoun(fixed) {
			return fixed, "", nil
		}
	}
	return "", "", nil
}

// asciiOnly 判断是不是纯 ASCII 字符串。
func asciiOnly(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

// plausibleNoun 粗筛「这像不像一个物品名」，专挡「收集任何与…有关的信息」这类整句。
func plausibleNoun(s string) bool {
	n := quest.RuneLen(s)
	if n < 2 || n > 20 {
		return false
	}
	if asciiOnly(s) && n <= 4 {
		return false
	}
	for _, bad := range []string{"任何", "有关", "信息", "下落", "相关", "关于", "某个", "某种", "一下", "的时候"} {
		if strings.Contains(s, bad) {
			return false
		}
	}
	return true
}

// descShort 把「在海岸线第一个信号源放置信号干扰器」压成「信号干扰器」这种能看的短名。
// 步骤：找句子里最早的动词 → 扔掉地点前缀和动词本身 → 剩下名词。
func descShort(desc string) string {
	s := strings.TrimSpace(desc)
	best, bestVerb := -1, ""
	for _, v := range leadVerbs {
		if i := strings.Index(s, v); i >= 0 && (best < 0 || i < best || (i == best && len(v) > len(bestVerb))) {
			best, bestVerb = i, v
		}
	}
	if best == 0 {
		s = strings.TrimSpace(s[len(bestVerb):])
	} else if best > 0 {
		if after := strings.TrimSpace(s[best+len(bestVerb):]); after != "" {
			s = after
		}
	}
	s = strings.Trim(s, " 的、，。：:　")
	s = strings.TrimPrefix(s, "一个")
	s = strings.TrimPrefix(s, "任意")
	s = strings.TrimPrefix(s, "所有")
	s = strings.TrimSpace(s)
	if quest.RuneLen(s) > 30 {
		s = string([]rune(s)[:30]) + "…"
	}
	return s
}

// leadVerbs 是任务目标里常见的引导动词，按长度降序（先匹配长的，避免「获取」吃掉「获取到」）。
var leadVerbs = []string{
	"获取到", "在战局中找到", "战局中找到", "取得", "找到", "获取", "获得", "拿到",
	"上交", "交给", "交付", "带给", "带出", "带回", "带来", "放置", "安置", "埋设",
	"放下", "藏匿", "使用", "消灭", "杀掉", "标记出", "标记", "安装",
}

// carryIn 从目标描述里认出「要带进图的东西」。
func carryIn(desc, typ string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.Trim(strings.TrimSpace(v), "的、，")
		if i := strings.IndexAny(v, "标记打开激活对给"); i > 1 && typ == "useItem" {
			v = strings.TrimSpace(v[:i])
		}
		// 抠出来的片段先换成物品库里的正式名（「摄像头」→「WIFI摄像头」），
		// 库里没有的再交给下面的兜底判断。
		if fixed, ok := fixItemName(v); ok {
			v = fixed
		}
		if quest.RuneLen(v) < 2 || quest.RuneLen(v) > 40 || seen[v] {
			return
		}
		if v == "找到的物品" || v == "物品" || v == "东西" || v == "战利品" {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	if re := carryTypeRe[typ]; re != nil {
		if m := re.FindStringSubmatch(desc); len(m) == 2 {
			add(strings.ReplaceAll(m[1], "并", ""))
			add(strings.ReplaceAll(m[1], "和", ""))
		}
	}
	for _, kw := range carryKeywords {
		if kw.types != "" {
			if ok, _ := regexp.MatchString(kw.types, typ); !ok {
				continue
			}
		}
		if kw.re.MatchString(desc) {
			add(kw.name)
		}
	}
	return out
}

// BuildBoard 组装一屏数据。mapID 为空就用日志/最近一局识别到的图。
//
// logsDir 是游戏日志目录（迁移前取自 env.logs）：本包不认识根包的 appEnv，
// 而这个函数只用到它这一个字段。空串 = 不解析战局日志。
func BuildBoard(logsDir, mapID string) Board {
	board := Board{Bring: []Bring{}, Needs: []Need{}, TurnIn: []Need{}, Tasks: []Task{}, Loot: []LootRow{}}
	var active mapstate.Raid
	if logsDir != "" {
		if found, err := mapstate.DetectRaid(logsDir); err == nil {
			active = found
		}
	}
	if mapID == "" {
		// 桌面端手动选的图优先：玩家在电脑上点了「海关」，手机面板也该立刻看海关。
		// 日志识别要等开局几十秒后才有结果，而且换图/换局时这里会自动交还（规则在 PickedMap 里）。
		if id := mapstate.DefaultManager.PickedMap(active.Raid); id != "" {
			mapID = id
		}
	}
	if mapID == "" {
		mapID = active.ID
	}
	if mapID == "" {
		if id, _ := mapstate.DefaultManager.RememberedMap(); id != "" {
			mapID = id
		}
	}
	board.Map, board.Raid, board.Phase = mapID, active.Raid, active.Phase
	if m, ok := mapstate.Maps()[mapID]; ok {
		board.MapName = m.Title
		if board.MapName == "" {
			board.MapName = m.Name
		}
	}
	if active.ID != "" && active.Phase == mapstate.PhaseRaid {
		board.InRaid = true
		if !active.Since.IsZero() {
			board.Elapsed = int(time.Since(active.Since).Seconds())
		}
	}
	board.Foreground = automation.ForegroundTarkov()
	if k := automation.CurrentShotKey(); k.Name != "" {
		board.SnapKey = k.Name
	}

	state := quest.LoadTaskState()
	selected := map[string]bool{}
	for _, id := range state.IDs {
		selected[id] = true
	}
	done := map[string]bool{}
	for _, id := range state.Done {
		done[id] = true
	}
	tf := ParseTasks()
	guides := LoadGuides()
	mapKeys := keysForMap(mapID)
	// 点位库在任务循环外取一次：loadTaskPoints 以前写在循环里，每个任务重取一遍。
	tpAll := quest.LoadTaskPoints()
	// 判定上下文只给「刚拿到」那一段用，所以是懒建的：
	// 这一屏没有要判的东西时（刚进局、清单是空的），连一次物品库/任务索引都不用碰。
	var jctx *JudgeCtx
	judgeCtx := func() *JudgeCtx {
		if jctx == nil {
			jctx = BuildJudgeCtx(tf, state)
		}
		return jctx
	}

	bringSeen := map[string]*Bring{}
	addBring := func(b Bring, from string) {
		if b.Name == "" {
			return
		}
		key := b.Kind + "|" + b.Name
		row := bringSeen[key]
		if row == nil {
			row = &Bring{Kind: b.Kind, Name: b.Name}
			bringSeen[key] = row
		}
		if b.Icon != "" && row.Icon == "" {
			row.Icon = b.Icon
		}
		if b.Count > row.Count {
			row.Count = b.Count
		}
		if b.Note != "" && row.Note == "" {
			row.Note = b.Note
		}
		if from != "" {
			dup := false
			for _, f := range row.From {
				if f == from {
					dup = true
					break
				}
			}
			if !dup {
				row.From = append(row.From, from)
			}
		}
	}

	needSeen := map[string]*Need{}
	turnSeen := map[string]*Need{}
	// addNeed 合并同一件东西：数量取最大、任务名去重。
	addNeed := func(bucket map[string]*Need, row Need, taskName string) {
		if row.Name == "" {
			return
		}
		key := row.ID
		if key == "" {
			key = catalog.NormName(row.Name)
		}
		if cur, ok := bucket[key]; ok {
			if row.Need > cur.Need {
				cur.Need = row.Need
			}
			if cur.Icon == "" {
				cur.Icon = row.Icon
			}
			dup := false
			for _, t := range cur.Tasks {
				if t == taskName {
					dup = true
					break
				}
			}
			if !dup {
				cur.Tasks = append(cur.Tasks, taskName)
			}
			return
		}
		cp := row
		if taskName != "" {
			cp.Tasks = []string{taskName}
		}
		bucket[key] = &cp
	}

	if tf != nil {
		for _, task := range tf.Tasks {
			if done[task.ID] {
				continue
			}
			onMap := false
			for _, m := range task.Maps {
				if m == mapID {
					onMap = true
					break
				}
			}
			if !onMap {
				for _, o := range task.Objectives {
					for _, z := range o.Zones {
						if z.Map == mapID {
							onMap = true
							break
						}
					}
					if onMap {
						break
					}
				}
			}
			if !onMap {
				continue
			}
			isActive := selected[task.ID]
			if !isActive {
				continue
			}
			// 逐条目标按语义分流：带进去 / 战局里找 / 回城交
			carried := map[string]bool{}
			for _, o := range task.Objectives {
				for _, k := range keysIn(o.Desc, mapKeys) {
					addBring(Bring{Kind: "key", Name: k}, task.Name)
					carried[catalog.NormName(k)] = true
				}
				role := roleOf(o.Type, o.Desc)
				// 需要标记器的目标：本身不产物品，但没带 MS2000 就白跑
				//（全库 67 条 mark + 2 条 plantItem 都是这种写法）
				if needsMarker(o.Desc) {
					icon, mid := "", ""
					if mi := itemByName("MS2000指示器"); mi != nil {
						icon, mid = mi.Icon, mi.ID
					}
					addBring(Bring{Kind: "marker", Name: "MS2000指示器", Icon: icon, Count: 1, Note: o.Desc}, task.Name)
					// 「大都会之谜」那种「把标记器带进战局」是 findItem，别让它同时挂在「要找」里
					carried[catalog.NormName("MS2000指示器")] = true
					if mid != "" {
						carried["id:"+mid] = true
					}
				}
				if role == roleSkip {
					continue
				}
				name, icon, hitItem := carryItem(o.Desc, o.Type)
				if name == "" {
					continue
				}
				itemID := ""
				// 命中的那件物品随 carryItem 一起带回来，不再对同一条 o.Desc
				// 重调一次 itemInDesc（那是第二次全库扫描）。
				if hitItem != nil {
					itemID = hitItem.ID
					if icon == "" {
						icon = hitItem.Icon
					}
				}
				row := Need{ID: itemID, Name: name, Icon: icon, Need: countIn(o.Desc), Where: o.Desc}
				switch role {
				case roleCarry:
					row.FIR = false
					addBring(Bring{Kind: "carry", Name: name, Icon: icon, Count: row.Need, Note: o.Desc}, task.Name)
					carried[catalog.NormName(name)] = true
					if itemID != "" {
						carried["id:"+itemID] = true
					}
				case roleFind:
					row.FIR = true
					addNeed(needSeen, row, task.Name)
					// give* 的「在战局中找到 X」= 找到且要上交：拿到手先记着，回城还得交一次
					if strings.HasPrefix(o.Type, "give") {
						addNeed(turnSeen, row, task.Name)
					}
				case roleTurnIn:
					addNeed(turnSeen, row, task.Name)
				}
			}
			// 找什么：任务物品清单
			set := quest.TaskNeedsOf(task.ID, task.Name)
			pt := Task{ID: task.ID, Name: task.Name, Trader: task.Trader, Level: task.Level, Status: "active"}
			if g, ok := guides[task.ID]; ok {
				pt.Intro = g.Intro
				for _, goal := range g.Goals {
					pt.Goals = append(pt.Goals, Goal{Text: goal.Text, Tip: goal.Tip, Imgs: guideImgs(goal.Imgs)})
				}
			}
			// wiki 有 252 个任务没写目标（只给了一段简介），详情页就会空着「目标」一整块。
			// 这时退回我们自己 objectives 的 desc —— 没有技巧提示，但「这任务到底要干什么」是准的。
			if len(pt.Goals) == 0 {
				seenGoal := map[string]bool{}
				for _, o := range task.Objectives {
					d := strings.TrimSpace(o.Desc)
					if d == "" || seenGoal[d] {
						continue
					}
					seenGoal[d] = true
					pt.Goals = append(pt.Goals, Goal{Text: d})
				}
			}
			// 整任务的描述拼在一起：TaskNeedsOf 会把「用突击步枪消灭」展开成几十把枪，
			// 只有描述里真的点到名字的项才可能是你要捡的东西。
			//
			// 分隔符必须是 "\x00" 而不是空串：首尾直接相接会让上一条目标的结尾和下一条的开头
			// 拼出一个库里根本不存在的「假物品名」（「…取得U盘」+「交易员…」→ 命中「U盘交易员」）。
			// 归一化后的物品名不可能含 NUL，所以跨目标匹配到这里就被截断了。
			objParts := make([]string, 0, len(task.Objectives))
			for _, o := range task.Objectives {
				if d := catalog.NormName(o.Desc); d != "" {
					objParts = append(objParts, d)
				}
			}
			descAll := strings.Join(objParts, "\x00")
			for _, it := range set.Items {
				if it.Opt && it.Count == 0 {
					continue
				}
				// 已经在「带进去」里的东西不能同时出现在「要找」里
				// （信号干扰器就是这么两边都挂的：TaskNeedsOf 只认物品→任务，不看目标是放置还是寻找）
				if carried[catalog.NormName(it.Name)] || (it.ID != "" && carried["id:"+it.ID]) {
					continue
				}
				nn := catalog.NormName(it.Name)
				if quest.RuneLen(nn) >= 3 && !strings.Contains(descAll, nn) {
					continue
				}
				row := Need{ID: it.ID, Name: it.Name, Need: it.Count, FIR: it.FIR, Where: it.Where}
				if it.HideoutQty > 0 {
					row.Verdict = VerdictKeep
				}
				pt.Needs = append(pt.Needs, row)
				addNeed(needSeen, row, task.Name)
			}
			// 点位 + 攻略图（task-points.json 里 g 是 guide-images 下的文件名）
			// tpAll 在任务循环外取一次：LoadTaskPoints 每调一次都要重新取数据。
			for _, p := range tpAll.PointsOf(task.ID, mapID) {
				pp := Point{Floor: p.Floor, Desc: p.Desc, Step: p.Step}
				if p.Guide != "" {
					// 相对路径：桌面是 /phone/ → /guide-images/；手机走带令牌的网关 /<token>/phone/ → /<token>/guide-images/。
					// 写死 /guide-images/ 的话手机上会绕过令牌前缀，图片全 404（拿到页的图标就是这样挂的）。
					pp.Img = "../guide-images/" + p.Guide
				}
				if pp.Desc == "" && pp.Img == "" {
					continue
				}
				pt.Points = append(pt.Points, pp)
				if len(pt.Points) >= 12 {
					break
				}
			}
			board.Tasks = append(board.Tasks, pt)
		}
	}
	sort.SliceStable(board.Tasks, func(i, j int) bool {
		if board.Tasks[i].Trader != board.Tasks[j].Trader {
			return board.Tasks[i].Trader < board.Tasks[j].Trader
		}
		return board.Tasks[i].Name < board.Tasks[j].Name
	})

	for _, row := range bringSeen {
		board.Bring = append(board.Bring, *row)
	}
	sort.SliceStable(board.Bring, func(i, j int) bool {
		if board.Bring[i].Kind != board.Bring[j].Kind {
			return board.Bring[i].Kind < board.Bring[j].Kind
		}
		return board.Bring[i].Name < board.Bring[j].Name
	})

	for _, row := range needSeen {
		board.Needs = append(board.Needs, *row)
	}
	sort.SliceStable(board.Needs, func(i, j int) bool {
		if board.Needs[i].FIR != board.Needs[j].FIR {
			return board.Needs[i].FIR
		}
		return board.Needs[i].Name < board.Needs[j].Name
	})

	for _, row := range turnSeen {
		board.TurnIn = append(board.TurnIn, *row)
	}
	sort.SliceStable(board.TurnIn, func(i, j int) bool { return board.TurnIn[i].Name < board.TurnIn[j].Name })

	// 已带打勾
	loot := LoadLoot()
	packedAll := map[string]bool{}
	for _, list := range loot.Packed {
		for _, n := range list {
			packedAll[n] = true
		}
	}
	for i := range board.Bring {
		board.Bring[i].Done = packedAll[board.Bring[i].Name]
	}
	board.Baseline = loot.Baseline

	// 该捡什么：任务要的排最前，后面接藏身处缺的、本图钥匙、值钱的
	for _, row := range board.Needs {
		why := ""
		if len(row.Tasks) > 0 {
			why = strings.Join(row.Tasks, "、")
			if len(row.Tasks) > 2 {
				why = strings.Join(row.Tasks[:2], "、") + " 等"
			}
		}
		board.Pick = append(board.Pick, Pick{
			ID: row.ID, Name: row.Name, Icon: row.Icon, Group: "task",
			Why: why, Count: row.Need,
		})
	}
	board.Pick = append(board.Pick, BuildPicks(mapID, needSeen)...)

	// 刚拿到的（判决现算，跟着任务进度刷新）
	recent := loot.Items
	if len(recent) > 40 {
		recent = recent[len(recent)-40:]
	}
	for i := len(recent) - 1; i >= 0; i-- {
		it := recent[i]
		row := JudgeWithCtx(judgeCtx(), it.ID, it.Name)
		row.Count = it.Count
		row.At = it.At
		row.Text = it.Text
		board.Loot = append(board.Loot, row)
	}
	board.ScannedAt = LastSnap().At
	return board
}
