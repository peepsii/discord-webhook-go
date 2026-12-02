package discordwebhook

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultUserAgent is the User-Agent header sent when ClientOptions.UserAgent
// is empty.
const DefaultUserAgent = "discord-webhook-go/1.0"

var (
	// ErrClientClosed is returned when sending on a Client after Close.
	ErrClientClosed = errors.New("discordwebhook: client is closed")

	// ErrNilMessage is returned when a nil *Message is sent.
	ErrNilMessage = errors.New("discordwebhook: message is nil")

	// ErrInvalidMessageID is returned by Edit, Delete and Get when the
	// message ID is not a Discord snowflake (a non-empty string of digits).
	ErrInvalidMessageID = errors.New("discordwebhook: invalid message ID")
)

// Client sends messages to a single Discord webhook URL.
// It has an internal queue with a background worker that handles rate limiting,
// retries, and proxy support automatically.
//
// A Client is safe for concurrent use by multiple goroutines.
type Client struct {
	httpClient *http.Client
	baseURL    *url.URL
	opts       ClientOptions
	initErr    error
	rl         rateLimitState

	mu     sync.RWMutex // guards closed and sends on queue
	closed bool
	queue  chan *sendItem
	done   chan struct{}

	depth       atomic.Int64
	sent        atomic.Int64
	failed      atomic.Int64
	rateLimited atomic.Int64
}

// ClientOptions configures a Client. Zero values are replaced by the
// defaults from DefaultClientOptions.
type ClientOptions struct {
	// MaxRetries is the maximum retry count on 429, 5xx or network errors.
	// Zero uses the default (5); a negative value disables retries.
	MaxRetries int

	// RateLimitBuffer is extra wait time after a rate limit reset.
	RateLimitBuffer time.Duration

	// DefaultWait is the base backoff when Discord gives no retry_after.
	// It doubles on each retry, up to MaxBackoff.
	DefaultWait time.Duration

	// MaxBackoff caps the exponential backoff between retries.
	MaxBackoff time.Duration

	// HTTPTimeout is the per-request timeout.
	HTTPTimeout time.Duration

	// QueueBuffer is the size of the internal send queue.
	QueueBuffer int

	// ProxyURL routes requests through a proxy (http/https/socks5).
	// An invalid URL makes every request fail with a descriptive error.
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
		MaxBackoff:      30 * time.Second,
		HTTPTimeout:     15 * time.Second,
		QueueBuffer:     100,
		UserAgent:       DefaultUserAgent,
	}
}

// withDefaults fills zero-valued options with their defaults.
func (o ClientOptions) withDefaults() ClientOptions {
	d := DefaultClientOptions()
	switch {
	case o.MaxRetries == 0:
		o.MaxRetries = d.MaxRetries
	case o.MaxRetries < 0:
		o.MaxRetries = 0
	}
	if o.RateLimitBuffer <= 0 {
		o.RateLimitBuffer = d.RateLimitBuffer
	}
	if o.DefaultWait <= 0 {
		o.DefaultWait = d.DefaultWait
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = d.MaxBackoff
	}
	if o.HTTPTimeout <= 0 {
		o.HTTPTimeout = d.HTTPTimeout
	}
	if o.QueueBuffer <= 0 {
		o.QueueBuffer = d.QueueBuffer
	}
	if o.UserAgent == "" {
		o.UserAgent = d.UserAgent
	}
	return o
}

// ClientStats holds statistics about the client.
type ClientStats struct {
	// TotalSent counts messages delivered successfully.
	TotalSent int64
	// TotalFailed counts messages that could not be delivered.
	TotalFailed int64
	// TotalRateLimited counts 429 responses received (including retried ones).
	TotalRateLimited int64
	// QueueDepth is the number of messages waiting in the queue.
	QueueDepth int64
}

// SendResult is the result of an async send.
//
// When Err is nil, the caller owns Resp and must close Resp.Body.
type SendResult struct {
	Resp *http.Response
	Err  error
}

// sendItem is a single queued message paired with its result channel.
type sendItem struct {
	ctx    context.Context
	msg    *Message
	result chan SendResult
}

// New creates a Client with default options.
func New(webhookURL string) *Client {
	return NewWithOptions(webhookURL, DefaultClientOptions())
}

// NewWithOptions creates a Client with custom options.
// A background worker goroutine is started immediately to process the send
// queue; call Close to stop it.
//
// If webhookURL or opts.ProxyURL is invalid, the Client is still returned but
// every request fails with the corresponding error.
func NewWithOptions(webhookURL string, opts ClientOptions) *Client {
	opts = opts.withDefaults()

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 10
	transport.IdleConnTimeout = 90 * time.Second

	c := &Client{
		httpClient: &http.Client{Transport: transport, Timeout: opts.HTTPTimeout},
		opts:       opts,
		queue:      make(chan *sendItem, opts.QueueBuffer),
		done:       make(chan struct{}),
	}

	base, err := parseWebhookURL(webhookURL)
	if err != nil {
		c.initErr = err
	}
	c.baseURL = base

	if opts.ProxyURL != "" && c.initErr == nil {
		proxyURL, err := url.Parse(opts.ProxyURL)
		if err != nil {
			c.initErr = fmt.Errorf("discordwebhook: invalid proxy URL: %w", err)
		} else {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}

	go c.worker()
	return c
}

// parseWebhookURL validates that raw is an absolute http(s) URL.
func parseWebhookURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("discordwebhook: invalid webhook URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("discordwebhook: invalid webhook URL %q: must be an absolute http(s) URL", raw)
	}
	return u, nil
}

// ── Public API: Send ─────────────────────────────────────────

// Send queues a message and blocks until it is sent (or fails after retries).
// Rate limits and retries are handled automatically by the internal worker.
//
// On success the caller must close the response body.
func (c *Client) Send(msg *Message) (*http.Response, error) {
	return c.SendContext(context.Background(), msg)
}

// SendContext is like Send but gives up when ctx is done. A message whose
// context is canceled while still in the queue is skipped by the worker.
func (c *Client) SendContext(ctx context.Context, msg *Message) (*http.Response, error) {
	ch := c.enqueue(ctx, msg)
	select {
	case r := <-ch:
		return r.Resp, r.Err
	case <-ctx.Done():
		// The worker always delivers exactly one result; make sure a
		// late successful response does not leak its connection.
		go func() {
			if r := <-ch; r.Resp != nil {
				drainAndClose(r.Resp.Body)
			}
		}()
		return nil, ctx.Err()
	}
}

// SendAsync queues a message and returns a result channel.
// The channel receives exactly one SendResult when the message is sent (or
// fails). SendAsync only blocks when the queue is full.
func (c *Client) SendAsync(msg *Message) <-chan SendResult {
	return c.enqueue(context.Background(), msg)
}

// SendContent sends a simple text message (blocks until sent).
func (c *Client) SendContent(content string) (*http.Response, error) {
	return c.Send(&Message{Content: content})
}

// SendEmbed sends a single embed (blocks until sent).
func (c *Client) SendEmbed(embed *Embed) (*http.Response, error) {
	return c.Send(&Message{Embeds: []*Embed{embed}})
}

// SendBatch sends multiple messages in order and waits for all to complete.
// It returns one error per message (nil for successful sends). Response
// bodies are closed automatically.
func (c *Client) SendBatch(msgs []*Message) []error {
	chans := make([]<-chan SendResult, len(msgs))
	for i, msg := range msgs {
		chans[i] = c.SendAsync(msg)
	}
	errs := make([]error, len(msgs))
	for i, ch := range chans {
		r := <-ch
		errs[i] = r.Err
		if r.Resp != nil {
			drainAndClose(r.Resp.Body)
		}
	}
	return errs
}

// enqueue pushes msg onto the worker queue and returns its result channel.
func (c *Client) enqueue(ctx context.Context, msg *Message) <-chan SendResult {
	ch := make(chan SendResult, 1)
	fail := func(err error) <-chan SendResult {
		msg.closeFiles()
		c.failed.Add(1)
		ch <- SendResult{Err: err}
		return ch
	}

	if msg == nil {
		return fail(ErrNilMessage)
	}
	if c.initErr != nil {
		return fail(c.initErr)
	}

	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed {
		return fail(ErrClientClosed)
	}

	c.depth.Add(1)
	select {
	case c.queue <- &sendItem{ctx: ctx, msg: msg, result: ch}:
		return ch
	case <-ctx.Done():
		c.depth.Add(-1)
		return fail(ctx.Err())
	}
}

// ── Public API: Edit / Delete / Get ──────────────────────────
// These bypass the queue and go directly to Discord, but still share the
// client's rate limit state.

// Edit edits a previously sent message by its ID.
func (c *Client) Edit(messageID string, msg *Message) (*http.Response, error) {
	return c.EditContext(context.Background(), messageID, msg)
}

// EditContext is like Edit with a context.
func (c *Client) EditContext(ctx context.Context, messageID string, msg *Message) (*http.Response, error) {
	if msg == nil {
		return nil, ErrNilMessage
	}
	if err := validateMessageID(messageID); err != nil {
		msg.closeFiles()
		return nil, err
	}
	return c.execute(ctx, http.MethodPatch, c.endpoint("/messages/"+messageID, msg.ThreadID, false), msg)
}

// Delete deletes a previously sent message by its ID.
func (c *Client) Delete(messageID string) (*http.Response, error) {
	return c.DeleteContext(context.Background(), messageID)
}

// DeleteContext is like Delete with a context.
func (c *Client) DeleteContext(ctx context.Context, messageID string) (*http.Response, error) {
	if err := validateMessageID(messageID); err != nil {
		return nil, err
	}
	return c.execute(ctx, http.MethodDelete, c.endpoint("/messages/"+messageID, "", false), nil)
}

// Get retrieves a previously sent message by its ID.
func (c *Client) Get(messageID string) (*http.Response, error) {
	return c.GetContext(context.Background(), messageID)
}

// GetContext is like Get with a context.
func (c *Client) GetContext(ctx context.Context, messageID string) (*http.Response, error) {
	if err := validateMessageID(messageID); err != nil {
		return nil, err
	}
	return c.execute(ctx, http.MethodGet, c.endpoint("/messages/"+messageID, "", false), nil)
}

// validateMessageID checks that id is a Discord snowflake. This also
// prevents path traversal through user-supplied IDs.
func validateMessageID(id string) error {
	if id == "" {
		return ErrInvalidMessageID
	}
	for i := 0; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return fmt.Errorf("%w: %q", ErrInvalidMessageID, id)
		}
	}
	return nil
}

// ── Public API: lifecycle ────────────────────────────────────

// Close stops accepting new messages and blocks until every queued message
// has been processed. It is safe to call Close multiple times.
func (c *Client) Close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.queue)
	}
	c.mu.Unlock()
	<-c.done
}

// Stats returns current client statistics.
func (c *Client) Stats() ClientStats {
	return ClientStats{
		TotalSent:        c.sent.Load(),
		TotalFailed:      c.failed.Load(),
		TotalRateLimited: c.rateLimited.Load(),
		QueueDepth:       c.depth.Load(),
	}
}

// ── Internal: worker ─────────────────────────────────────────

// worker is the background goroutine that reads from the send queue and
// processes each item sequentially. It exits when the queue is closed by
// Close.
func (c *Client) worker() {
	defer close(c.done)
	for item := range c.queue {
		c.depth.Add(-1)
		c.process(item)
	}
}

// process sends a single queued item through the retry loop, updates stats,
// and delivers the result on the item's result channel.
func (c *Client) process(item *sendItem) {
	var res SendResult
	if err := item.ctx.Err(); err != nil {
		item.msg.closeFiles()
		res.Err = err
	} else {
		res.Resp, res.Err = c.execute(item.ctx, http.MethodPost, c.endpoint("", item.msg.ThreadID, true), item.msg) //nolint:bodyclose // handed to the caller
	}

	if res.Err != nil {
		c.failed.Add(1)
	} else {
		c.sent.Add(1)
	}
	item.result <- res
}

// endpoint builds a request URL from the webhook URL, keeping any query
// parameters already present on it.
func (c *Client) endpoint(path, threadID string, wait bool) string {
	if c.baseURL == nil {
		return ""
	}
	u := *c.baseURL
	u.Path = trimTrailingSlash(u.Path) + path
	u.RawPath = ""
	q := u.Query()
	if wait {
		q.Set("wait", "true")
	}
	if threadID != "" {
		q.Set("thread_id", threadID)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func trimTrailingSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
