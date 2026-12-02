package discordwebhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// maxErrorBody caps how much of an error response body is kept in APIError.
const maxErrorBody = 64 << 10

// APIError is returned when Discord answers with an unexpected status code.
// 4xx responses (except 429) are returned immediately; 429 and 5xx responses
// are retried and an APIError wraps the last one when retries are exhausted.
// Use errors.As to inspect it.
type APIError struct {
	// StatusCode is the HTTP status code returned by Discord.
	StatusCode int
	// Body is the (possibly truncated) response body.
	Body []byte
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if msg := strings.TrimSpace(string(e.Body)); msg != "" {
		return fmt.Sprintf("discordwebhook: unexpected status %d: %s", e.StatusCode, msg)
	}
	return fmt.Sprintf("discordwebhook: unexpected status %d", e.StatusCode)
}

// newAPIError reads (a bounded part of) the response body and closes it.
func newAPIError(resp *http.Response) *APIError {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	drainAndClose(resp.Body)
	return &APIError{StatusCode: resp.StatusCode, Body: body}
}

// drainAndClose discards the rest of a body so the connection can be reused.
func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxErrorBody))
	_ = body.Close()
}

// ── Retry loop ───────────────────────────────────────────────

// execute performs an HTTP request with rate limiting and retries. It sleeps
// proactively when the bucket is exhausted (based on X-RateLimit-* headers),
// retries on 429, 5xx and network errors, and returns the first 2xx response.
// Files owned by msg are closed once the request is done.
func (c *Client) execute(ctx context.Context, method, reqURL string, msg *Message) (*http.Response, error) {
	defer msg.closeFiles()

	if c.initErr != nil {
		return nil, c.initErr
	}

	body, err := newRequestBody(msg)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for attempt := 0; ; attempt++ {
		if err := c.rl.wait(ctx, c.opts.RateLimitBuffer); err != nil {
			return nil, err
		}

		resp, err := c.doRequest(ctx, method, reqURL, body)
		var wait time.Duration
		switch {
		case err != nil:
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			lastErr = err
			wait = c.backoff(attempt)

		case resp.StatusCode == http.StatusTooManyRequests:
			c.rateLimited.Add(1)
			c.rl.update(resp.Header)
			apiErr := newAPIError(resp)
			lastErr = apiErr
			wait = c.retryAfter(resp.Header, apiErr.Body) + c.opts.RateLimitBuffer

		case resp.StatusCode >= 500:
			c.rl.update(resp.Header)
			lastErr = newAPIError(resp)
			wait = c.backoff(attempt)

		case resp.StatusCode < 200 || resp.StatusCode > 299:
			c.rl.update(resp.Header)
			return nil, newAPIError(resp)

		default:
			c.rl.update(resp.Header)
			return resp, nil
		}

		if attempt >= c.opts.MaxRetries {
			break
		}
		if err := sleepCtx(ctx, wait); err != nil {
			return nil, err
		}
	}

	return nil, fmt.Errorf("discordwebhook: giving up after %d attempt(s): %w", c.opts.MaxRetries+1, lastErr)
}

// backoff returns DefaultWait doubled for each attempt, capped at MaxBackoff.
func (c *Client) backoff(attempt int) time.Duration {
	d := c.opts.DefaultWait
	for i := 0; i < attempt && d < c.opts.MaxBackoff; i++ {
		d *= 2
	}
	return min(d, c.opts.MaxBackoff)
}

// retryAfter extracts the wait duration of a 429 response. The JSON
// "retry_after" field (seconds, with sub-second precision) is preferred,
// then the Retry-After header, then DefaultWait.
func (c *Client) retryAfter(h http.Header, body []byte) time.Duration {
	var rl struct {
		RetryAfter float64 `json:"retry_after"`
	}
	if err := json.Unmarshal(body, &rl); err == nil && rl.RetryAfter > 0 {
		return time.Duration(rl.RetryAfter * float64(time.Second))
	}
	if v, err := strconv.ParseFloat(h.Get("Retry-After"), 64); err == nil && v > 0 {
		return time.Duration(v * float64(time.Second))
	}
	return c.opts.DefaultWait
}

// sleepCtx sleeps for d or until ctx is done.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ── Request bodies ───────────────────────────────────────────

// requestBody is a request payload that can be replayed for every retry.
type requestBody struct {
	payload []byte      // JSON message (nil for GET/DELETE)
	files   []*filePart // non-empty for multipart requests
}

// filePart is an attachment whose content can be rewound between retries.
type filePart struct {
	filename string
	r        io.ReadSeeker
	start    int64
}

// newRequestBody serializes msg. Attachment readers that cannot seek are
// buffered in memory so that retries resend the full content.
func newRequestBody(msg *Message) (*requestBody, error) {
	if msg == nil {
		return &requestBody{}, nil
	}

	b := &requestBody{}
	out := *msg
	if msg.hasFiles() {
		out.Attachments = make([]*Attachment, 0, len(msg.Attachments))
		for _, att := range msg.Attachments {
			if att == nil {
				continue
			}
			if att.reader == nil {
				// Existing attachment kept when editing.
				out.Attachments = append(out.Attachments, att)
				continue
			}

			fp, err := newFilePart(att)
			if err != nil {
				return nil, err
			}
			out.Attachments = append(out.Attachments, &Attachment{
				ID:          strconv.Itoa(len(b.files)),
				Filename:    att.Filename,
				Description: att.Description,
			})
			b.files = append(b.files, fp)
		}
	}

	payload, err := json.Marshal(&out)
	if err != nil {
		return nil, fmt.Errorf("discordwebhook: marshaling message: %w", err)
	}
	b.payload = payload
	return b, nil
}

func newFilePart(att *Attachment) (*filePart, error) {
	if rs, ok := att.reader.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			return &filePart{filename: att.Filename, r: rs, start: start}, nil
		}
	}
	data, err := io.ReadAll(att.reader)
	if err != nil {
		return nil, fmt.Errorf("discordwebhook: reading attachment %q: %w", att.Filename, err)
	}
	return &filePart{filename: att.Filename, r: bytes.NewReader(data)}, nil
}

// doRequest sends a single HTTP request.
func (c *Client) doRequest(ctx context.Context, method, reqURL string, body *requestBody) (*http.Response, error) {
	if len(body.files) > 0 {
		return c.doMultipart(ctx, method, reqURL, body)
	}

	var r io.Reader
	if body.payload != nil {
		r = bytes.NewReader(body.payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, r)
	if err != nil {
		return nil, err
	}
	if body.payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", c.opts.UserAgent)
	return c.httpClient.Do(req)
}

// errAttemptDone stops the multipart writer goroutine once a request ends.
var errAttemptDone = errors.New("request finished")

// doMultipart sends a multipart/form-data request. The "payload_json" part
// holds the serialized message (with attachment metadata), and each file is
// streamed as a part named "files[n]" through a pipe, so the whole payload
// is never buffered in memory.
func (c *Client) doMultipart(ctx context.Context, method, reqURL string, body *requestBody) (*http.Response, error) {
	for _, f := range body.files {
		if _, err := f.r.Seek(f.start, io.SeekStart); err != nil {
			return nil, fmt.Errorf("discordwebhook: rewinding attachment %q: %w", f.filename, err)
		}
	}

	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	done := make(chan struct{})

	go func() {
		defer close(done)
		pw.CloseWithError(writeMultipart(writer, body))
	}()

	// Wait for the writer goroutine before returning, so the next retry can
	// safely rewind the attachment readers.
	defer func() {
		_ = pr.CloseWithError(errAttemptDone)
		<-done
	}()

	req, err := http.NewRequestWithContext(ctx, method, reqURL, pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("User-Agent", c.opts.UserAgent)
	return c.httpClient.Do(req)
}

func writeMultipart(w *multipart.Writer, body *requestBody) error {
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="payload_json"`)
	h.Set("Content-Type", "application/json")
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	if _, err := part.Write(body.payload); err != nil {
		return err
	}
	for i, f := range body.files {
		part, err := w.CreateFormFile("files["+strconv.Itoa(i)+"]", f.filename)
		if err != nil {
			return err
		}
		if _, err := io.Copy(part, f.r); err != nil {
			return err
		}
	}
	return w.Close()
}
