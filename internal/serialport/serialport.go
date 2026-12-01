// Package serialport 枚举当前系统可用的串口，供连接管理界面的下拉选择。
package serialport

import "strings"

// Port 一个可用串口：Path 是打开串口所用的路径（如 COM8、/dev/ttyUSB0），
// Name 是设备描述（尽力而为，可能为空，如 "USB-SERIAL CH340"）。
// Hint 是依据路径/描述推断的芯片或设备类型（如 CH340），用于提示常见协议。
type Port struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
	Hint string `json:"hint,omitempty"`
}

// inferHint 由路径/描述推断串口芯片，识别不了时返回空。
func inferHint(path, name string) string {
	s := strings.ToLower(path + " " + name)
	switch {
	case strings.Contains(s, "ch340") || strings.Contains(s, "1a86"):
		return "CH340 USB 转串口，常见于 LCUS 系列 USB 继电器（默认 9600 8N1）"
	case strings.Contains(s, "ft232") || strings.Contains(s, "ftdi") || strings.Contains(s, "0403:"):
		return "FTDI USB 转串口"
	case strings.Contains(s, "cp210") || strings.Contains(s, "10c4:"):
		return "CP210x USB 转串口"
	case strings.Contains(s, "pl2303") || strings.Contains(s, "067b:"):
		return "PL2303 USB 转串口"
	case strings.Contains(s, "usbserial") || strings.Contains(s, "usb-serial"):
		return "USB 转串口，常见于 CH340/FTDI 芯片的 USB 继电器（默认 9600 8N1）"
	}
	return ""
}
