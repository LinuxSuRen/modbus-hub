package httpserver

import (
	"net/http"
	"testing"
)

func TestSerialConsoleEndpoints(t *testing.T) {
	_, ts := newTestServer(t)

	// 初始状态：未打开
	resp, out := doJSON(t, "GET", ts.URL+"/api/serial/console", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %v %v", resp.StatusCode, out)
	}
	if out["open"] != false {
		t.Fatalf("初始应未打开: %v", out)
	}

	// 未打开时写：业务错误但 HTTP 200
	resp, out = doJSON(t, "POST", ts.URL+"/api/serial/console/write", map[string]interface{}{
		"data": "01 03", "format": "hex",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("write closed: %v %v", resp.StatusCode, out)
	}
	if out["ok"] != false || out["error"] == "" {
		t.Fatalf("未打开时写入应返回错误: %v", out)
	}

	// 非法十六进制：400
	resp, out = doJSON(t, "POST", ts.URL+"/api/serial/console/write", map[string]interface{}{
		"data": "0 1 0", "format": "hex",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad hex should 400: %v %v", resp.StatusCode, out)
	}

	// 空串口路径：400
	resp, out = doJSON(t, "POST", ts.URL+"/api/serial/console/open", map[string]interface{}{
		"addr": "", "baud": 9600,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty addr should 400: %v %v", resp.StatusCode, out)
	}

	// 不存在的串口：400 并带错误
	resp, out = doJSON(t, "POST", ts.URL+"/api/serial/console/open", map[string]interface{}{
		"addr": "/dev/definitely-not-exist-tty", "baud": 9600,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad port should 400: %v %v", resp.StatusCode, out)
	}
	if out["error"] == "" {
		t.Fatalf("want error message: %v", out)
	}

	// 清空历史
	resp, out = doJSON(t, "POST", ts.URL+"/api/serial/console/clear", nil)
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("clear: %v %v", resp.StatusCode, out)
	}
}
