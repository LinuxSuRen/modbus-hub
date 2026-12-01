// Package serialconsole 提供原始串口收发会话：打开串口、后台持续读、手动写，
// 并把每个收发数据帧广播给订阅者（Web 串口终端用）。与 Modbus 轮询互不共享：
// 同一个串口同时只能被一方打开，被轮询连接占用时打开会交由系统报错。
package serialconsole

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/grid-x/serial"
)

const (
	// histLimit 保留的最近帧数。SSE 重连/刷新页面时先回放这些帧。
	histLimit = 2000
	// subBuffer 单个订阅者的缓冲；慢消费者丢帧，不反压串口读取。
	subBuffer = 256
	// readTimeout 单次读超时。串口库在无数据时返回 ErrTimeout，读取循环据此轮询退出。
	readTimeout = 200 * time.Millisecond
)

// SubBuffer 单个订阅者的缓冲大小，供 SSE 处理器建通道。
const SubBuffer = subBuffer

// Config 串口终端参数（与连接配置分离，避免误改 Modbus 连接）。
type Config struct {
	Addr     string `json:"addr"`
	Baud     int    `json:"baud"`
	DataBits int    `json:"dataBits"`
	Parity   string `json:"parity"`
	StopBits int    `json:"stopBits"`
}

// normalize 补默认值并做最小校验。
func (c *Config) normalize() error {
	c.Addr = strings.TrimSpace(c.Addr)
	if c.Addr == "" {
		return fmt.Errorf("串口设备路径不能为空")
	}
	if c.Baud <= 0 {
		c.Baud = 9600
	}
	if c.DataBits <= 0 {
		c.DataBits = 8
	}
	if c.DataBits < 5 || c.DataBits > 8 {
		return fmt.Errorf("数据位仅支持 5..8")
	}
	if c.StopBits <= 0 {
		c.StopBits = 1
	}
	if c.StopBits != 1 && c.StopBits != 2 {
		return fmt.Errorf("停止位仅支持 1 或 2")
	}
	c.Parity = strings.ToUpper(strings.TrimSpace(c.Parity))
	if c.Parity == "" {
		c.Parity = "N"
	}
	switch c.Parity {
	case "N", "E", "O":
	default:
		return fmt.Errorf("校验位仅支持 N/E/O")
	}
	return nil
}

// Frame 一条收发记录。Dir 取值：rx（收到）、tx（发出）、info（提示）、error（错误）。
type Frame struct {
	Seq     uint64    `json:"seq"`
	Dir     string    `json:"dir"`
	Hex     string    `json:"hex,omitempty"`
	Text    string    `json:"text,omitempty"`
	Bytes   int       `json:"bytes,omitempty"`
	Message string    `json:"message,omitempty"`
	Time    time.Time `json:"time"`
}

// Status 串口终端当前状态。
type Status struct {
	Open      bool      `json:"open"`
	Config    Config    `json:"config"`
	OpenedAt  time.Time `json:"openedAt,omitempty"`
	RxBytes   uint64    `json:"rxBytes"`
	TxBytes   uint64    `json:"txBytes"`
	LastError string    `json:"lastError,omitempty"`
}

// openPort 便于测试替换。
var openPort = serial.Open

// Console 单实例串口终端。零值不可用，请用 New。
type Console struct {
	mu       sync.Mutex
	port     serial.Port
	cfg      Config
	openedAt time.Time
	rx, tx   uint64
	lastErr  string
	gen      int
	done     chan struct{}
	seq      uint64
	hist     []Frame
	subs     map[int]func(Frame)
	subSeq   int
}

// New 创建空的串口终端。
func New() *Console {
	return &Console{subs: make(map[int]func(Frame))}
}

// Open 打开串口并启动读取循环。已打开时返回错误，需先 Close。
func (c *Console) Open(cfg Config) error {
	if err := cfg.normalize(); err != nil {
		return err
	}

	c.mu.Lock()
	if c.port != nil {
		addr := c.cfg.Addr
		c.mu.Unlock()
		return fmt.Errorf("串口终端已打开 %s，请先关闭", addr)
	}
	c.mu.Unlock()

	p, err := openPort(&serial.Config{
		Address:  cfg.Addr,
		BaudRate: cfg.Baud,
		DataBits: cfg.DataBits,
		StopBits: cfg.StopBits,
		Parity:   cfg.Parity,
		Timeout:  readTimeout,
	})
	if err != nil {
		return fmt.Errorf("打开串口 %s: %w", cfg.Addr, err)
	}

	c.mu.Lock()
	// 并发打开：后到者把刚打开的口关掉。
	if c.port != nil {
		addr := c.cfg.Addr
		c.mu.Unlock()
		_ = p.Close()
		return fmt.Errorf("串口终端已打开 %s，请先关闭", addr)
	}
	c.port = p
	c.cfg = cfg
	c.openedAt = time.Now()
	c.rx, c.tx = 0, 0
	c.lastErr = ""
	c.gen++
	c.done = make(chan struct{})
	gen := c.gen
	done := c.done
	c.emitLocked(Frame{Dir: "info", Message: fmt.Sprintf("已打开 %s @ %d %d%s%d", cfg.Addr, cfg.Baud, cfg.DataBits, cfg.Parity, cfg.StopBits)})
	c.mu.Unlock()

	go c.readLoop(gen, done, p)
	return nil
}

// Close 关闭串口；未打开时为空操作。
func (c *Console) Close() error {
	c.mu.Lock()
	if c.port == nil {
		c.mu.Unlock()
		return nil
	}
	p := c.port
	c.port = nil
	c.gen++
	if c.done != nil {
		close(c.done)
		c.done = nil
	}
	c.lastErr = ""
	c.emitLocked(Frame{Dir: "info", Message: "串口已关闭"})
	c.mu.Unlock()

	return p.Close()
}

// Write 原样写入字节，并记录一条 tx 帧。
func (c *Console) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, fmt.Errorf("发送内容为空")
	}

	c.mu.Lock()
	p := c.port
	if p == nil {
		c.mu.Unlock()
		return 0, fmt.Errorf("串口终端未打开")
	}
	n, err := p.Write(data)
	if n > 0 {
		c.tx += uint64(n)
		c.emitLocked(newDataFrame("tx", data[:n]))
	}
	c.mu.Unlock()

	if err != nil {
		return n, fmt.Errorf("串口写入失败: %w", err)
	}
	if n != len(data) {
		return n, fmt.Errorf("串口写入不完整：%d/%d 字节", n, len(data))
	}
	return n, nil
}

// Status 返回线程安全的状态快照。
func (c *Console) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Status{
		Open:      c.port != nil,
		Config:    c.cfg,
		OpenedAt:  c.openedAt,
		RxBytes:   c.rx,
		TxBytes:   c.tx,
		LastError: c.lastErr,
	}
}

// ClearHistory 清空历史帧；已连接的 SSE 不受影响。
func (c *Console) ClearHistory() {
	c.mu.Lock()
	c.hist = nil
	c.mu.Unlock()
}

// Subscribe 注册监听并返回历史帧快照与取消函数。
// 历史快照与后续实时帧不会重复：追加历史和广播在同一把锁内完成。
func (c *Console) Subscribe(fn func(Frame)) (history []Frame, cancel func()) {
	c.mu.Lock()
	id := c.subSeq
	c.subSeq++
	c.subs[id] = fn
	history = append([]Frame(nil), c.hist...)
	c.mu.Unlock()

	return history, func() {
		c.mu.Lock()
		delete(c.subs, id)
		c.mu.Unlock()
	}
}

func (c *Console) readLoop(gen int, done <-chan struct{}, p serial.Port) {
	buf := make([]byte, 4096)
	for {
		select {
		case <-done:
			return
		default:
		}

		n, err := p.Read(buf)
		if n > 0 {
			c.handleRx(gen, buf[:n])
		}
		if err == nil {
			continue
		}
		if errors.Is(err, serial.ErrTimeout) {
			continue
		}
		c.handleReadErr(gen, err)
		return
	}
}

func (c *Console) handleRx(gen int, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	data := append([]byte(nil), b...)
	c.rx += uint64(len(data))
	c.emitLocked(newDataFrame("rx", data))
}

func (c *Console) handleReadErr(gen int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen || c.port == nil {
		return
	}
	p := c.port
	c.port = nil
	c.gen++
	if c.done != nil {
		close(c.done)
		c.done = nil
	}
	c.lastErr = err.Error()
	c.emitLocked(Frame{Dir: "error", Message: "串口读取出错，已断开：" + err.Error()})
	// 在锁外关闭：p.Close 可能较慢，避免阻塞状态查询。
	go func() { _ = p.Close() }()
}

// emitLocked 追加历史并广播；调用方必须持有 c.mu。
func (c *Console) emitLocked(f Frame) {
	c.seq++
	f.Seq = c.seq
	if f.Time.IsZero() {
		f.Time = time.Now()
	}
	c.hist = append(c.hist, f)
	if len(c.hist) > histLimit {
		c.hist = append([]Frame(nil), c.hist[len(c.hist)-histLimit:]...)
	}
	for _, fn := range c.subs {
		fn(f)
	}
}

func newDataFrame(dir string, b []byte) Frame {
	return Frame{
		Dir:   dir,
		Hex:   FormatHex(b),
		Text:  EscapeText(b),
		Bytes: len(b),
		Time:  time.Now(),
	}
}

// FormatHex 输出带空格的大写十六进制，如 "01 03 00 00"。
func FormatHex(b []byte) string {
	return fmt.Sprintf("% X", b)
}

// EscapeText 把字节渲染为单行可读文本：可打印 ASCII 原样保留，
// \r \n \t 与其它控制字节转义，方便在日志行里核对内容。
func EscapeText(b []byte) string {
	var sb strings.Builder
	for _, ch := range b {
		switch ch {
		case '\r':
			sb.WriteString(`\r`)
		case '\n':
			sb.WriteString(`\n`)
		case '\t':
			sb.WriteString(`\t`)
		default:
			if ch >= 0x20 && ch <= 0x7e {
				sb.WriteByte(ch)
			} else {
				fmt.Fprintf(&sb, `\x%02X`, ch)
			}
		}
	}
	return sb.String()
}

// ParseInput 把前端提交的发送内容转换为字节。
// format=hex 时允许空格/逗号/冒号/短横线分隔与 0x 前缀；format=text 时按 UTF-8 原样发送。
func ParseInput(data, format string, appendCRLF bool) ([]byte, error) {
	var b []byte
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "hex":
		s := strings.ReplaceAll(data, "0x", "")
		s = strings.ReplaceAll(s, "0X", "")
		s = strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\r', '\n', ',', ':', '-', '_':
				return -1
			}
			return r
		}, s)
		if s == "" {
			return nil, fmt.Errorf("发送内容为空")
		}
		if len(s)%2 != 0 {
			return nil, fmt.Errorf("十六进制字符个数须为偶数（当前 %d 个）", len(s))
		}
		var err error
		b, err = hex.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("十六进制格式错误: %w", err)
		}
	case "text":
		b = []byte(data)
	default:
		return nil, fmt.Errorf("不支持的发送格式 %q（仅 hex/text）", format)
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("发送内容为空")
	}
	if appendCRLF {
		b = append(b, '\r', '\n')
	}
	return b, nil
}
