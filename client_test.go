package discordwebhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fastOptions keeps retry delays tiny so tests run quickly.
func fastOptions() ClientOptions {
	return ClientOptions{
		MaxRetries:      3,
		RateLimitBuffer: time.Millisecond,
		DefaultWait:     time.Millisecond,
		MaxBackoff:      5 * time.Millisecond,
		HTTPTimeout:     5 * time.Second,
	}
}

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := NewWithOptions(srv.URL+"/api/webhooks/1/token", fastOptions())
	t.Cleanup(c.Close)
	return c
}

func closeBody(t *testing.T, resp *http.Response) {
	t.Helper()
	if resp != nil {
		_ = resp.Body.Close()
	}
}

func TestSendContent(t *testing.T) {
	var got Message
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/webhooks/1/token" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("wait") != "true" {
			t.Errorf("wait query missing: %s", r.URL.RawQuery)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type = %q", ct)
		}
		if ua := r.Header.Get("User-Agent"); ua != DefaultUserAgent {
			t.Errorf("user-agent = %q", ua)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		_, _ = io.WriteString(w, `{"id":"123"}`)
	})

	resp, err := c.SendContent("hello")
	if err != nil {
		t.Fatalf("SendContent: %v", err)
	}
	closeBody(t, resp)
	if got.Content != "hello" {
		t.Errorf("content = %q, want hello", got.Content)
	}
	if s := c.Stats(); s.TotalSent != 1 || s.TotalFailed != 0 {
		t.Errorf("stats = %+v", s)
	}
}

func TestThreadIDIsQueryParam(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("thread_id"); got != "42" {
			t.Errorf("thread_id = %q, want 42", got)
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "thread_id") {
			t.Errorf("thread_id leaked into JSON body: %s", body)
		}
		w.WriteHeader(http.StatusOK)
	})
	resp, err := c.Send(&Message{Content: "x", ThreadID: "42"})
	if err != nil {
		t.Fatal(err)
	}
	closeBody(t, resp)
}

func TestRetryOn429(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"retry_after":0.01,"global":false}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	start := time.Now()
	resp, err := c.SendContent("x")
	if err != nil {
		t.Fatalf("SendContent: %v", err)
	}
	closeBody(t, resp)
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2", calls.Load())
	}
	if elapsed := time.Since(start); elapsed < 10*time.Millisecond {
		t.Errorf("retry_after not honored: elapsed %v", elapsed)
	}
	if s := c.Stats(); s.TotalRateLimited != 1 || s.TotalSent != 1 {
		t.Errorf("stats = %+v", s)
	}
}

func TestRetriesExhaustedOn5xx(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "boom", http.StatusBadGateway)
	})

	_, err := c.SendContent("x")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway {
		t.Fatalf("err = %v, want APIError 502", err)
	}
	if want := int32(fastOptions().MaxRetries + 1); calls.Load() != want {
		t.Errorf("calls = %d, want %d", calls.Load(), want)
	}
	if s := c.Stats(); s.TotalFailed != 1 || s.TotalSent != 0 {
		t.Errorf("stats = %+v", s)
	}
}

func TestClientErrorNotRetried(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"message":"Cannot send an empty message","code":50006}`)
	})

	_, err := c.Send(&Message{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("err = %v, want APIError 400", err)
	}
	if !strings.Contains(apiErr.Error(), "50006") {
		t.Errorf("error message lacks body: %v", apiErr)
	}
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want 1", calls.Load())
	}
}

func TestNegativeMaxRetriesDisablesRetries(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	opts := fastOptions()
	opts.MaxRetries = -1
	c := NewWithOptions(srv.URL, opts)
	defer c.Close()

	if _, err := c.SendContent("x"); err == nil {
		t.Fatal("expected error")
	}
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want 1", calls.Load())
	}
}

func TestProactiveRateLimitWait(t *testing.T) {
	var (
		mu    sync.Mutex
		times []time.Time
	)
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset-After", "0.05")
		w.WriteHeader(http.StatusOK)
	})

	for i := 0; i < 2; i++ {
		resp, err := c.SendContent("x")
		if err != nil {
			t.Fatal(err)
		}
		closeBody(t, resp)
	}
	mu.Lock()
	defer mu.Unlock()
	if gap := times[1].Sub(times[0]); gap < 40*time.Millisecond {
		t.Errorf("second request sent after %v, expected to wait for bucket reset", gap)
	}
}

// readMultipart parses a multipart request into its payload and files.
func readMultipart(t *testing.T, r *http.Request) (payload map[string]any, files map[string]string) {
	t.Helper()
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("content-type: %v", err)
	}
	files = map[string]string{}
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return payload, files
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		data, _ := io.ReadAll(p)
		if p.FormName() == "payload_json" {
			if err := json.Unmarshal(data, &payload); err != nil {
				t.Fatalf("payload_json: %v", err)
			}
			continue
		}
		files[p.FormName()+":"+p.FileName()] = string(data)
	}
}

func TestMultipartRetryResendsFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.csv")
	if err := os.WriteFile(path, []byte("a,b\n1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileAtt, err := NewAttachmentFromFileWithDescription(path, "csv")
	if err != nil {
		t.Fatal(err)
	}
	// A non-seekable reader must also survive retries.
	pipeAtt := NewAttachmentFromReader("pipe.txt", io.MultiReader(strings.NewReader("streamed")))

	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		payload, files := readMultipart(t, r)
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if payload["content"] != "files" {
			t.Errorf("payload = %v", payload)
		}
		atts, _ := payload["attachments"].([]any)
		if len(atts) != 3 {
			t.Fatalf("attachments meta = %v", payload["attachments"])
		}
		if first := atts[0].(map[string]any); first["id"] != "0" || first["description"] != "csv" {
			t.Errorf("first attachment meta = %v", first)
		}
		if kept := atts[2].(map[string]any); kept["id"] != "999" {
			t.Errorf("kept attachment meta = %v", kept)
		}
		want := map[string]string{
			"files[0]:data.csv": "a,b\n1,2\n",
			"files[1]:pipe.txt": "streamed",
		}
		for k, v := range want {
			if files[k] != v {
				t.Errorf("file %s = %q, want %q (all: %v)", k, files[k], v, files)
			}
		}
		w.WriteHeader(http.StatusOK)
	})

	resp, err := c.Send(&Message{
		Content:     "files",
		Attachments: []*Attachment{fileAtt, pipeAtt, {ID: "999"}, nil},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	closeBody(t, resp)
	if calls.Load() != 2 {
		t.Errorf("calls = %d, want 2", calls.Load())
	}
	// The library-owned file must be closed after sending.
	if _, err := fileAtt.reader.(*os.File).Stat(); err == nil {
		t.Error("file was not closed after send")
	}
}

func TestEditDeleteGet(t *testing.T) {
	type call struct{ method, path, query string }
	var (
		mu    sync.Mutex
		calls []call
	)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.RawQuery})
		mu.Unlock()
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, `{"id":"123"}`)
	})

	resp, err := c.Edit("123", &Message{Content: "edited", ThreadID: "7"})
	if err != nil {
		t.Fatal(err)
	}
	closeBody(t, resp)
	resp, err = c.Get("123")
	if err != nil {
		t.Fatal(err)
	}
	closeBody(t, resp)
	resp, err = c.Delete("123")
	if err != nil {
		t.Fatal(err)
	}
	closeBody(t, resp)

	want := []call{
		{http.MethodPatch, "/api/webhooks/1/token/messages/123", "thread_id=7"},
		{http.MethodGet, "/api/webhooks/1/token/messages/123", ""},
		{http.MethodDelete, "/api/webhooks/1/token/messages/123", ""},
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != len(want) {
		t.Fatalf("calls = %v", calls)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Errorf("call %d = %+v, want %+v", i, calls[i], want[i])
		}
	}
}

func TestInvalidMessageID(t *testing.T) {
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) {
		t.Error("no request expected")
	})
	for _, id := range []string{"", "../../users/@me", "12a"} {
		if _, err := c.Delete(id); !errors.Is(err, ErrInvalidMessageID) {
			t.Errorf("Delete(%q) err = %v", id, err)
		}
		if _, err := c.Edit(id, &Message{}); !errors.Is(err, ErrInvalidMessageID) {
			t.Errorf("Edit(%q) err = %v", id, err)
		}
	}
	if _, err := c.Edit("1", nil); !errors.Is(err, ErrNilMessage) {
		t.Errorf("Edit(nil) err = %v", err)
	}
}

func TestSendAfterClose(t *testing.T) {
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) {})
	c.Close()
	c.Close() // idempotent
	if _, err := c.SendContent("x"); !errors.Is(err, ErrClientClosed) {
		t.Fatalf("err = %v, want ErrClientClosed", err)
	}
}

func TestSendNil(t *testing.T) {
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) {})
	if _, err := c.Send(nil); !errors.Is(err, ErrNilMessage) {
		t.Fatalf("err = %v, want ErrNilMessage", err)
	}
}

func TestCloseDrainsQueueConcurrently(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()
	opts := fastOptions()
	opts.QueueBuffer = 2
	c := NewWithOptions(srv.URL, opts)

	var (
		wg        sync.WaitGroup
		delivered atomic.Int32
	)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := <-c.SendAsync(&Message{Content: "x"})
			if r.Err == nil {
				delivered.Add(1)
				_ = r.Resp.Body.Close()
			} else if !errors.Is(r.Err, ErrClientClosed) {
				t.Errorf("unexpected error: %v", r.Err)
			}
		}()
	}
	c.Close() // must not panic with concurrent SendAsync
	wg.Wait()

	if delivered.Load() != calls.Load() {
		t.Errorf("delivered %d, server saw %d", delivered.Load(), calls.Load())
	}
}

func TestSendBatchPreservesOrder(t *testing.T) {
	var (
		mu  sync.Mutex
		got []string
	)
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var m Message
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got = append(got, m.Content)
		mu.Unlock()
		if m.Content == "bad" {
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	errs := c.SendBatch([]*Message{{Content: "a"}, {Content: "bad"}, {Content: "c"}})
	if errs[0] != nil || errs[1] == nil || errs[2] != nil {
		t.Errorf("errs = %v", errs)
	}
	if strings.Join(got, ",") != "a,bad,c" {
		t.Errorf("order = %v", got)
	}
}

func TestSendContextCanceled(t *testing.T) {
	release := make(chan struct{})
	c := newTestClient(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := c.SendContext(ctx, &Message{Content: "x"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestSendContextSkipsCanceledQueuedItem(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.SendContext(ctx, &Message{Content: "x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	c.Close()
	if calls.Load() != 0 {
		t.Errorf("canceled message was sent")
	}
}

func TestInvalidURLs(t *testing.T) {
	c := New("not a url")
	defer c.Close()
	if _, err := c.SendContent("x"); err == nil || !strings.Contains(err.Error(), "invalid webhook URL") {
		t.Errorf("err = %v", err)
	}
	if _, err := c.Get("1"); err == nil {
		t.Error("expected error from Get")
	}

	opts := DefaultClientOptions()
	opts.ProxyURL = "://bad"
	c2 := NewWithOptions("https://discord.com/api/webhooks/1/t", opts)
	defer c2.Close()
	if _, err := c2.SendContent("x"); err == nil || !strings.Contains(err.Error(), "invalid proxy URL") {
		t.Errorf("err = %v", err)
	}
}

func TestEndpointKeepsExistingQuery(t *testing.T) {
	c := New("https://discord.com/api/webhooks/1/t/?thread_id=5")
	defer c.Close()
	got := c.endpoint("/messages/9", "", true)
	want := "https://discord.com/api/webhooks/1/t/messages/9?thread_id=5&wait=true"
	if got != want {
		t.Errorf("endpoint = %s, want %s", got, want)
	}
}

func TestBackoff(t *testing.T) {
	c := &Client{opts: ClientOptions{DefaultWait: time.Second, MaxBackoff: 5 * time.Second}}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second}
	for attempt, w := range want {
		if got := c.backoff(attempt); got != w {
			t.Errorf("backoff(%d) = %v, want %v", attempt, got, w)
		}
	}
}

func TestRetryAfterFallbacks(t *testing.T) {
	c := &Client{opts: ClientOptions{DefaultWait: 3 * time.Second}}
	h := http.Header{}
	if got := c.retryAfter(h, []byte(`{"retry_after":1.5}`)); got != 1500*time.Millisecond {
		t.Errorf("json: %v", got)
	}
	h.Set("Retry-After", "2")
	if got := c.retryAfter(h, []byte("nope")); got != 2*time.Second {
		t.Errorf("header: %v", got)
	}
	if got := c.retryAfter(http.Header{}, nil); got != 3*time.Second {
		t.Errorf("default: %v", got)
	}
}
