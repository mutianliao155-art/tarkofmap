package mapstate

// 截图异常细分诊断（清单 08）。
//
// /position 旧实现只看 LatestWithTime 的 err 是否为 nil，区分不出「目录没配/读不了」
// 「目录可读但没有 PNG」「有 PNG 但文件名没坐标」「文件名像坐标但数值/四元数非法」
// 「有有效坐标但全是上一局拍的（太早）」「坐标投到当前地图越界（地图不匹配）」。
// 这里基于共享索引（DefaultShotIndex）做一次轻量检查，把具体原因、中文说明与
// 处理建议结构化返回，接口与前端据此展示对应提示。
//
// 正常定位时 Code / Message / Hint 全为空串，调用方直接判 Code == "" 即可。

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// 截图异常分类码（ShotDiagnostic.Code 的取值）。
const (
	ShotIssueDirUnreadable = "dir_unreadable"
	ShotIssueNoScreenshots = "no_screenshots"
	ShotIssueTooEarly      = "too_early"
	ShotIssueNoCoords      = "no_coords"
	ShotIssueInvalidCoords = "invalid_coords"
	ShotIssueMapMismatch   = "map_mismatch"
)

// ShotDiagnostic 是一次截图目录诊断的结果。
//
// Code / Message / Hint 在正常定位时全为空串；否则 Code 是上面六种分类之一，
// Message 是中文说明，Hint 是给用户看的处理建议。
type ShotDiagnostic struct {
	Code    string
	Message string
	Hint    string
}

// OK 报告这次诊断是否没有发现问题。
func (d ShotDiagnostic) OK() bool { return d.Code == "" }

// shotPrefixPattern 匹配「以坐标截图前缀开头」的文件名：`YYYY-MM-DD[HH-MM]_...`。
// 用它把「文件名像坐标截图但数值/四元数非法」与「根本没有坐标格式」区分开。
var shotPrefixPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\[\d{2}-\d{2}\]_`)

// InspectShotStatus 检查截图目录，精准区分六种异常场景。
//
// since 为零值表示「不限时段」（全部 PNG 都视为本局时段内）。
func InspectShotStatus(folder string, m Map, since time.Time) ShotDiagnostic {
	return inspectShotStatusWith(DefaultShotIndex, folder, m, since)
}

// inspectShotStatusWith 是 InspectShotStatus 的实现体：索引可注入，单测能用私有索引。
func inspectShotStatusWith(idx *ShotIndex, folder string, m Map, since time.Time) ShotDiagnostic {
	if strings.TrimSpace(folder) == "" {
		return ShotDiagnostic{
			Code:    ShotIssueDirUnreadable,
			Message: "没有配置截图目录。",
			Hint:    "在程序目录的 screenshots-folder.txt 里写一行截图目录路径后重启，或用命令行参数传入。",
		}
	}
	files, err := idx.listShots(folder)
	if err != nil {
		st, statErr := os.Stat(folder)
		reason := "截图目录不存在或没有读取权限。"
		if statErr == nil && !st.IsDir() {
			reason = "截图路径不是目录。"
		}
		return ShotDiagnostic{
			Code:    ShotIssueDirUnreadable,
			Message: reason,
			Hint:    "检查 screenshots-folder.txt 指向的目录是否存在、是否有读取权限，确认游戏里截图保存位置与它一致。",
		}
	}
	if len(files) == 0 {
		return ShotDiagnostic{
			Code:    ShotIssueNoScreenshots,
			Message: "截图目录可读，但里面没有任何 .png 截图。",
			Hint:    "进战局后按一下游戏的截图键（默认 PrintScreen）生成一张，再回来看定位。",
		}
	}

	// 按 mtime 降序检查：最新的一张有效坐标截图决定判层/越界结论。
	ordered := append([]ShotFile(nil), files...)
	sortShotFilesByModDesc(ordered)

	var (
		sawEarlyCoord  bool      // 有可解析的坐标截图，但都早于 since
		sawPrefixBadIn bool      // 本局时段内有坐标前缀但解析失败
		sawOtherPNGIn  bool      // 本局时段内有 .png 但都不含合法坐标
		sawPrefixBad   bool      // 任意时段有坐标前缀但解析失败
		sawOtherPNG    bool      // 任意时段有 .png 但都不含合法坐标
		latestPos      *Position // 本局时段内最新的一张有效坐标截图
	)
	for _, f := range ordered {
		inWindow := since.IsZero() || !f.Mod.Before(since)
		pos := ParsePosition(f.Name, m)
		if pos == nil {
			hasPrefix := shotPrefixPattern.MatchString(f.Name)
			if hasPrefix {
				sawPrefixBad = true
			} else {
				sawOtherPNG = true
			}
			if !inWindow {
				continue
			}
			if hasPrefix {
				sawPrefixBadIn = true
			} else {
				sawOtherPNGIn = true
			}
			continue
		}
		if !inWindow {
			sawEarlyCoord = true
			continue
		}
		if latestPos == nil {
			latestPos = pos
		}
	}
	if latestPos != nil {
		if latestPos.U < 0 || latestPos.U > 1 || latestPos.V < 0 || latestPos.V > 1 {
			title := m.Title
			if title == "" {
				title = m.Image
			}
			if title == "" {
				title = "当前地图"
			}
			return ShotDiagnostic{
				Code:    ShotIssueMapMismatch,
				Message: fmt.Sprintf("最新有效坐标截图投影到「%s」后落在底图之外（U=%.2f, V=%.2f）。", title, latestPos.U, latestPos.V),
				Hint:    "这张截图可能不是当前地图拍的：确认战局识别/手动选图是否选对，或进局后按截图键重拍一张。",
			}
		}
		return ShotDiagnostic{}
	}
	if sawPrefixBadIn {
		return ShotDiagnostic{
			Code:    ShotIssueInvalidCoords,
			Message: "本局有坐标格式的截图，但坐标数值或朝向四元数无法解析（如四元数范数为 0）。",
			Hint:    "检查是否手改过截图文件名或坐标附近有异常数值；进游戏重新截一张覆盖它。",
		}
	}
	if sawOtherPNGIn {
		return ShotDiagnostic{
			Code:    ShotIssueNoCoords,
			Message: "本局时段内的 .png 文件名不含坐标（例如在菜单/藏身处截的图或手改过名字）。",
			Hint:    "进战局后按游戏截图键截图，坐标由游戏自动写进文件名。",
		}
	}
	if sawEarlyCoord {
		return ShotDiagnostic{
			Code:    ShotIssueTooEarly,
			Message: "有有效坐标截图，但全部早于本局开始时间（还没在本局按过截图键）。",
			Hint:    "进战局后按一下游戏截图键（默认 PrintScreen），或打开「自动截图定位」。",
		}
	}
	if sawPrefixBad {
		return ShotDiagnostic{
			Code:    ShotIssueInvalidCoords,
			Message: "目录里有坐标格式的截图，但坐标数值或朝向四元数无法解析（如四元数范数为 0）。",
			Hint:    "检查是否手改过截图文件名或坐标附近有异常数值；进游戏重新截一张覆盖它。",
		}
	}
	if sawOtherPNG {
		return ShotDiagnostic{
			Code:    ShotIssueNoCoords,
			Message: "截图目录里的 .png 文件名均不含坐标（例如在菜单/藏身处截的图或手改过名字）。",
			Hint:    "进战局后按游戏截图键截图，坐标由游戏自动写进文件名。",
		}
	}
	// 兜底：目录里有 PNG，但既没有本局时段内的文件、也没有更早的有效坐标截图。
	return ShotDiagnostic{
		Code:    ShotIssueTooEarly,
		Message: "截图目录里的图片都不属于本局。",
		Hint:    "进战局后按一下游戏截图键（默认 PrintScreen），或打开「自动截图定位」。",
	}
}

// sortShotFilesByModDesc 按 mtime 降序排（同一时刻按文件名降序），让最新的一张先被检查。
func sortShotFilesByModDesc(files []ShotFile) {
	for i := 1; i < len(files); i++ {
		cur := files[i]
		j := i - 1
		for ; j >= 0; j-- {
			if files[j].Mod.After(cur.Mod) || (files[j].Mod.Equal(cur.Mod) && files[j].Name > cur.Name) {
				break
			}
			files[j+1] = files[j]
		}
		files[j+1] = cur
	}
}
