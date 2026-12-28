package client

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"
)

type taskResult struct {
	Tasks   []downloadTask
	Cache   int64
	Limit   int
	Auto    bool
	Session string
}

func taskPost(t *testing.T, base, action string, in taskRequest, want int) taskResult {
	t.Helper()
	b, err := json.Marshal(struct {
		Action string
		taskRequest
	}{action, in})
	must(t, err)
	req, err := http.NewRequestWithContext(t.Context(), "POST", base+"/api", bytes.NewReader(b))
	must(t, err)
	req.Header.Set("X-FnGit-UI", "1")
	req.Header.Set("Origin", base)
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != want {
		msg, _ := io.ReadAll(res.Body)
		t.Fatalf("%s 返回 %d %s", action, res.StatusCode, msg)
	}
	var out taskResult
	if want == 200 {
		must(t, json.NewDecoder(res.Body).Decode(&out))
	}
	return out
}

func waitTask(t *testing.T, base string, condition func(taskResult) bool) taskResult {
	t.Helper()
	var last taskResult
	for i := 0; i < 500; i++ {
		last = taskPost(t, base, "task-list", taskRequest{}, 200)
		if condition(last) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("队列未到达预期状态 %+v", last)
	return last
}

func TestTaskResumeSpeed(t *testing.T) {
	run := &taskRun{}
	sink := taskSink{ctx: context.Background(), header: http.Header{}, w: io.Discard, run: run, size: 1024}
	sink.header.Set("X-FnGit-Resumed", "800")
	for _, size := range []int{512, 310, 202} {
		_, err := sink.Write(make([]byte, size))
		must(t, err)
	}
	if run.network.Load() != 224 || run.done.Load() != 1024 {
		t.Fatal("重放缓存被算入网络速度")
	}
}
func TestTaskCenter(t *testing.T) {
	data := bytes.Repeat([]byte("test"), 1<<19)
	f, member := newResumeFixture(t, data, "second.bin", "third.bin")
	member("read")
	c, base := localAt(t, f.Addr, f.Storage)
	taskPost(t, base, "task-list", taskRequest{}, 400)
	c.EnableDesktop()
	connectTestPeer(t, c, base, f.Origin, "1001", func(n int) bool { time.Sleep(4 * time.Millisecond); return true })
	folder := t.TempDir()
	in := taskRequest{Origin: f.Origin, Name: "Resume", Owner: "1000", Tag: "v1", Folder: folder}
	in.Session = taskPost(t, base, "release-files", in, 200).Session
	if in.Session == "" {
		t.Fatal("未绑定会话")
	}
	for _, name := range []string{"sample.bin", "second.bin", "third.bin"} {
		in.Items = append(in.Items, attachment{name, f.Digest, int64(len(data))})
	}
	bad := in
	bad.Items = []attachment{{"../outside.bin", f.Digest, 1}}
	taskPost(t, base, "task-add", bad, 400)
	out := taskPost(t, base, "task-add", in, 200)
	if out.Limit != 2 || out.Auto || len(out.Tasks) != 3 || out.Tasks[0].State != "下载中" || out.Tasks[1].State != "下载中" || out.Tasks[2].State != "等待中" {
		t.Fatalf("并发限制异常 %+v", out)
	}
	taskPost(t, base, "task-add", in, 400)
	taskPost(t, base, "task-cancel", taskRequest{ID: out.Tasks[2].ID}, 200)
	waitTask(t, base, func(v taskResult) bool { return v.Tasks[0].Done > 0 && v.Tasks[1].Done > 0 })
	if taskPost(t, base, "task-clean", taskRequest{}, 200).Cache == 0 {
		t.Fatal("清理了活跃分片")
	}
	first := taskRequest{ID: out.Tasks[0].ID}
	taskPost(t, base, "task-pause", first, 200)
	c.workers.Wait()
	out = taskPost(t, base, "task-list", taskRequest{}, 200)
	if out.Tasks[0].State != "已暂停" || out.Tasks[0].Done == 0 || out.Tasks[1].State != "已完成" || out.Tasks[2].State != "已取消" {
		t.Fatalf("意外状态 %+v", out)
	}
	if _, err := os.Stat(out.Tasks[0].Path); !os.IsNotExist(err) {
		t.Fatal("暂停后发布了文件")
	}
	resumed := taskPost(t, base, "task-resume", first, 200)
	if resumed.Tasks[0].Done < out.Tasks[0].Done {
		t.Fatal("恢复时错误显示进度归零")
	}
	c.workers.Wait()
	for _, row := range out.Tasks[:2] {
		got, e := os.ReadFile(row.Path)
		must(t, e)
		if runtime.GOOS == "windows" {
			mark, e := os.ReadFile(row.Path + ":Zone.Identifier")
			must(t, e)
			if !bytes.Contains(mark, []byte("ZoneId=3")) {
				t.Fatal("Windows 来源标记丢失")
			}
		}
		if !bytes.Equal(got, data) {
			t.Fatal("附件内容不符")
		}
	}
	must(t, os.WriteFile(out.Tasks[0].Path, []byte("keep"), 0600))
	taskPost(t, base, "task-resume", first, 200)
	c.workers.Wait()
	got, e := os.ReadFile(out.Tasks[0].Path)
	must(t, e)
	if string(got) != "keep" {
		t.Fatal("覆盖了已有文件")
	}
	taskPost(t, base, "task-remove", first, 200)
}

func TestTaskRecovery(t *testing.T) {
	data := bytes.Repeat([]byte("data"), 1<<19)
	f, member := newResumeFixture(t, data)
	member("read")
	c, base := localAt(t, f.Addr, f.Storage)
	c.EnableDesktop()
	slow := func(n int) bool { time.Sleep(3 * time.Millisecond); return true }
	connectTestPeer(t, c, base, f.Origin, "1001", slow)
	in := taskRequest{Origin: f.Origin, Name: "Resume", Owner: "1000", Tag: "v1", Folder: t.TempDir(), Items: []attachment{{"sample.bin", f.Digest, int64(len(data))}}}
	in.Session = taskPost(t, base, "release-files", in, 200).Session
	taskPost(t, base, "task-add", in, 200)
	waitTask(t, base, func(v taskResult) bool { return v.Tasks[0].Done > 0 })
	c.Close()
	c2, base2 := localAt(t, "127.0.0.1:0", f.Storage)
	c2.EnableDesktop()
	connectTestPeer(t, c2, base2, f.Origin, "1000", nil)
	if v := taskPost(t, base2, "task-list", taskRequest{}, 200); len(v.Tasks) != 0 {
		t.Fatal("切换账号后暴露了旧任务")
	}
	taskPost(t, base2, "task-add", in, 400)
	connectTestPeer(t, c2, base2, f.Origin, "1001", slow)
	v := taskPost(t, base2, "task-list", taskRequest{}, 200)
	if len(v.Tasks) != 1 || v.Tasks[0].State != "已暂停" || v.Tasks[0].Done == 0 {
		t.Fatalf("默认应暂停 %+v", v)
	}
	taskPost(t, base2, "task-settings", taskRequest{Auto: true, Limit: 1}, 200)
	taskPost(t, base2, "task-resume", taskRequest{ID: v.Tasks[0].ID}, 200)
	c2.Close()
	member("remove")
	connectTestPeer(t, c2, base2, f.Origin, "1001", nil)
	v = waitTask(t, base2, func(v taskResult) bool { return len(v.Tasks) == 1 && v.Tasks[0].State == "失败" })
	if !v.Auto || v.Limit != 1 || v.Tasks[0].Problem != "无读取权限或附件已移除" {
		t.Fatalf("撤权后异常 %+v", v)
	}
	if _, err := os.Stat(v.Tasks[0].Path); !os.IsNotExist(err) {
		t.Fatal("撤权后仍然保存了文件")
	}
	if taskPost(t, base2, "task-clean", taskRequest{}, 200).Cache != 0 {
		t.Fatal("空闲缓存未清理")
	}
}
