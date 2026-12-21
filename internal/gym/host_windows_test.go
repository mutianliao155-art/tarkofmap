//go:build windows

package gym

import (
	"testing"
	"unsafe"
)

func TestIsTarkovWindowTitle(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		{"EscapeFromTarkov", true},
		{"Escape from Tarkov", true},
		{"  escape from tarkov  ", true},
		{"escapefromtarkov", true},
		{"Escape from Tarkov Wiki - Chrome", false},
		{"塔科夫本地地图 v1.3.18", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isTarkovWindowTitle(tc.title); got != tc.want {
			t.Errorf("isTarkovWindowTitle(%q) = %v, want %v", tc.title, got, tc.want)
		}
	}
}

func TestSendInputStructLayout(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("INPUT 结构体布局只在 64 位下核对")
	}
	if got := unsafe.Sizeof(mouseInputLayout{}); got != 32 {
		t.Fatalf("MOUSEINPUT size = %d, want 32", got)
	}
	if got := unsafe.Sizeof(sendInputLayout{}); got != 40 {
		t.Fatalf("INPUT size = %d, want 40", got)
	}
}
