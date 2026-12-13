package quest

// 补历史的流式解析（P1-A2 / P1-B7）：scanQuestLogsLimit 从「整份拼进 strings.Builder」
// 改成「每 ~512KB 喂一次 parseQuestLines」之后，结果必须和整份一次解析**逐条一致** ——
// 尤其是块边界上那条事件的时间戳（parseQuestLines 要往前看 4096 字节，丢了 overlap 就丢时间戳，
// 丢时间戳 = 水线抬不上去 = 同样的内容每轮重读）。
// 全部隔离在 t.TempDir()，不碰根目录的真实日志。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writeBulkLog 造一份「足够大、跨多个 512KB 块」的假日志，返回日志路径和
// 每条事件 id → 期望时间戳 的对照表。
func writeBulkLog(t *testing.T, blocks int) (string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	session := filepath.Join(root, "log_2026.12.05_10-00-00_1.3.5.1.48982")
	if err := os.MkdirAll(session, 0o755); err != nil {
		t.Fatal(err)
	}
	// 真实日志文件名是 "<时间戳> output_000.log"，前缀处理也要一起覆盖。
	path := filepath.Join(session, "2026.12.05_10-00-00_1.3.5.1.48982 output_000.log")

	pad := strings.Repeat("x", 20*1024) // 每块 20KB 无关内容，逼出多个分块
	want := map[string]string{}
	var b strings.Builder
	for i := 0; i < blocks; i++ {
		stamp := fmt.Sprintf("2026-12-%02d %02d:%02d:%02d", 1+i%9, i%24, (i*7)%60, (i*11)%60)
		id := fmt.Sprintf("%024x", i+1)
		kind := "successMessageText"
		switch i % 3 {
		case 1:
			kind = "description"
		case 2:
			kind = "failMessageText"
		}
		b.WriteString(fmt.Sprintf("[%s.100][INFO] Got notification | ChatMessageReceived\n", stamp))
		b.WriteString(fmt.Sprintf(
			"[%s.101][INFO] {\"type\":12,\"text\":\"quest started\",\"params\":{\"templateId\":\"%s %s 5c0647fdd443bc2504c2d371 0\"}}\n",
			stamp, id, kind))
		b.WriteString(pad)
		b.WriteByte('\n')
		want[id] = stamp
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, want
}

// fullParseQuestLog 是「整份一次解析」的参照实现（就是改造前的做法）。
func fullParseQuestLog(raw string) []QuestEvent {
	out := dedupeQuestEvents(parseQuestLines(nil, raw))
	sort.SliceStable(out, func(i, j int) bool { return out[i].Wall < out[j].Wall })
	return out
}

func TestScanQuestLogsLimitStreamMatchesFullParse(t *testing.T) {
	const blocks = 64 // 64 × ~20KB ≈ 1.3MB → 至少切 2 块
	path, want := writeBulkLog(t, blocks)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 2*questScanChunk {
		t.Fatalf("样本太小（%d 字节），分块逻辑没被覆盖到", len(raw))
	}

	full := fullParseQuestLog(string(raw))
	got := scanQuestLogsLimit(filepath.Dir(filepath.Dir(path)), 1)

	if len(got) != blocks || len(full) != blocks {
		t.Fatalf("事件数不对：流式 %d / 全量 %d / 期望 %d", len(got), len(full), blocks)
	}
	for i := range full {
		if full[i].ID != got[i].ID || full[i].Kind != got[i].Kind || full[i].Time != got[i].Time {
			t.Fatalf("第 %d 条不一致：全量 %+v / 流式 %+v", i, full[i], got[i])
		}
	}
	// 每条事件都必须带着自己的时间戳 —— 分块边界那条最容易丢。
	for _, ev := range got {
		if ev.Time == "" {
			t.Fatalf("事件没有时间戳（分块边界丢上下文）：%+v", ev)
		}
		if ev.Time != want[ev.ID] {
			t.Fatalf("时间戳取错：%s 拿到 %q，日志里是 %q", ev.ID, ev.Time, want[ev.ID])
		}
	}
}

// 空日志 / 单行日志不能因为分块逻辑多吐或漏吐事件。
func TestScanQuestLogsLimitStreamTinyLog(t *testing.T) {
	root := t.TempDir()
	session := filepath.Join(root, "log_2026.12.01_13-10-00_1.3.5.1.48982")
	if err := os.MkdirAll(session, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(session, "2026.12.01_13-10-00_1.3.5.1.48982 output_000.log")
	if err := os.WriteFile(path, []byte(sampleOutput), 0o644); err != nil {
		t.Fatal(err)
	}
	got := scanQuestLogsLimit(root, 1)
	if len(got) != 3 {
		t.Fatalf("小日志应解析出 3 条事件（完成 + 接取 + 失败），拿到 %d: %+v", len(got), got)
	}
	for _, ev := range got {
		if ev.Time == "" {
			t.Fatalf("小日志里的时间戳丢了：%+v", ev)
		}
	}
}
