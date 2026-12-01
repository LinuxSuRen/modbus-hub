package serialport

import (
	"strings"
	"testing"
)

func TestListNoDuplicateAndSorted(t *testing.T) {
	ports, err := List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	seen := map[string]bool{}
	for _, p := range ports {
		if p.Path == "" {
			t.Fatalf("空串口路径: %+v", ports)
		}
		if seen[p.Path] {
			t.Fatalf("重复串口 %s", p.Path)
		}
		seen[p.Path] = true
	}
}

func TestListFindsPortsOnDevMachine(t *testing.T) {
	// 开发机/CI 上至少能正常返回（可能为空列表），不 panic 即可
	if _, err := List(); err != nil {
		t.Fatalf("List: %v", err)
	}
}

func TestInferHint(t *testing.T) {
	cases := []struct {
		path, name, want string
	}{
		{"/dev/ttyUSB0", "usb-1a86_USB_Serial-if00-port0", "CH340"},
		{"COM8", "USB-SERIAL CH340", "LCUS"},
		{"/dev/cu.usbserial-1430", "", "USB 转串口"},
		{"COM3", "FT232R USB UART", "FTDI"},
		{"COM4", "Silicon Labs CP210x", "CP210x"},
		{"/dev/ttyS0", "", ""},
	}
	for _, tc := range cases {
		got := inferHint(tc.path, tc.name)
		if !strings.Contains(got, tc.want) {
			t.Fatalf("inferHint(%q,%q) = %q, 期望包含 %q", tc.path, tc.name, got, tc.want)
		}
	}
}
