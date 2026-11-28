package main

import (
	"os"
	"path/filepath"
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
