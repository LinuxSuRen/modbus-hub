package serialconsole

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grid-x/serial"
)

func TestParseInput(t *testing.T) {
	cases := []struct {
		name   string
		data   string
		format string
		crlf   bool
		want   []byte
	}{
		{"hex spaces", "01 03 00 00 00 01", "hex", false, []byte{0x01, 0x03, 0, 0, 0, 1}},
		{"hex compact", "01030000", "hex", false, []byte{0x01, 0x03, 0, 0}},
		{"hex 0x prefixes", "0x01,0x03,0x0A", "hex", false, []byte{0x01, 0x03, 0x0A}},
		{"hex lower", "a0 01 01 a2", "", false, []byte{0xA0, 0x01, 0x01, 0xA2}},
		{"text", "on\r\n", "text", false, []byte("on\r\n")},
		{"text append crlf", "AT+ON", "text", true, []byte("AT+ON\r\n")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseInput(tc.data, tc.format, tc.crlf)
			if err != nil {
				t.Fatalf("ParseInput: %v", err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("got % X, want % X", got, tc.want)
			}
		})
	}

	bad := []struct {
		data, format string
	}{
		{"", "hex"},
		{"0 1 0", "hex"},
		{"zz", "hex"},
		{"", "text"},
		{"01", "base64"},
	}
	for _, tc := range bad {
		if _, err := ParseInput(tc.data, tc.format, false); err == nil {
			t.Fatalf("ParseInput(%q, %q) 应报错", tc.data, tc.format)
		}
	}
}

func TestFormatHexAndEscapeText(t *testing.T) {
	b := []byte{0x01, 0x03, 0x02, 0x00, 'O', 'K', 0xFF, '\r', '\n'}
	if got := FormatHex(b); got != "01 03 02 00 4F 4B FF 0D 0A" {
		t.Fatalf("FormatHex = %q", got)
	}
	if got := EscapeText(b); got != `\x01\x03\x02\x00OK\xFF\r\n` {
		t.Fatalf("EscapeText = %q", got)
	}
}

func TestConfigNormalize(t *testing.T) {
	c := Config{Addr: "  /dev/ttyUSB0  ", Parity: "n"}
	if err := c.normalize(); err != nil {
		t.Fatal(err)
	}
	if c.Addr != "/dev/ttyUSB0" || c.Baud != 9600 || c.DataBits != 8 || c.StopBits != 1 || c.Parity != "N" {
		t.Fatalf("defaults not applied: %+v", c)
	}
	for _, bad := range []Config{
		{},
		{Addr: "x", Parity: "X"},
		{Addr: "x", StopBits: 3},
		{Addr: "x", DataBits: 9},
	} {
		if err := bad.normalize(); err == nil {
			t.Fatalf("normalize(%+v) 应报错", bad)
		}
	}
}

// fakePort 模拟串口：写入记录到缓冲，读从 channel 取数据，无数据返回 ErrTimeout。
type fakePort struct {
	mu      sync.Mutex
	written []byte
	rx      chan []byte
	closed  chan struct{}
	once    sync.Once
}

func newFakePort() *fakePort {
	return &fakePort{rx: make(chan []byte, 8), closed: make(chan struct{})}
}

func (f *fakePort) Read(p []byte) (int, error) {
	select {
	case b := <-f.rx:
		return copy(p, b), nil
	case <-f.closed:
		return 0, fmt.Errorf("port closed")
	case <-time.After(5 * time.Millisecond):
		return 0, serial.ErrTimeout
	}
}

func (f *fakePort) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.written = append(f.written, p...)
	return len(p), nil
}

func (f *fakePort) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

func (f *fakePort) writtenBytes() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.written...)
}

func useFakePort(t *testing.T, fp *fakePort) {
	t.Helper()
	old := openPort
	openPort = func(*serial.Config) (serial.Port, error) { return fp, nil }
	t.Cleanup(func() { openPort = old })
}

func TestConsoleRoundTrip(t *testing.T) {
	fp := newFakePort()
	useFakePort(t, fp)

	c := New()
	var mu sync.Mutex
	var frames []Frame
	_, cancel := c.Subscribe(func(f Frame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})
	defer cancel()

	if err := c.Open(Config{Addr: "fake", Baud: 9600}); err != nil {
		t.Fatal(err)
	}
	if !c.Status().Open {
		t.Fatal("打开后状态应为 open")
	}
	if err := c.Open(Config{Addr: "fake"}); err == nil {
		t.Fatal("重复打开应报错")
	}

	if _, err := c.Write([]byte{0x01, 0x03}); err != nil {
		t.Fatal(err)
	}
	if got := fp.writtenBytes(); !bytes.Equal(got, []byte{0x01, 0x03}) {
		t.Fatalf("写入内容 % X", got)
	}

	fp.rx <- []byte{0x01, 0x03, 0x02, 0x00, 'K'}
	waitFrame(t, &mu, &frames, func(f Frame) bool {
		return f.Dir == "rx" && strings.Contains(f.Hex, "01 03 02 00 4B")
	})

	st := c.Status()
	if st.RxBytes != 5 || st.TxBytes != 2 {
		t.Fatalf("字节统计 rx=%d tx=%d", st.RxBytes, st.TxBytes)
	}

	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if c.Status().Open {
		t.Fatal("关闭后状态应为 closed")
	}
	if _, err := c.Write([]byte{0x01}); err == nil {
		t.Fatal("关闭后写入应报错")
	}
}

func TestConsoleHistoryReplay(t *testing.T) {
	fp := newFakePort()
	useFakePort(t, fp)

	c := New()
	if err := c.Open(Config{Addr: "fake"}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	if _, err := c.Write([]byte{0xA0, 0x01}); err != nil {
		t.Fatal(err)
	}
	hist, cancel := c.Subscribe(func(Frame) {})
	defer cancel()
	found := false
	for _, f := range hist {
		if f.Dir == "tx" && f.Hex == "A0 01" {
			found = true
		}
	}
	if !found {
		t.Fatalf("历史快照缺少发送帧: %+v", hist)
	}
}

func waitFrame(t *testing.T, mu *sync.Mutex, frames *[]Frame, match func(Frame) bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, f := range *frames {
			if match(f) {
				mu.Unlock()
				return
			}
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("等不到目标帧，已收到: %+v", *frames)
}
