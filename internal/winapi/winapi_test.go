package winapi

import (
	"testing"
	"unsafe"
)

func TestStructLayouts(t *testing.T) {
	tests := []struct {
		name string
		size uintptr
		want uintptr
	}{
		{"WNDCLASSEXW", unsafe.Sizeof(WNDCLASSEXW{}), 80},
		{"MSG", unsafe.Sizeof(MSG{}), 48},
		{"NOTIFYICONDATAW", unsafe.Sizeof(NOTIFYICONDATAW{}), 976},
		{"BITMAPINFOHEADER", unsafe.Sizeof(BITMAPINFOHEADER{}), 40},
		{"POINT", unsafe.Sizeof(POINT{}), 8},
		{"BLENDFUNCTION", unsafe.Sizeof(BLENDFUNCTION{}), 4},
	}
	for _, tt := range tests {
		if tt.size != tt.want {
			t.Errorf("%s size = %d, want %d", tt.name, tt.size, tt.want)
		}
	}
	if off := unsafe.Offsetof(NOTIFYICONDATAW{}.HIcon); off != 32 {
		t.Errorf("NOTIFYICONDATAW.HIcon offset = %d, want 32", off)
	}
	if off := unsafe.Offsetof(NOTIFYICONDATAW{}.UVersion); off != 816 {
		t.Errorf("NOTIFYICONDATAW.UVersion offset = %d, want 816", off)
	}
}
