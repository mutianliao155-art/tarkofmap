package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 验证「标记类目标要带 MS2000」「give* 的找到要同时进回城交」两条新规则。
func TestPhoneMarkerAndTurnIn(t *testing.T) {
	raw := loadTasks(".")
	var tf tasksFile
	if err := json.Unmarshal(raw, &tf); err != nil {
		t.Fatalf("tasks.json: %v", err)
	}
	markTotal, markHit := 0, 0
	for _, task := range tf.Tasks {
		for _, o := range task.Objectives {
			if o.Type != "mark" {
				continue
			}
			markTotal++
			if phoneNeedsMarker(o.Desc) {
				markHit++
			}
		}
	}
	t.Logf("mark 目标 %d 条，判定要带标记器 %d 条", markTotal, markHit)

	mi := phoneItemByName("MS2000指示器")
	if mi == nil {
		t.Fatalf("物品库里没有 MS2000指示器")
	}
	t.Logf("MS2000指示器 id=%s icon=%s slot=%d", mi.ID, mi.Icon, mi.Slot)

	// 「放置信号干扰器」仍然要抽到干扰器
	if name, _ := phoneCarryName("在海岸线第一个信号源放置信号干扰器", "mark"); !strings.Contains(name, "干扰器") {
		t.Errorf("放置目标没抽到干扰器，得到 %q", name)
	}
	// 「使用 MS2000 标记」不能被当成要带的物品
	if role := phoneRoleOf("mark", "使用MS2000指示器标记载具"); role != phoneRoleSkip {
		t.Errorf("标记目标应为 skip，得到 %q", role)
	}
	// give* 带「战局中找到」应判 find（进而双列）
	if role := phoneRoleOf("giveItem", "上交在战局中找到物品：Salewa 急救包 3 个"); role != phoneRoleFind {
		t.Errorf("give+找到 应为 find，得到 %q", role)
	}

	// 真机 board：用现有选中任务跑一遍，至少不报错、必带里有 MS2000 就说明规则生效
	b := buildPhoneBoard(&appEnv{folder: ".", logs: "."}, "lighthouse")
	t.Logf("lighthouse board: tasks=%d bring=%d needs=%d turnin=%d", len(b.Tasks), len(b.Bring), len(b.Needs), len(b.TurnIn))
	for _, br := range b.Bring {
		t.Logf("  bring %s %s x%d", br.Kind, br.Name, br.Count)
	}
	if _, err := os.Stat(filepath.Join(".", "phone-loot.json")); err == nil {
		t.Logf("phone-loot.json 存在（说明本机有运行态存档）")
	}
}
