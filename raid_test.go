package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestNormalizeSide(t *testing.T) {
	cases := map[string]string{
		"Pmc": "pmc", "bear": "pmc", "USEC": "pmc",
		"Scav": "scav", "savage": "scav",
		"": "", "boss": "",
	}
	for in, want := range cases {
		if got := normalizeSide(in); got != want {
			t.Fatalf("normalizeSide(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScanRaidSide(t *testing.T) {
	dir := t.TempDir()
	body := "" +
		"2026-11-19 20:00:00.000 +03:00|0.1|0|TRACE-NetworkGameCreate profileStatus: Side: Scav, Location: bigmap\n" +
		"2026-11-19 20:00:01.000 +03:00|0.1|0|scene preset path:maps/customs_preset.bundle rcid:customs.scenespreset.asset\n"
	path := filepath.Join(dir, "application.log")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := scanRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "bigmap" || got.Side != "scav" {
		t.Fatalf("scanRaid = {ID:%q Side:%q}, want {bigmap scav}", got.ID, got.Side)
	}
}

func TestScanRaidSideFromMatching(t *testing.T) {
	dir := t.TempDir()
	body := "" +
		"2026-11-19 20:05:00.000 +03:00|0.1|0|TRACE-Matching profileStatus: Role: Bear, Location: woods\n" +
		"2026-11-19 20:05:02.000 +03:00|0.1|0|Got notification | UserMatchOver\n"
	path := filepath.Join(dir, "application.log")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := scanRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Side != "" {
		t.Fatalf("after UserMatchOver side should reset, got %q", got.Side)
	}
}

// 增量读：同一份文件分三次追加，每次都只解析新行，状态要一路接得上。
// 这同时证明「开着程序边玩边读」和「重启后整份重扫」结果一致。
func TestTailRaidPhasesIncremental(t *testing.T) {
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	appendLines := func(lines ...string) {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
			t.Fatal(err)
		}
	}

	appendLines(
		"2026-11-30 23:13:17.800|1.3.5.1.48982|Info|application|Session mode: Pve",
		"2026-11-30 23:17:09.100|1.3.5.1.48982|Info|application|scene preset path:maps/customs_preset.bundle rcid:bigmap.scenespreset.asset",
		"2026-11-30 23:17:35.721|1.3.5.1.48982|Info|application|LocationLoaded:20.6 real:26.53 diff:5.93",
	)
	got, err := tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "bigmap" || got.Session != "Pve" || got.Phase != phaseLoading {
		t.Fatalf("after preset: {ID:%q Session:%q Phase:%q}, want {bigmap Pve loading}",
			got.ID, got.Session, got.Phase)
	}

	appendLines(
		"2026-11-30 23:17:40.112|1.3.5.1.48982|Info|application|[Transit] Flag:Common, RaidId:6b0d9391d739d8cfc6050adc, Count:0, Locations:bigmap -> ",
		"2026-11-30 23:18:20.769|1.3.5.1.48982|Info|application|GameRunned:56.38(12.6) real:71.58(18.34) diff:15.2",
		"2026-11-30 23:18:20.769|1.3.5.1.48982|Info|application|GameStarted:56.38(0) real:71.58(0) diff:15.2",
	)
	got, err = tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != phaseRaid || got.Raid != "6b0d9391d739d8cfc6050adc" {
		t.Fatalf("after GameStarted: {Phase:%q Raid:%q}, want {raid 6b0d...}", got.Phase, got.Raid)
	}
	if got.Started.IsZero() {
		t.Fatal("Started should be set after GameStarted")
	}

	appendLines(
		"2026-11-30 23:41:10.315|1.3.5.1.48982|Info|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a AccountId:7492594",
	)
	got, err = tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Phase != phaseMenu || got.Ended.IsZero() {
		t.Fatalf("after back to menu: {Phase:%q Ended:%v}, want {menu non-zero}", got.Phase, got.Ended)
	}
	if got.ID != "bigmap" {
		t.Fatalf("map should stay as last raid, got %q", got.ID)
	}

	// 整份重扫必须和增量读出一模一样的结果。
	full, err := scanRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if full.Phase != got.Phase || !full.Started.Equal(got.Started) || !full.Ended.Equal(got.Ended) {
		t.Fatalf("full scan diverged from incremental: full=%+v tail=%+v", full, got)
	}
}

// 登录时也会打 PrepareSelectedProfileLocally，不能把它当成「本局结束」。
func TestTailRaidMenuLineBeforeRaid(t *testing.T) {
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	body := "" +
		"2026-11-30 23:13:17.800|1|Info|application|Session mode: Pve\n" +
		"2026-11-30 23:13:52.907|1|Info|application|PrepareSelectedProfileLocally ProfileId:670f22650dc91bbd690e2b0a AccountId:7492594\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Ended.IsZero() || got.Phase == phaseMenu {
		t.Fatalf("login-time profile line should not end a raid: %+v", got)
	}
}

// 半行（还没写换行）不能吃掉：下一次追加要接上。
func TestTailRaidPartialLine(t *testing.T) {
	raidTail = struct {
		sync.Mutex
		path   string
		offset int64
		rest   string
		state  raid
	}{}
	dir := t.TempDir()
	path := filepath.Join(dir, "application.log")
	if err := os.WriteFile(path, []byte("2026-11-30 23:13:17.800|1|Info|application|Session mo"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Session != "" {
		t.Fatalf("half line should not be parsed yet, got %q", got.Session)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("de: Pvp\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	got, err = tailRaid(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Session != "Pvp" {
		t.Fatalf("session = %q, want Pvp (half line should be joined)", got.Session)
	}
}
