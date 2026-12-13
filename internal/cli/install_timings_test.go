package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kuddev/sinapis/internal/guest"
	"github.com/Kuddev/sinapis/internal/testfixture"
	"howett.net/plist"
)

func TestInstallTimingsAcrossDaemon(t *testing.T) {
	startCLIDaemon(t)
	data := testfixture.IPA(t, plist.BinaryFormat)
	path := testfixture.File(t, data)
	for _, fail := range []bool{false, true} {
		var installs atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				n, err := io.Copy(io.Discard, r.Body)
				if err != nil || n != int64(len(data)) {
					t.Error(n, err)
				}
				time.Sleep(10 * time.Millisecond)
				json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"size": n, "path": r.URL.Query().Get("path")}})
				return
			}
			var call struct {
				ID     uint64
				Method string
			}
			if err := json.NewDecoder(r.Body).Decode(&call); err != nil {
				t.Error(err)
				return
			}
			var result any
			switch call.Method {
			case "device.info":
				result = map[string]string{"ios_version": "26.6.2"}
			case "apps.install":
				installs.Add(1)
				result = guest.InstallResult{BundleID: "dev.sinapis.example", BundlePath: "/App.app", Registration: "User", Method: "install", Plugins: []json.RawMessage{}, UnregisteredPlugins: []json.RawMessage{}}
			case "apps.launch":
				if fail {
					http.Error(w, "launch failed", 503)
					return
				}
				result = guest.LaunchResult{PID: 42, FrontmostVerified: true}
			default:
				t.Error(call.Method)
			}
			json.NewEncoder(w).Encode(map[string]any{"id": call.ID, "result": result})
		}))
		args := []string{"ios", "install", "--endpoint", srv.URL, "--timings", "--launch", path}
		if fail {
			args = append([]string{"--json"}, args...)
		}
		var out, logs bytes.Buffer
		err := Run(t.Context(), args, &out, &logs)
		srv.Close()
		if (err != nil) != fail || installs.Load() != 1 || !json.Valid(out.Bytes()) || strings.Contains(logs.String(), path) {
			t.Fatal(out.String(), logs.String(), err)
		}
		var prev int64
		lines := bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n"))
		want := []string{"连接守护进程", "检查 IPA", "核对客体版本和设备能力", "上传 IPA", "等待客体确认 IPA 写入", "在 iOS 客体中安装", "启动应用"}
		if len(lines) != len(want) {
			t.Fatal(logs.String())
		}
		for i, line := range lines {
			var step installInterval
			if err := json.Unmarshal(line, &step); err != nil || step.Stage != want[i] || step.ElapsedMS < prev || step.DurationMS != step.ElapsedMS-prev {
				t.Fatal(string(line), err)
			}
			prev = step.ElapsedMS
			if i == 3 && (step.Bytes != int64(len(data)) || step.Total != step.Bytes) {
				t.Fatal(step)
			}
			if step.Finished && step.ElapsedMS < 10 {
				t.Fatal("write confirmation not included in elapsed time", step)
			}
			if step.Finished != (i == len(want)-1) || (step.Success != nil) != step.Finished || step.Finished && *step.Success == fail {
				t.Fatal(step)
			}
		}
	}
}
