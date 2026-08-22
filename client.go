package discordwebhook

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Client sends messages to a single Discord webhook URL.
// It has an internal queue with a background worker that handles rate limiting,
// retries, and proxy support automatically.
type Client struct {
	httpClient *http.Client
	url        string
	opts       ClientOptions
	rl         rateLimitState

	itemCh chan *sendItem
	wg     sync.WaitGroup
	closed atomic.Bool
	depth  atomic.Int64

	statsMu sync.Mutex
	stats   ClientStats
}

// ClientOptions configures a Client.
type ClientOptions struct {
	// MaxRetries is the maximum retry count on 429 or 5xx responses.
	MaxRetries int

	// RateLimitBuffer is extra wait time after a rate limit reset.
	RateLimitBuffer time.Duration

	// DefaultWait is the fallback sleep when Discord gives no retry_after.
	DefaultWait time.Duration

	// HTTPTimeout is the per-request timeout.
	HTTPTimeout time.Duration

	// QueueBuffer is the size of the internal send queue.
	// Default: 100
	QueueBuffer int

	// ProxyURL routes requests through a proxy (http/https/socks5).
	ProxyURL string

	// UserAgent sent with every request.
	UserAgent string
}

// DefaultClientOptions returns sensible defaults.
func DefaultClientOptions() ClientOptions {
	return ClientOptions{
		MaxRetries:      5,
		RateLimitBuffer: 200 * time.Millisecond,
		DefaultWait:     1 * time.Second,
		HTTPTimeout:     15 * time.Second,
		QueueBuffer:     100,
		UserAgent:       "discord-webhook-go/1.0",
	}
}

// ClientStats holds statistics about the client.
type ClientStats struct {
	TotalSent        int64
	TotalFailed      int64
	TotalRateLimited int64
	QueueDepth       int64
}

// SendResult is the result of an async send.
type SendResult struct {
	Resp *http.Response
	Err  error
}

// sendItem is a single queued message paired with its result channel.
type sendItem struct {
	msg    *Message
	result chan SendResult
}

// New creates a Client with default options.
func New(webhookURL string) *Client {
	return NewWithOptions(webhookURL, DefaultClientOptions())
}

// NewWithOptions creates a Client with custom options.
// A background worker goroutine is started immediately to process the send queue.
func NewWithOptions(webhookURL string, opts ClientOptions) *Client {
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 5
	}
	if opts.RateLimitBuffer <= 0 {
		opts.RateLimitBuffer = 200 * time.Millisecond
	}
	if opts.DefaultWait <= 0 {
		opts.DefaultWait = 1 * time.Second
	}
	if opts.HTTPTimeout <= 0 {
		opts.HTTPTimeout = 15 * time.Second
	}
	if opts.QueueBuffer <= 0 {
		opts.QueueBuffer = 100
	}
	if opts.UserAgent == "" {
		opts.UserAgent = "discord-webhook-go/1.0"
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 10
	transport.IdleConnTimeout = 90 * time.Second

	if opts.ProxyURL != "" {
		if proxyURL, err := url.Parse(opts.ProxyURL); err == nil {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	c := &Client{
		httpClient: &http.Client{Transport: transport, Timeout: opts.HTTPTimeout},
		url:        webhookURL,
		opts:       opts,
		itemCh:     make(chan *sendItem, opts.QueueBuffer),
	}

	c.wg.Add(1)
	go c.worker()

	return c
}

// ── Public API: Send ─────────────────────────────────────────

// Send queues a message and blocks until it is sent (or fails after retries).
// Rate limits and retries are handled automatically by the internal worker.
func (c *Client) Send(msg *Message) (*http.Response, error) {
	r := <-c.SendAsync(msg)
	return r.Resp, r.Err
}

// SendAsync queues a message and returns immediately with a result channel.
// The channel receives exactly one SendResult when the message is sent (or fails).
// This is the non-blocking variant — use it for high-volume sending.
func (c *Client) SendAsync(msg *Message) <-chan SendResult {
	ch := make(chan SendResult, 1)
	if c.closed.Load() {
		ch <- SendResult{Err: errors.New("client is closed")}
		return ch
	}

	item := &sendItem{msg: msg, result: ch}
	c.depth.Add(1)
	c.itemCh <- item
	return ch
}

// SendContent sends a simple text message (blocks until sent).
func (c *Client) SendContent(content string) (*http.Response, error) {
	return c.Send(&Message{Content: content})
}

// SendEmbed sends a single embed (blocks until sent).
func (c *Client) SendEmbed(embed *Embed) (*http.Response, error) {
	return c.Send(&Message{Embeds: []*Embed{embed}})
}

// SendBatch sends multiple messages and waits for all to complete.
// Returns a slice of errors (nil for successful sends).
func (c *Client) SendBatch(msgs []*Message) []error {
	errs := make([]error, len(msgs))
	var wg sync.WaitGroup
	for i, msg := range msgs {
		wg.Add(1)
		go func(idx int, m *Message) {
			defer wg.Done()
			r := <-c.SendAsync(m)
			errs[idx] = r.Err
		}(i, msg)
	}
	wg.Wait()
	return errs
}

// ── Public API: Edit / Delete / Get ──────────────────────────
// These bypass the queue and go directly to Discord.

// Edit edits a previously sent message by its ID.
func (c *Client) Edit(messageID string, msg *Message) (*http.Response, error) {
	if messageID == "" {
		return nil, errors.New("messageID is required")
	}
	return c.doWithRetries(c.url+"/messages/"+messageID, http.MethodPatch, msg)
}

// Delete deletes a previously sent message by its ID.
func (c *Client) Delete(messageID string) (*http.Response, error) {
	if messageID == "" {
		return nil, errors.New("messageID is required")
	}
	return c.doWithRetries(c.url+"/messages/"+messageID, http.MethodDelete, nil)
}

// Get retrieves a previously sent message by its ID.
func (c *Client) Get(messageID string) (*http.Response, error) {
	if messageID == "" {
		return nil, errors.New("messageID is required")
	}
	return c.doWithRetries(c.url+"/messages/"+messageID, http.MethodGet, nil)
}

// ── Public API: lifecycle ────────────────────────────────────

// Close stops the background worker after processing all pending messages.
func (c *Client) Close() {
	if c.closed.Swap(true) {
		return
	}
	close(c.itemCh)
	c.wg.Wait()
}

// Stats returns current client statistics.
func (c *Client) Stats() ClientStats {
	c.statsMu.Lock()
	defer c.statsMu.Unlock()
	s := c.stats
	s.QueueDepth = c.depth.Load()
	return s
}

// ── Internal: worker ─────────────────────────────────────────

// worker is the background goroutine that reads from the send queue and
// processes each item sequentially. It exits when the channel is closed
// by Close.
func (c *Client) worker() {
	defer c.wg.Done()
	for item := range c.itemCh {
		c.depth.Add(-1)
		c.process(item)
	}
}

// process sends a single queued item through the retry loop, updates stats,
// and delivers the result on the item's result channel.
func (c *Client) process(item *sendItem) {
	resp, err := c.doWithRetries(c.url+"?wait=true", http.MethodPost, item.msg)

	if err != nil {
		c.statsMu.Lock()
		c.stats.TotalFailed++
		c.statsMu.Unlock()
		item.result <- SendResult{Err: err}
		return
	}

	if resp.StatusCode == 429 {
		c.statsMu.Lock()
		c.stats.TotalRateLimited++
		c.statsMu.Unlock()
	}

	c.statsMu.Lock()
	c.stats.TotalSent++
	c.statsMu.Unlock()

	item.result <- SendResult{Resp: resp}
}

// ── Internal: retry loop ─────────────────────────────────────

// doWithRetries executes an HTTP request up to MaxRetries times. It sleeps
// proactively when rate limited (based on X-RateLimit-* headers), retries
// on 429 and 5xx responses, and returns the first successful response.
func (c *Client) doWithRetries(reqURL, method string, msg *Message) (*http.Response, error) {
	var lastErr error
	var lastStatus int

	for attempt := 0; attempt <= c.opts.MaxRetries; attempt++ {
		c.rl.waitIfNeeded(c.opts.RateLimitBuffer)

		resp, err := c.doRequest(reqURL, method, msg)
		if err != nil {
			lastErr = err
			c.rl.sleep(c.opts.DefaultWait)
			continue
		}

		c.rl.update(resp.Header)

		if resp.StatusCode == 429 {
			lastStatus = resp.StatusCode
			retryAfter := c.parseRetryAfter(resp)
			resp.Body.Close()
			c.rl.sleep(retryAfter + c.opts.RateLimitBuffer/2)
			continue
		}

		if resp.StatusCode >= 500 {
			lastStatus = resp.StatusCode
			resp.Body.Close()
			c.rl.sleep(c.opts.DefaultWait)
			continue
		}

		return resp, nil
	}

	if lastErr != nil {
		return nil, fmt.Errorf("after %d retries: %w", c.opts.MaxRetries, lastErr)
	}
	return nil, fmt.Errorf("after %d retries, last status: %d", c.opts.MaxRetries, lastStatus)
}

// ── Internal: HTTP requests ──────────────────────────────────

// doRequest dispatches to doMultipart when the message has file attachments,
// or doJSON otherwise.
func (c *Client) doRequest(reqURL, method string, msg *Message) (*http.Response, error) {
	if msg != nil && msg.hasFiles() {
		return c.doMultipart(reqURL, method, msg)
	}
	return c.doJSON(reqURL, method, msg)
}

// doJSON sends a request with a JSON body. If msg is nil the body is empty
// (used for DELETE and GET).
func (c *Client) doJSON(reqURL, method string, msg *Message) (*http.Response, error) {
	var body io.Reader
	if msg != nil {
		data, err := json.Marshal(msg)
		if err != nil {
			return nil, fmt.Errorf("marshaling message: %w", err)
		}
		body = strings.NewReader(string(data))
	}

	req, err := http.NewRequest(method, reqURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", c.opts.UserAgent)
	return c.httpClient.Do(req)
}

// doMultipart sends a request using multipart/form-data encoding. The
// "payload_json" part contains the serialized message (with attachment
// metadata), and each file is streamed as a separate part named
// "files[n]". A pipe is used so that the body is streamed without
// buffering the entire multipart payload in memory.
func (c *Client) doMultipart(reqURL, method string, msg *Message) (*http.Response, error) {
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)

	go func() {
		defer pw.Close()

		// attMeta is the JSON metadata for each file attachment, sent
		// inside the payload_json part to map file indices to filenames
		// and descriptions.
		type attMeta struct {
			ID          string `json:"id"`
			Filename    string `json:"filename"`
			Description string `json:"description,omitempty"`
		}

		var metas []attMeta
		fileIdx := 0
		for _, att := range msg.Attachments {
			if att.reader == nil {
				continue
			}
			metas = append(metas, attMeta{
				ID:          strconv.Itoa(fileIdx),
				Filename:    att.Filename,
				Description: att.Description,
			})
			fileIdx++
		}

		msgCopy := *msg
		msgCopy.Attachments = nil

		rawData, err := json.Marshal(msgCopy)
		if err != nil {
			pw.CloseWithError(err)
			return
		}

		if len(metas) > 0 {
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(rawData, &raw); err != nil {
				pw.CloseWithError(err)
				return
			}
			metaBytes, _ := json.Marshal(metas)
			raw["attachments"] = metaBytes
			rawData, _ = json.Marshal(raw)
		}

		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="payload_json"`)
		h.Set("Content-Type", "application/json")
		part, err := writer.CreatePart(h)
		if err != nil {
			pw.CloseWithError(err)
			return
		}
		if _, err := part.Write(rawData); err != nil {
			pw.CloseWithError(err)
			return
		}

		fileIdx = 0
		for _, att := range msg.Attachments {
			if att.reader == nil {
				continue
			}

			if att.shouldClose {
				if closer, ok := att.reader.(io.Closer); ok {
					defer closer.Close()
				}
			}

			fieldName := "files[" + strconv.Itoa(fileIdx) + "]"
			part, err := writer.CreateFormFile(fieldName, att.Filename)
			if err != nil {
				pw.CloseWithError(err)
				return
			}
			if _, err := io.Copy(part, att.reader); err != nil {
				pw.CloseWithError(err)
				return
			}
			fileIdx++
		}

		writer.Close()
	}()

	req, err := http.NewRequest(method, reqURL, pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("User-Agent", c.opts.UserAgent)
	return c.httpClient.Do(req)
}

// parseRetryAfter reads the JSON body of a 429 response and extracts the
// "retry_after" field (in seconds). If the body cannot be parsed or the
// value is non-positive, DefaultWait is returned instead.
func (c *Client) parseRetryAfter(resp *http.Response) time.Duration {
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return c.opts.DefaultWait
	}

	var rlBody struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if err := json.Unmarshal(body, &rlBody); err != nil {
		return c.opts.DefaultWait
	}
	if rlBody.RetryAfter <= 0 {
		return c.opts.DefaultWait
	}
	return time.Duration(rlBody.RetryAfter * float64(time.Second))
}

// ── Attachment ───────────────────────────────────────────────

// Attachment represents a file attached to a message.
type Attachment struct {
	// ID is used when editing to identify existing attachments to keep.
	ID string `json:"id,omitempty"`

	// Filename is the file name shown in Discord.
	Filename string `json:"filename,omitempty"`

	// Description is optional alt text.
	Description string `json:"description,omitempty"`

	// reader provides the file content. It is unexported so it is not
	// included in JSON serialization.
	reader io.Reader

	// shouldClose indicates whether the library should close reader
	// after the upload completes.
	shouldClose bool
}

// NewAttachmentFromBytes creates an attachment from a byte slice.
func NewAttachmentFromBytes(filename string, data []byte) *Attachment {
	return &Attachment{
		Filename:    filename,
		reader:      strings.NewReader(string(data)),
		shouldClose: false,
	}
}

// NewAttachmentFromReader creates an attachment from an io.Reader.
// The reader is NOT closed by the library.
func NewAttachmentFromReader(filename string, r io.Reader) *Attachment {
	return &Attachment{
		Filename:    filename,
		reader:      r,
		shouldClose: false,
	}
}

// NewAttachmentFromFile creates an attachment from a file path.
// The file is opened and closed automatically.
func NewAttachmentFromFile(path string) (*Attachment, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file %q: %w", path, err)
	}
	return &Attachment{
		Filename:    filepath.Base(path),
		reader:      f,
		shouldClose: true,
	}, nil
}

// NewAttachmentFromFileWithDescription creates an attachment from a file path with alt text.
func NewAttachmentFromFileWithDescription(path, description string) (*Attachment, error) {
	att, err := NewAttachmentFromFile(path)
	if err != nil {
		return nil, err
	}
	att.Description = description
	return att, nil
}
