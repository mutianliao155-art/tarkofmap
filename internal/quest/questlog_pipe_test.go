package quest

// 验证两处修复：① 日志时间戳的新格式（`2026-12-01 21:43:39.900|1.3.5.1.48982|Info|output|…`）
// 必须能取到时间；② questSyncApply 预热那次 tailQuestLog 读到的事件不能被丢掉。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pipeFormatLog = `2026-12-01 21:18:20.705|1.3.5.1.48982|Info|output|FrameTicks:160000 frameRate:60
UnityEngine.Debug:Log(Object)
2026-12-01 21:43:39.900|1.3.5.1.48982|Info|output|push-notifications|Got notification | ChatMessageReceived
{
  "type": "new_message",
  "message": {
    "type": 12,
    "dt": 1796132618,
    "text": "quest started",
    "templateId": "5a0449d586f77474e66227b7 successMessageText",
    "items": {
      "data": [
        {
          "_tpl": "5696686a4bdc2da3298b456a",
          "upd": { "StackObjectsCount": 580 }
        }
      ]
    }
  }
}
`

func TestParseQuestLinesPipeFormatTimestamp(t *testing.T) {
	events := parseQuestLines(nil, pipeFormatLog)
	if len(events) != 1 {
		t.Fatalf("应有 1 条事件，拿到 %d: %+v", len(events), events)
	}
	ev := events[0]
	if ev.ID != "5a0449d586f77474e66227b7" || ev.Kind != questDone {
		t.Fatalf("事件解析错: %+v", ev)
	}
	if ev.Time != "2026-12-01 21:43:39" {
		t.Fatalf("新格式时间戳没取到: %q", ev.Time)
	}
	if day := eventLogDay(ev); day != "2026.12.01" {
		t.Fatalf("水线日期算错: %q", day)
	}
	if len(ev.Items) != 1 || ev.Items[0] != "5696686a4bdc2da3298b456a" {
		t.Fatalf("奖励物品没取到: %+v", ev.Items)
	}
}

// 一次读取就丢掉「先预热尾巴、再取列表」这条路径：预热读到的事件必须留在缓存里。
func TestQuestSyncApplyKeepsPreheatEvents(t *testing.T) {
	root := t.TempDir()
	session := filepath.Join(root, "log_2026.12.01_21-18-20_1.3.5.1.48982")
	if err := os.MkdirAll(session, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(session, "2026.12.01_21-18-20_1.3.5.1.48982 output_000.log")
	if err := os.WriteFile(path, []byte(pipeFormatLog), 0o644); err != nil {
		t.Fatal(err)
	}

	// 清成「刚启动」的样子：尾巴空的、缓存空的、没有已见事件。
	questTail.Lock()
	questTail.path, questTail.offset, questTail.rest, questTail.head = "", 0, "", ""
	questTail.Unlock()
	questCache.Lock()
	questCache.stamp, questCache.events = "", nil
	questCache.Unlock()
	questApplied.Lock()
	questApplied.seen = map[string]bool{}
	questApplied.Unlock()

	got := questEventsSince(root, "")
	if len(got) != 1 || got[0].ID != "5a0449d586f77474e66227b7" {
		t.Fatalf("questEventsSince 应给出主钥匙，拿到 %d 条: %+v", len(got), got)
	}

	// 再来一次「同一份文件、没有任何新增字节」：缓存命中也要还在。
	again := questEventsSince(root, "")
	if len(again) != 1 || again[0].ID != "5a0449d586f77474e66227b7" {
		t.Fatalf("第二轮缓存命中后也应给出主钥匙，拿到 %d 条", len(again))
	}
	if !strings.Contains(again[0].Name, "主钥匙") {
		t.Fatalf("任务名没翻译出来: %+v", again[0])
	}
}
