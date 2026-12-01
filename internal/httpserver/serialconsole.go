package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/linuxsuren/modbus-hub/internal/serialconsole"
)

// serialConsoleStatus GET /api/serial/console 当前串口终端状态。
func (s *Server) serialConsoleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Serial.Status())
}

// serialConsoleOpen POST /api/serial/console/open 打开串口。
func (s *Server) serialConsoleOpen(w http.ResponseWriter, r *http.Request) {
	var req serialconsole.Config
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Serial.Open(req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "status": s.Serial.Status()})
}

// serialConsoleClose POST /api/serial/console/close 关闭串口。
func (s *Server) serialConsoleClose(w http.ResponseWriter, r *http.Request) {
	if err := s.Serial.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, map[string]interface{}{"ok": true, "status": s.Serial.Status()})
}

type serialConsoleWriteReq struct {
	Data       string `json:"data"`
	Format     string `json:"format"` // hex | text
	AppendCRLF bool   `json:"appendCrlf"`
}

// serialConsoleWrite POST /api/serial/console/write 原样写串口。
func (s *Server) serialConsoleWrite(w http.ResponseWriter, r *http.Request) {
	var req serialConsoleWriteReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	data, err := serialconsole.ParseInput(req.Data, req.Format, req.AppendCRLF)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	n, err := s.Serial.Write(data)
	if err != nil {
		writeJSON(w, map[string]interface{}{"ok": false, "error": err.Error(), "bytes": n})
		return
	}
	writeJSON(w, map[string]interface{}{
		"ok":    true,
		"bytes": n,
		"hex":   serialconsole.FormatHex(data),
		"text":  serialconsole.EscapeText(data),
	})
}

// serialConsoleClear POST /api/serial/console/clear 清空服务端历史帧。
func (s *Server) serialConsoleClear(w http.ResponseWriter, r *http.Request) {
	s.Serial.ClearHistory()
	writeJSON(w, map[string]bool{"ok": true})
}

// serialConsoleEvents GET /api/serial/console/events 串口收发 SSE 流，事件名 console。
func (s *Server) serialConsoleEvents(w http.ResponseWriter, req *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errStr("当前响应不支持流式写入"))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl.Flush()

	ch := make(chan serialconsole.Frame, serialconsole.SubBuffer)
	history, cancel := s.Serial.Subscribe(func(f serialconsole.Frame) {
		select {
		case ch <- f:
		default: // 慢消费者丢帧，不影响串口读取
		}
	})
	defer cancel()

	// 先回放历史，再消费实时帧；两者不会重复（见 Console.Subscribe）。
	for _, f := range history {
		if !writeConsoleFrame(w, fl, f) {
			return
		}
	}

	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-req.Context().Done():
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		case f := <-ch:
			if !writeConsoleFrame(w, fl, f) {
				return
			}
		}
	}
}

func writeConsoleFrame(w http.ResponseWriter, fl http.Flusher, f serialconsole.Frame) bool {
	data, err := json.Marshal(f)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "event: console\ndata: %s\n\n", data); err != nil {
		return false
	}
	fl.Flush()
	return true
}
