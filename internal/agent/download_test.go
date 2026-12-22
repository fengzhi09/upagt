package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// shortDownloadTiming makes the retry and stall waits short for tests.
func shortDownloadTiming(t *testing.T) {
	t.Helper()
	oldStall, oldBase, oldMax, oldInterval :=
		downloadStallTimeout, downloadRetryBase, downloadMaxRetries, downloadProgressInterval
	downloadStallTimeout = 150 * time.Millisecond
	downloadRetryBase = time.Millisecond
	downloadMaxRetries = 4
	downloadProgressInterval = time.Second
	t.Cleanup(func() {
		downloadStallTimeout, downloadRetryBase, downloadMaxRetries, downloadProgressInterval =
			oldStall, oldBase, oldMax, oldInterval
	})
}

// isolatedTempDir points os.CreateTemp at a fresh directory so a test can see
// whether a failed download left its temporary file behind.
func isolatedTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func TestDownloadAsNormal(t *testing.T) {
	shortDownloadTiming(t)
	payload := bytes.Repeat([]byte("normal-payload-"), 512)
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Disposition", "attachment; filename=app.deb")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.Write(payload)
	}))
	defer srv.Close()

	var reports []downloadProgress
	file, err := downloadAs(context.Background(), srv.URL+"/download", "upagt-normal-*.deb", "test-agent", func(p downloadProgress) {
		reports = append(reports, p)
	})
	if err != nil {
		t.Fatalf("正常下载失败: %v", err)
	}
	defer os.Remove(file.Path)
	if gotUA != "test-agent" {
		t.Errorf("User-Agent = %q, 应为 test-agent", gotUA)
	}
	if file.Name != "app.deb" {
		t.Errorf("Name = %q, 应为 app.deb", file.Name)
	}
	if file.FinalURL != srv.URL+"/download" {
		t.Errorf("FinalURL = %q, 应为 %q", file.FinalURL, srv.URL+"/download")
	}
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("下载内容不一致: 得到 %d 字节, 应为 %d 字节", len(body), len(payload))
	}
	if len(reports) != 1 {
		t.Fatalf("快速下载应只回调一次进度, 实际 %d 次", len(reports))
	}
	if got := reports[0]; got.Written != int64(len(payload)) || got.Total != int64(len(payload)) || got.Speed < 0 {
		t.Errorf("最终进度 = %+v, 应为 Written=%d Total=%d Speed>=0", got, len(payload), len(payload))
	}
}

func TestDownloadAsNilProgressIsSilent(t *testing.T) {
	shortDownloadTiming(t)
	payload := []byte("silent payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer srv.Close()

	oldOut, oldErr := os.Stdout, os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道失败: %v", err)
	}
	os.Stdout, os.Stderr = w, w

	file, downloadErr := downloadAs(context.Background(), srv.URL, "upagt-silent-*.bin", "upagt", nil)

	os.Stdout, os.Stderr = oldOut, oldErr
	w.Close()
	captured, readErr := io.ReadAll(r)
	r.Close()
	if readErr != nil {
		t.Fatalf("读取输出失败: %v", readErr)
	}
	if len(captured) != 0 {
		t.Errorf("nil 进度回调时不应有任何输出, 实际写出 %d 字节: %q", len(captured), captured)
	}
	if downloadErr != nil {
		t.Fatalf("nil 进度回调时下载失败: %v", downloadErr)
	}
	defer os.Remove(file.Path)
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("下载内容不一致")
	}
}

func TestDownloadAsStallTimeout(t *testing.T) {
	shortDownloadTiming(t)
	downloadStallTimeout = 120 * time.Millisecond
	downloadMaxRetries = 1
	tmp := isolatedTempDir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("partial"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	start := time.Now()
	_, err := downloadAs(context.Background(), srv.URL, "upagt-stall-*.deb", "upagt", nil)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("停滞时应报错")
	}
	if !strings.Contains(err.Error(), "停滞") {
		t.Errorf("错误信息应说明下载停滞, 实际: %v", err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("停滞超时耗时 %s, 过长", elapsed)
	}
	assertDirEmpty(t, tmp)
}

func TestDownloadAsResumesWithRange206(t *testing.T) {
	shortDownloadTiming(t)
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	split := 10
	var mu sync.Mutex
	requests := 0
	var ranges []string
	var rec handlerRecorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		n := requests
		ranges = append(ranges, r.Header.Get("Range"))
		mu.Unlock()
		if n == 1 {
			rec.set(writePartialAndClose(w, payload, split))
			return
		}
		if r.Header.Get("Range") != fmt.Sprintf("bytes=%d-", split) {
			http.Error(w, "missing range", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", split, len(payload)-1, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)-split))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(payload[split:])
	}))
	defer srv.Close()

	var reports []downloadProgress
	file, err := downloadAs(context.Background(), srv.URL, "upagt-resume-*.deb", "upagt", func(p downloadProgress) {
		reports = append(reports, p)
	})
	rec.check(t)
	if err != nil {
		t.Fatalf("206 续传失败: %v", err)
	}
	defer os.Remove(file.Path)
	mu.Lock()
	defer mu.Unlock()
	if requests != 2 {
		t.Errorf("请求次数 = %d, 应为 2", requests)
	}
	if len(ranges) != 2 || ranges[0] != "" || ranges[1] != fmt.Sprintf("bytes=%d-", split) {
		t.Errorf("Range 头 = %q, 第 2 次应为 bytes=%d-", ranges, split)
	}
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("续传内容不一致: %q, 应为 %q", body, payload)
	}
	if len(reports) == 0 {
		t.Fatal("续传应回调进度")
	}
	last := reports[len(reports)-1]
	if last.Written != int64(len(payload)) || last.Total != int64(len(payload)) {
		t.Errorf("最终进度 = %+v, 应为 Written=%d Total=%d", last, len(payload), len(payload))
	}
}

func TestDownloadAsRestartsOn200AfterRetry(t *testing.T) {
	shortDownloadTiming(t)
	payload := []byte("abcdefghijklmnopqrstuvwxyz0123456789")
	split := 8
	var mu sync.Mutex
	requests := 0
	var gotRange string
	var rec handlerRecorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		n := requests
		if n == 2 {
			gotRange = r.Header.Get("Range")
		}
		mu.Unlock()
		if n == 1 {
			rec.set(writePartialAndClose(w, payload, split))
			return
		}
		// Ignore the Range header and serve the whole file from the start.
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		w.Write(payload)
	}))
	defer srv.Close()

	file, err := downloadAs(context.Background(), srv.URL, "upagt-restart-*.deb", "upagt", nil)
	rec.check(t)
	if err != nil {
		t.Fatalf("200 回退下载失败: %v", err)
	}
	defer os.Remove(file.Path)
	mu.Lock()
	if requests != 2 {
		t.Errorf("请求次数 = %d, 应为 2", requests)
	}
	if gotRange != fmt.Sprintf("bytes=%d-", split) {
		t.Errorf("第 2 次 Range = %q, 应为 bytes=%d-", gotRange, split)
	}
	mu.Unlock()
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("200 回退后内容不一致: %q, 应为 %q", body, payload)
	}
}

func TestDownloadAsRetriesExhausted(t *testing.T) {
	shortDownloadTiming(t)
	tmp := isolatedTempDir(t)
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	_, err := downloadAs(context.Background(), srv.URL, "upagt-fail-*.deb", "upagt", nil)
	if err == nil {
		t.Fatal("超过重试次数后应报错")
	}
	if requests != downloadMaxRetries+1 {
		t.Errorf("请求次数 = %d, 应为 %d", requests, downloadMaxRetries+1)
	}
	if !strings.Contains(err.Error(), "503") && !strings.Contains(err.Error(), "重试") {
		t.Errorf("错误信息应包含最后一次失败原因, 实际: %v", err)
	}
	assertDirEmpty(t, tmp)
}

func TestDownloadAs416CompleteWhenLocalMatchesTotal(t *testing.T) {
	shortDownloadTiming(t)
	payload := bytes.Repeat([]byte("complete-416-"), 64)
	var mu sync.Mutex
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		n := len(ranges)
		mu.Unlock()
		if n == 1 {
			// Declare more bytes than sent, so the client gets a read error
			// after the whole payload is already on disk.
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)+16))
			w.Write(payload)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(payload)))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer srv.Close()

	file, err := downloadAs(context.Background(), srv.URL, "upagt-416-complete-*.bin", "upagt", nil)
	if err != nil {
		t.Fatalf("本地已完整时 416 应判定完成, 实际: %v", err)
	}
	defer os.Remove(file.Path)
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("下载内容不一致: 得到 %d 字节, 应为 %d 字节", len(body), len(payload))
	}
	mu.Lock()
	defer mu.Unlock()
	assertRanges(t, ranges, []string{"", fmt.Sprintf("bytes=%d-", len(payload))})
}

func TestDownloadAs416TruncatesAndRestarts(t *testing.T) {
	shortDownloadTiming(t)
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	split := 10
	var mu sync.Mutex
	var ranges []string
	var rec handlerRecorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		n := len(ranges)
		mu.Unlock()
		switch {
		case n == 1:
			rec.set(writePartialAndClose(w, payload, split))
		case n == 2:
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(payload)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			w.Write(payload)
		}
	}))
	defer srv.Close()

	file, err := downloadAs(context.Background(), srv.URL, "upagt-416-restart-*.bin", "upagt", nil)
	rec.check(t)
	if err != nil {
		t.Fatalf("416 后截断重下失败: %v", err)
	}
	defer os.Remove(file.Path)
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("重下内容不一致: %q, 应为 %q", body, payload)
	}
	mu.Lock()
	defer mu.Unlock()
	assertRanges(t, ranges, []string{"", fmt.Sprintf("bytes=%d-", split), ""})
}

func TestDownloadAs416WithoutContentRangeRestarts(t *testing.T) {
	shortDownloadTiming(t)
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	split := 10
	var mu sync.Mutex
	var ranges []string
	var rec handlerRecorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		n := len(ranges)
		mu.Unlock()
		switch {
		case n == 1:
			rec.set(writePartialAndClose(w, payload, split))
		case n == 2:
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			w.Write(payload)
		}
	}))
	defer srv.Close()

	file, err := downloadAs(context.Background(), srv.URL, "upagt-416-norange-*.bin", "upagt", nil)
	rec.check(t)
	if err != nil {
		t.Fatalf("无 Content-Range 的 416 后截断重下失败: %v", err)
	}
	defer os.Remove(file.Path)
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("重下内容不一致: %q, 应为 %q", body, payload)
	}
	mu.Lock()
	defer mu.Unlock()
	assertRanges(t, ranges, []string{"", fmt.Sprintf("bytes=%d-", split), ""})
}

func TestDownloadAs416DoesNotResendSameRange(t *testing.T) {
	shortDownloadTiming(t)
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	split := 10
	var mu sync.Mutex
	var ranges []string
	var rec handlerRecorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		n := len(ranges)
		mu.Unlock()
		switch {
		case n == 1:
			rec.set(writePartialAndClose(w, payload, split))
		case n == 2:
			w.Header().Set("Content-Range", "bytes */100")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		default:
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			w.Write(payload)
		}
	}))
	defer srv.Close()

	file, err := downloadAs(context.Background(), srv.URL, "upagt-416-nodupe-*.bin", "upagt", nil)
	rec.check(t)
	if err != nil {
		t.Fatalf("416 后重下失败: %v", err)
	}
	defer os.Remove(file.Path)
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatalf("读取下载文件失败: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Errorf("重下内容不一致: %q, 应为 %q", body, payload)
	}
	mu.Lock()
	defer mu.Unlock()
	want := fmt.Sprintf("bytes=%d-", split)
	seen := 0
	for _, got := range ranges {
		if got == want {
			seen++
		}
	}
	if seen != 1 {
		t.Errorf("Same Range %q 被发送 %d 次, Range 序列 = %q", want, seen, ranges)
	}
	assertRanges(t, ranges, []string{"", want, ""})
}

func TestDownloadAsProgressRateLimit(t *testing.T) {
	shortDownloadTiming(t)
	downloadProgressInterval = 40 * time.Millisecond
	downloadStallTimeout = 2 * time.Second
	total := 30 * 1024
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(total))
		flusher, _ := w.(http.Flusher)
		chunk := total / 15
		for sent := 0; sent < total; sent += chunk {
			end := sent + chunk
			if end > total {
				end = total
			}
			w.Write(bytes.Repeat([]byte("x"), end-sent))
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(15 * time.Millisecond)
		}
	}))
	defer srv.Close()

	var mu sync.Mutex
	var times []time.Time
	var reports []downloadProgress
	file, err := downloadAs(context.Background(), srv.URL, "upagt-rate-*.deb", "upagt", func(p downloadProgress) {
		mu.Lock()
		times = append(times, time.Now())
		reports = append(reports, p)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	defer os.Remove(file.Path)
	mu.Lock()
	defer mu.Unlock()
	if len(reports) < 2 {
		t.Fatalf("慢速下载应定期回调, 实际只有 %d 次", len(reports))
	}
	for i := 1; i < len(times); i++ {
		gap := times[i].Sub(times[i-1])
		if gap < downloadProgressInterval-time.Millisecond {
			t.Errorf("第 %d 次进度回调间隔 %s 小于上限 %s", i, gap, downloadProgressInterval)
		}
	}
	for i, p := range reports {
		if p.Total != int64(total) {
			t.Errorf("第 %d 次进度 Total = %d, 应为 %d", i, p.Total, total)
		}
		if p.Speed < 0 {
			t.Errorf("第 %d 次进度 Speed = %d, 不应为负", i, p.Speed)
		}
		if i > 0 && p.Written < reports[i-1].Written {
			t.Errorf("进度 Written 倒退: %d -> %d", reports[i-1].Written, p.Written)
		}
	}
}

func TestDownloadTempRemovedOnChecksumMismatch(t *testing.T) {
	stubAptIndex(t, aptIndexWithSHA)
	stubAptInstalledVersion(t, "")
	dir := t.TempDir()
	path := filepath.Join(dir, "pkg.deb")
	if err := os.WriteFile(path, []byte("wrong payload"), 0o644); err != nil {
		t.Fatalf("准备临时文件失败: %v", err)
	}
	oldDownload, oldInstall := downloadAsFunc, installDownloadedFunc
	t.Cleanup(func() { downloadAsFunc, installDownloadedFunc = oldDownload, oldInstall })
	downloadAsFunc = func(ctx context.Context, url, pattern, ua string, progress func(downloadProgress)) (downloaded, error) {
		return downloaded{Path: path, Name: "pkg.deb", FinalURL: url}, nil
	}
	installDownloadedFunc = func(ctx context.Context, o Opts, path, kind string) error {
		t.Error("校验不符时不应安装")
		return nil
	}
	err := aptInstallPoolDeb(context.Background(), Opts{Out: io.Discard}, aptTestRepo())
	if err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("校验不符应报 SHA256 错误, 实际: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("校验不符后临时文件应删除, stat err = %v", err)
	}
}

func TestDownloadProgressPrinterOutput(t *testing.T) {
	var buf bytes.Buffer
	print := downloadProgressPrinter(Opts{Out: &buf})
	if print == nil {
		t.Fatal("有 Out 时应返回进度回调")
	}
	total := int64(499.5 * 1024 * 1024)
	print(downloadProgress{Written: 38 * 1024 * 1024, Total: total, Speed: 912 * 1024})
	want := "已下载 38.0 MB / 499.5 MB (7%) · 912 KB/s\n"
	if buf.String() != want {
		t.Errorf("进度行 = %q, 应为 %q", buf.String(), want)
	}
	if got := formatDownloadProgress(downloadProgress{Written: 2 * 1024, Total: -1, Speed: 1024}); got != "已下载 2.0 KB · 1 KB/s" {
		t.Errorf("无总长度进度行 = %q", got)
	}
	if downloadProgressPrinter(Opts{}) != nil {
		t.Error("没有 Out 时应返回 nil 回调")
	}
}

// handlerRecorder keeps an error from a handler goroutine so the test
// goroutine can assert it, because FailNow must not run in the handler.
type handlerRecorder struct {
	mu  sync.Mutex
	err error
}

func (h *handlerRecorder) set(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	if h.err == nil {
		h.err = err
	}
	h.mu.Unlock()
}

func (h *handlerRecorder) check(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	err := h.err
	h.mu.Unlock()
	if err != nil {
		t.Fatalf("handler 写响应失败: %v", err)
	}
}

// writePartialAndClose writes only the first part of payload and closes the
// connection, leaving the client with an incomplete body.
func writePartialAndClose(w http.ResponseWriter, payload []byte, n int) error {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return fmt.Errorf("响应不支持 Hijack")
	}
	conn, buf, err := hj.Hijack()
	if err != nil {
		return fmt.Errorf("Hijack 失败: %w", err)
	}
	defer conn.Close()
	out := buf.Writer
	if _, err := fmt.Fprintf(out, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", len(payload)); err != nil {
		return fmt.Errorf("写部分响应头失败: %w", err)
	}
	if _, err := out.Write(payload[:n]); err != nil {
		return fmt.Errorf("写部分响应失败: %w", err)
	}
	if err := out.Flush(); err != nil {
		return fmt.Errorf("刷新部分响应失败: %w", err)
	}
	return nil
}

func assertRanges(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("Range 序列长度 = %d, 应为 %d: %q", len(got), len(want), got)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 次 Range = %q, 应为 %q (序列 %q)", i+1, got[i], want[i], got)
		}
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取临时目录失败: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, filepath.Join(dir, e.Name()))
		}
		t.Errorf("失败后临时文件未删除: %v", names)
	}
}
