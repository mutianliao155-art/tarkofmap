package main

// arch_import_test.go —— internal/ 的 L0–L4 分层依赖机械门禁。
//
// 为什么要有这个文件：v1.3.13 把根包拆成 13 个 internal/ 子包之后，「谁许 import 谁」一直只靠
// 人工 review 约束（docs/HANDOFF-项目总览.md §三 的欠账）。这里用 go/parser 直接把 internal/ 下
// 全部 .go 文件的 import 抽出来，机械地挡三件事：
//
//	红线 1：internal/ 里任何 .go（含 *_test.go）都不许 import 根包 "tarkovmap"；
//	红线 2：每个子包只许 import 标准库 + 分层白名单（archHierarchy）里的 internal 子包，
//	        新出现的子包必须先登记，否则直接红；
//	红线 3：internal/* 的依赖图必须是有向无环图。
//
// 三条都按文件系统扫描，不走 `go list` —— 后者只看当前构建标签，带 `//go:build windows` /
// `!windows` 的那批文件会被漏掉一半。

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	// archModulePath 是 go.mod 里的模块名，也就是「根包」的 import 路径。
	archModulePath = "tarkovmap"
	// archInternalPrefix 是模块内子包的 import 前缀。
	archInternalPrefix = archModulePath + "/internal/"
)

// 门禁规则名。测试按它断言拦下的是哪一条，别改名。
const (
	archRuleRootPackage  = "反向依赖根包"
	archRuleUnregistered = "未登记子包"
	archRuleLayer        = "分层白名单"
	archRuleCycle        = "循环依赖"
)

// archRule 是一个 internal 子包的登记项：层级 + 允许 import 的 internal 子包白名单。
//
// 标准库与第三方包永远放行，不登记；根包 "tarkovmap" 不登记（见 archRuleRootPackage）。
type archRule struct {
	// Layer 是 0~4 的层级：L0 基础设施 / L1 数据层 / L2 领域层 / L3 平台层 / L4 装配层。
	Layer int
	// Allow 是白名单，元素是 internal 子包名（不带 "tarkovmap/internal/" 前缀）。
	Allow []string
}

// archHierarchy 是当前有效的 L0–L4 分层表，与 AGENTS.md §分层架构与依赖铁律 一一对应。
//
// 新增 internal 子包必须同时补这里和 AGENTS.md，否则 TestArchImportHierarchy 会报「未登记子包」。
var archHierarchy = map[string]archRule{
	// L0 基础设施：只许标准库（ocr 例外，允许同层基础包 fsutil）。
	"assets":   {Layer: 0},
	"fsutil":   {Layer: 0},
	"security": {Layer: 0},
	"ocr":      {Layer: 0, Allow: []string{"fsutil"}},

	// L1 数据层：只许 L0。
	// catalog 额外要 ocr：catalog 的匹配引擎（match.go 的 LabelSegments / MatchSplitLabel）直接拿
	// ocr.Row / ocr.Word 当行与词的入参类型。ocr 是 L0，所以这条边不破分层，属于「只许 L0」的一部分。
	"catalog":  {Layer: 1, Allow: []string{"assets", "fsutil", "ocr"}},
	"mapstate": {Layer: 1, Allow: []string{"fsutil"}},

	// L2 领域层：只许 L0–L1（quest 另有唯一一条合法同层 DAG 边 quest -> automation）。
	"automation": {Layer: 2, Allow: []string{"fsutil", "mapstate"}},
	"updater":    {Layer: 2, Allow: []string{"fsutil", "mapstate"}},
	"gym":        {Layer: 2},
	"peek":       {Layer: 2, Allow: []string{"fsutil", "ocr", "catalog"}},
	"quest":      {Layer: 2, Allow: []string{"assets", "fsutil", "ocr", "mapstate", "automation"}},

	// L3 平台层：只许 L0–L2。
	"phone": {Layer: 3, Allow: []string{
		"assets", "fsutil", "ocr", "security", "catalog", "mapstate",
		"automation", "updater", "gym", "peek", "quest",
	}},
	"winos": {Layer: 3, Allow: []string{
		"assets", "fsutil", "ocr", "security", "catalog", "mapstate",
		"automation", "updater", "gym", "peek", "quest",
	}},

	// L4 装配层：允许 L0–L3 任意子包，但禁止 import 根包（红线 1 兜住）。
	"server": {Layer: 4, Allow: []string{
		"assets", "fsutil", "ocr", "security", "catalog", "mapstate",
		"automation", "updater", "gym", "peek", "quest", "phone", "winos",
	}},
}

// archSourceFile 是一个被检查的源文件：相对仓库根的路径（斜杠分隔）与它的 import 路径清单。
type archSourceFile struct {
	Path    string
	Imports []string
	// BuildTagged 标记这份文件带 //go:build 或 // +build 约束。只用于证明扫描没按构建标签过滤。
	BuildTagged bool
}

// archProblem 是一条被门禁拦下的违规。
type archProblem struct {
	Rule   string // archRule* 之一
	File   string // 违规所在文件；依赖图层面的问题（环）为空
	Detail string // 人读的说明，必须点出包名/文件，方便直接定位
}

func (p archProblem) String() string {
	if p.File == "" {
		return fmt.Sprintf("[%s] %s", p.Rule, p.Detail)
	}
	return fmt.Sprintf("[%s] %s：%s", p.Rule, p.File, p.Detail)
}

// archProblemsText 把违规拼成多行文本，直接塞进 t.Fatalf / t.Errorf。
func archProblemsText(problems []archProblem) string {
	if len(problems) == 0 {
		return "（无违规）"
	}
	var b strings.Builder
	for _, p := range problems {
		b.WriteString("  - ")
		b.WriteString(p.String())
		b.WriteByte('\n')
	}
	return b.String()
}

// archPackageOf 把 "internal/<pkg>/<file>.go" 解析成子包名。
//
// internal/ 是平铺结构（一层子包目录），所以只认恰好三段；直接放在 internal/ 根下或更深的嵌套
// 都返回 ok=false —— 那说明结构跑偏了，门禁要把它报出来而不是猜一个包名。
func archPackageOf(relPath string) (string, bool) {
	parts := strings.Split(filepath.ToSlash(relPath), "/")
	if len(parts) != 3 || parts[0] != "internal" || parts[2] == "" {
		return "", false
	}
	return parts[1], true
}

// archInternalPackage 从 import 路径里取出 internal 子包名；不是 internal 子包就返回 ok=false。
func archInternalPackage(importPath string) (string, bool) {
	if !strings.HasPrefix(importPath, archInternalPrefix) {
		return "", false
	}
	rest := strings.TrimPrefix(importPath, archInternalPrefix)
	if rest == "" {
		return "", false
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	return rest, true
}

// archAllowed 判断 dep 是否在 rule 的白名单里。
func archAllowed(rule archRule, dep string) bool {
	for _, name := range rule.Allow {
		if name == dep {
			return true
		}
	}
	return false
}

// archDepLabel 把被依赖包渲染成「名字（层级）」，未登记的包标出来。
func archDepLabel(dep string, hierarchy map[string]archRule) string {
	if rule, ok := hierarchy[dep]; ok {
		return fmt.Sprintf("%s（L%d）", dep, rule.Layer)
	}
	return fmt.Sprintf("%s（未登记）", dep)
}

// archEdges 汇总 internal 子包之间的依赖边：包名 -> 去重排序后的被依赖包名。
func archEdges(files []archSourceFile) map[string][]string {
	seen := make(map[string]map[string]bool)
	for _, f := range files {
		pkg, ok := archPackageOf(f.Path)
		if !ok {
			continue
		}
		for _, imp := range f.Imports {
			dep, isInternal := archInternalPackage(imp)
			if !isInternal {
				continue
			}
			if seen[pkg] == nil {
				seen[pkg] = make(map[string]bool)
			}
			seen[pkg][dep] = true
		}
	}
	edges := make(map[string][]string, len(seen))
	for pkg, deps := range seen {
		list := make([]string, 0, len(deps))
		for dep := range deps {
			list = append(list, dep)
		}
		sort.Strings(list)
		edges[pkg] = list
	}
	return edges
}

// archHasEdge 判断依赖图里有没有 from -> to 这条边。
func archHasEdge(edges map[string][]string, from, to string) bool {
	for _, dep := range edges[from] {
		if dep == to {
			return true
		}
	}
	return false
}

// archFindCycles 用 DFS 三色标记检出全部环，每个环返回一条从环入口到闭合点的包名路径。
//
// 同一个环可能从不同入口被再次发现，用「排序后的节点集合」做去重键。
func archFindCycles(edges map[string][]string) [][]string {
	const (
		white = 0 // 没访问过
		gray  = 1 // 在当前的 DFS 栈上
		black = 2 // 已确认无环
	)

	// 节点顺序固定，保证同一张图每次报同一个环、同样的路径。
	nodeSet := make(map[string]bool)
	for from, deps := range edges {
		nodeSet[from] = true
		for _, dep := range deps {
			nodeSet[dep] = true
		}
	}
	nodes := make([]string, 0, len(nodeSet))
	for name := range nodeSet {
		nodes = append(nodes, name)
	}
	sort.Strings(nodes)

	color := make(map[string]int, len(nodes))
	var stack []string
	seenCycle := make(map[string]bool)
	var cycles [][]string
	var dfs func(string)
	dfs = func(node string) {
		color[node] = gray
		stack = append(stack, node)
		for _, dep := range edges[node] {
			switch color[dep] {
			case gray:
				// 回边：从 dep 在栈上的位置切到栈顶，就是一个完整环。
				start := 0
				for i, name := range stack {
					if name == dep {
						start = i
						break
					}
				}
				cycle := append([]string(nil), stack[start:]...)
				key := archCycleKey(cycle)
				if !seenCycle[key] {
					seenCycle[key] = true
					cycles = append(cycles, cycle)
				}
			case white:
				dfs(dep)
			}
		}
		stack = stack[:len(stack)-1]
		color[node] = black
	}
	for _, node := range nodes {
		if color[node] == white {
			dfs(node)
		}
	}
	return cycles
}

// archCycleKey 给一个环算与入口无关的去重键（排序后拼接）。
func archCycleKey(cycle []string) string {
	keys := append([]string(nil), cycle...)
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// archCheck 对给定源文件集合执行三道门禁，返回全部违规（空切片表示全部通过）。
//
// files 由调用方提供，所以正控（真实仓库扫描）与负控（构造违规依赖图）走的是同一份校验逻辑。
func archCheck(files []archSourceFile, hierarchy map[string]archRule) []archProblem {
	var problems []archProblem

	for _, f := range files {
		pkg, pathOK := archPackageOf(f.Path)
		if !pathOK {
			problems = append(problems, archProblem{
				Rule:   archRuleUnregistered,
				File:   f.Path,
				Detail: "不在 internal/<子包>/<文件>.go 这一层，归属不了任何分层",
			})
		}
		rule, registered := hierarchy[pkg]
		if pathOK && !registered {
			problems = append(problems, archProblem{
				Rule:   archRuleUnregistered,
				File:   f.Path,
				Detail: fmt.Sprintf("子包 %q 没在分层表里登记：新增子包必须同时补 archHierarchy 与 AGENTS.md §分层架构与依赖铁律", pkg),
			})
		}

		for _, importPath := range f.Imports {
			// 红线 1：不管路径长什么样，import 根包就是违规。
			if importPath == archModulePath {
				problems = append(problems, archProblem{
					Rule: archRuleRootPackage,
					File: f.Path,
					Detail: fmt.Sprintf("子包 %q 反向 import 了根包 %q：根包只许 main.go 装配，internal 里一律不许引用",
						pkg, archModulePath),
				})
				continue
			}

			dep, isInternal := archInternalPackage(importPath)
			if !isInternal {
				continue // 标准库 / 第三方包永远放行
			}
			if !pathOK || !registered {
				continue // 上面已经报过「未登记」，不重复刷屏
			}
			if archAllowed(rule, dep) {
				continue
			}
			// 红线 2：白名单外的 internal 依赖一律拦下。
			problems = append(problems, archProblem{
				Rule: archRuleLayer,
				File: f.Path,
				Detail: fmt.Sprintf("%s（L%d）不许 import %s（%s%s）",
					pkg, rule.Layer, archDepLabel(dep, hierarchy),
					archAllowList(rule.Allow), archLayerHint(pkg, dep, hierarchy)),
			})
		}
	}

	// 红线 3：无环。
	for _, cycle := range archFindCycles(archEdges(files)) {
		closed := append(append([]string(nil), cycle...), cycle[0])
		problems = append(problems, archProblem{
			Rule:   archRuleCycle,
			Detail: "循环依赖：" + strings.Join(closed, " -> "),
		})
	}

	sort.SliceStable(problems, func(i, j int) bool {
		if problems[i].File != problems[j].File {
			return problems[i].File < problems[j].File
		}
		if problems[i].Rule != problems[j].Rule {
			return problems[i].Rule < problems[j].Rule
		}
		return problems[i].Detail < problems[j].Detail
	})
	return problems
}

// archAllowList 渲染白名单，用在违规说明里。
func archAllowList(allow []string) string {
	if len(allow) == 0 {
		return "白名单为空，只许 Go 标准库"
	}
	names := append([]string(nil), allow...)
	sort.Strings(names)
	return "白名单只有 " + strings.Join(names, ", ")
}

// archLayerHint 在依赖指向更高层时补一句「反向依赖」，方便 review 时一眼看出方向错了。
func archLayerHint(pkg, dep string, hierarchy map[string]archRule) string {
	from, okFrom := hierarchy[pkg]
	to, okTo := hierarchy[dep]
	if okFrom && okTo && to.Layer > from.Layer {
		return fmt.Sprintf("；这是低层反向依赖高层（L%d -> L%d），铁律只许高层 import 低层", from.Layer, to.Layer)
	}
	if okFrom && okTo && to.Layer == from.Layer {
		return fmt.Sprintf("；同层只许已登记的 DAG 边（L%d -> L%d）", from.Layer, to.Layer)
	}
	return fmt.Sprintf("；目标层 L%d 比来源层 L%d 高", to.Layer, from.Layer)
}

// archValidateHierarchy 自查分层表本身：白名单里不许出现没登记的包，也不许指向更高的层。
//
// 同层边是允许的（quest -> automation 就是唯一一条合法同层 DAG 边），靠红线 3 防成环。
func archValidateHierarchy(hierarchy map[string]archRule) []string {
	var errs []string
	names := make([]string, 0, len(hierarchy))
	for name := range hierarchy {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		rule := hierarchy[name]
		if rule.Layer < 0 || rule.Layer > 4 {
			errs = append(errs, fmt.Sprintf("%s 的层级 %d 不在 L0~L4 范围内", name, rule.Layer))
		}
		for _, dep := range rule.Allow {
			depRule, ok := hierarchy[dep]
			if !ok {
				errs = append(errs, fmt.Sprintf("%s 的白名单里出现未登记的子包 %s", name, dep))
				continue
			}
			if depRule.Layer > rule.Layer {
				errs = append(errs, fmt.Sprintf("%s（L%d）的白名单里有更高层的 %s（L%d），依赖方向反了",
					name, rule.Layer, dep, depRule.Layer))
			}
		}
	}
	return errs
}

// archScanInternal 按文件系统递归扫描 internal/ 下的全部 .go 文件并抽 import。
//
// 刻意不用 `go list` / build tags 过滤：`*_test.go` 与 `//go:build windows` / `!windows`
// 的文件全都要在门禁视野里。testdata/ 与 `_`/`.` 开头的目录不是包，跳过。
func archScanInternal(root string) ([]archSourceFile, error) {
	base := filepath.Join(root, "internal")
	fset := token.NewFileSet()

	var files []archSourceFile
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == base {
				return nil
			}
			name := entry.Name()
			if name == "testdata" || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}

		parsed, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("解析 %s 失败：%w", path, err)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		src := archSourceFile{Path: filepath.ToSlash(rel), BuildTagged: archFileBuildTagged(path)}
		for _, spec := range parsed.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return fmt.Errorf("解析 %s 的 import %s 失败：%w", path, spec.Path.Value, err)
			}
			src.Imports = append(src.Imports, importPath)
		}
		files = append(files, src)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// archFileBuildTagged 判断文件在 package 子句之前是否带 //go:build 或 // +build 约束。
func archFileBuildTagged(path string) bool {
	head, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if i := bytes.Index(head, []byte("package ")); i > 0 {
		head = head[:i]
	}
	return bytes.Contains(head, []byte("//go:build")) || bytes.Contains(head, []byte("// +build"))
}

// TestArchImportHierarchy 是正控：真实仓库的 internal/ 必须全部符合 L0–L4 分层表且无环。
func TestArchImportHierarchy(t *testing.T) {
	files, err := archScanInternal(".")
	if err != nil {
		t.Fatalf("扫描 internal/ 源文件失败：%v", err)
	}
	// 扫描本身必须真的扫到东西：空列表会让后面所有断言假绿。
	if len(files) < 50 {
		t.Fatalf("只扫到 %d 个 internal/*.go，扫描路径或过滤条件有问题", len(files))
	}

	// 证明门禁确实覆盖了测试文件与带构建标签的文件（这两类最容易漏）。
	var testFiles, taggedFiles []string
	for _, f := range files {
		if strings.HasSuffix(f.Path, "_test.go") {
			testFiles = append(testFiles, f.Path)
		}
		if f.BuildTagged {
			taggedFiles = append(taggedFiles, f.Path)
		}
	}
	if len(testFiles) == 0 {
		t.Fatal("一个 *_test.go 都没扫到：门禁把测试文件过滤掉了")
	}
	if len(taggedFiles) == 0 {
		t.Fatal("一个带 //go:build 的文件都没扫到：门禁按当前构建标签过滤了")
	}
	t.Logf("扫描 %d 个 internal/*.go（其中 %d 个测试文件、%d 个带构建标签）",
		len(files), len(testFiles), len(taggedFiles))

	// 磁盘上的子包集合必须与分层表一一对应：多出来 = 没登记，少一个 = 规则表写了不存在的包。
	onDisk := make(map[string]bool)
	for _, f := range files {
		if pkg, ok := archPackageOf(f.Path); ok {
			onDisk[pkg] = true
		}
	}
	diskNames := make([]string, 0, len(onDisk))
	for name := range onDisk {
		diskNames = append(diskNames, name)
	}
	sort.Strings(diskNames)
	ruleNames := make([]string, 0, len(archHierarchy))
	for name := range archHierarchy {
		ruleNames = append(ruleNames, name)
	}
	sort.Strings(ruleNames)
	if strings.Join(diskNames, ",") != strings.Join(ruleNames, ",") {
		t.Fatalf("分层表与磁盘子包不一致：磁盘 [%s]，登记 [%s]（新增子包必须补 archHierarchy 与 AGENTS.md）",
			strings.Join(diskNames, ", "), strings.Join(ruleNames, ", "))
	}
	if len(diskNames) != 14 {
		t.Fatalf("internal/ 子包应为 14 个，实际 %d 个：%s", len(diskNames), strings.Join(diskNames, ", "))
	}

	if errs := archValidateHierarchy(archHierarchy); len(errs) > 0 {
		t.Fatalf("分层表自身不自洽：\n  - %s", strings.Join(errs, "\n  - "))
	}

	// 先确认解析到的依赖边是真的（否则「零违规」可能只是没解析到 import）。
	edges := archEdges(files)
	mustHave := [][2]string{
		{"automation", "mapstate"},
		{"catalog", "ocr"},
		{"quest", "automation"},
		{"phone", "quest"},
		{"server", "winos"},
		{"winos", "automation"},
	}
	for _, want := range mustHave {
		if !archHasEdge(edges, want[0], want[1]) {
			t.Errorf("依赖图里缺 %s -> %s：import 解析没生效？", want[0], want[1])
		}
	}
	total := 0
	for _, deps := range edges {
		total += len(deps)
	}
	if total < 20 {
		t.Fatalf("只解析出 %d 条 internal 依赖边，明显偏少", total)
	}
	t.Logf("解析出 %d 条 internal 依赖边，正向校验：", total)

	if problems := archCheck(files, archHierarchy); len(problems) > 0 {
		t.Fatalf("internal/ 有 %d 处违反 L0–L4 分层铁律：\n%s", len(problems), archProblemsText(problems))
	}
}

// TestArchImportRulesCatchViolations 是负控：构造 5 组违规依赖图，断言每一组都被准确拦下并报出包名。
//
// 只有能拦住「已知违规」，「真实仓库零违规」才说明合规，而不是说明校验器什么都看不见。
func TestArchImportRulesCatchViolations(t *testing.T) {
	// 第 5 组用一对临时登记的包，让白名单放行、单独验证无环门禁的独立判别力。
	cycleHierarchy := map[string]archRule{
		"a": {Layer: 1, Allow: []string{"b"}},
		"b": {Layer: 1, Allow: []string{"a"}},
	}

	cases := []struct {
		name        string
		files       []archSourceFile
		hierarchy   map[string]archRule
		wantRule    string
		mustMention []string
	}{
		{
			name: "server 反向 import 根包 tarkovmap",
			files: []archSourceFile{
				{Path: "internal/server/routes_probe.go", Imports: []string{archModulePath, "tarkovmap/internal/fsutil"}},
			},
			hierarchy:   archHierarchy,
			wantRule:    archRuleRootPackage,
			mustMention: []string{"server", archModulePath},
		},
		{
			name: "L0 assets 反向 import L1 mapstate",
			files: []archSourceFile{
				{Path: "internal/assets/store.go", Imports: []string{"tarkovmap/internal/mapstate"}},
			},
			hierarchy:   archHierarchy,
			wantRule:    archRuleLayer,
			mustMention: []string{"assets", "mapstate", "L0", "L1"},
		},
		{
			name: "L2 automation 越层 import 同层 quest",
			files: []archSourceFile{
				{Path: "internal/automation/cleaner.go", Imports: []string{"tarkovmap/internal/quest"}},
			},
			hierarchy:   archHierarchy,
			wantRule:    archRuleLayer,
			mustMention: []string{"automation", "quest"},
		},
		{
			name: "L1 mapstate 反向 import L4 server",
			files: []archSourceFile{
				{Path: "internal/mapstate/map.go", Imports: []string{"tarkovmap/internal/server"}},
			},
			hierarchy:   archHierarchy,
			wantRule:    archRuleLayer,
			mustMention: []string{"mapstate", "server", "L1", "L4"},
		},
		{
			name: "环依赖 a -> b -> a",
			files: []archSourceFile{
				{Path: "internal/a/a.go", Imports: []string{"tarkovmap/internal/b"}},
				{Path: "internal/b/b.go", Imports: []string{"tarkovmap/internal/a"}},
			},
			hierarchy:   cycleHierarchy,
			wantRule:    archRuleCycle,
			mustMention: []string{"a", "b"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			problems := archCheck(tc.files, tc.hierarchy)
			if len(problems) == 0 {
				t.Fatalf("违规依赖图没被拦下（校验器失灵）：%s", tc.name)
			}
			// 每一组只该触发一条规则：多条说明校验器误报，会淹没真正的问题。
			if len(problems) != 1 {
				t.Fatalf("期望恰好 1 条违规，实际 %d 条：\n%s", len(problems), archProblemsText(problems))
			}
			got := problems[0]
			if got.Rule != tc.wantRule {
				t.Fatalf("拦下的规则不对：期望 [%s]，实际 [%s]（%s）", tc.wantRule, got.Rule, got.Detail)
			}
			text := got.String()
			for _, want := range tc.mustMention {
				if !strings.Contains(text, want) {
					t.Errorf("违规信息没点出 %q，定位不到具体包：%s", want, text)
				}
			}
			t.Logf("已拦下：%s", text)
		})
	}

	// 正控（同一份校验逻辑）：合法 DAG 必须零违规，否则上面的「拦得住」没有意义。
	t.Run("合法 DAG 不误报", func(t *testing.T) {
		clean := []archSourceFile{
			{Path: "internal/assets/store.go", Imports: []string{"embed", "encoding/json"}},
			{Path: "internal/ocr/ocr.go", Imports: []string{"tarkovmap/internal/fsutil"}},
			{Path: "internal/catalog/items.go", Imports: []string{"tarkovmap/internal/assets", "tarkovmap/internal/fsutil", "tarkovmap/internal/ocr"}},
			{Path: "internal/mapstate/map.go", Imports: []string{"tarkovmap/internal/fsutil"}},
			{Path: "internal/quest/taskscan.go", Imports: []string{"tarkovmap/internal/automation", "tarkovmap/internal/ocr"}},
			{Path: "internal/phone/snap.go", Imports: []string{"tarkovmap/internal/catalog", "tarkovmap/internal/quest"}},
			{Path: "internal/server/routes_phone.go", Imports: []string{"tarkovmap/internal/phone", "tarkovmap/internal/quest"}},
		}
		if problems := archCheck(clean, archHierarchy); len(problems) > 0 {
			t.Fatalf("合法依赖被误报：\n%s", archProblemsText(problems))
		}
	})

	// 未登记子包必须单独报出来，否则「新增子包忘了登记」会静默滑过去。
	t.Run("未登记子包直接报错", func(t *testing.T) {
		files := []archSourceFile{
			{Path: "internal/brandnew/x.go", Imports: []string{"tarkovmap/internal/fsutil"}},
		}
		problems := archCheck(files, archHierarchy)
		if len(problems) != 1 {
			t.Fatalf("期望恰好 1 条未登记违规，实际 %d 条：\n%s", len(problems), archProblemsText(problems))
		}
		if problems[0].Rule != archRuleUnregistered || !strings.Contains(problems[0].String(), "brandnew") {
			t.Fatalf("未登记子包没被点名：%s", problems[0].String())
		}
	})
}
