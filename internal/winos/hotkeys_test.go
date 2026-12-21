package winos

import "testing"

func TestKeyCodeNumpad(t *testing.T) {
	cases := []struct {
		name string
		vk   int
	}{
		{"NUMPAD0", 0x60},
		{"NUMPAD1", 0x61},
		{"NUMPAD2", 0x62},
		{"NUMPAD3", 0x63},
		{"NUMPAD4", 0x64},
		{"NUMPAD5", 0x65},
		{"NUMPAD6", 0x66},
		{"NUMPAD7", 0x67},
		{"NUMPAD8", 0x68},
		{"NUMPAD9", 0x69},
		{"Numpad6", 0x66},
		{"NUMPADMULTIPLY", 0x6A},
		{"NUMPADADD", 0x6B},
		{"NUMPADSUBTRACT", 0x6D},
		{"NUMPADDECIMAL", 0x6E},
		{"NUMPADDIVIDE", 0x6F},
		{"NUMPADENTER", 0x0D},
		{"6", '6'},
		{"SPACE", 0x20},
		{"TAB", 0x09},
		{"HOME", 0x24},
		{"END", 0x23},
		{"INSERT", 0x2D},
		{"DELETE", 0x2E},
	}
	for _, tc := range cases {
		vk, ok := keyCode(tc.name)
		if !ok || vk != tc.vk {
			t.Errorf("keyCode(%q) = (0x%X, %v), want (0x%X, true)", tc.name, vk, ok, tc.vk)
		}
	}
	if _, ok := keyCode("NUMPAD10"); ok {
		t.Error("keyCode(NUMPAD10) should be false")
	}
	if _, ok := keyCode("NUMPADUNKNOWN"); ok {
		t.Error("keyCode(NUMPADUNKNOWN) should be false")
	}
}
