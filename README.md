# Discord Webhook Go

[![CI](https://github.com/peepsii/discord-webhook-go/actions/workflows/ci.yml/badge.svg)](https://github.com/peepsii/discord-webhook-go/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/badge/Go-1.22+-blue.svg)](https://go.dev)
[![License](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
[![Go Reference](https://pkg.go.dev/badge/github.com/peepsii/discord-webhook-go.svg)](https://pkg.go.dev/github.com/peepsii/discord-webhook-go)

## Overview

`discord-webhook-go` is a high‑throughput Discord webhook manager designed to handle large bursts of messages without violating Discord’s rate limits. It manages an internal queue, safely synchronizes requests, and automatically retries on rate limits.

## Features

- **Full embed support** — title, description, color, footer, image, thumbnail, author, fields, timestamp
- **File attachments** — from bytes, readers, or file paths (streamed multipart upload, safely replayed on retries)
- **Message editing & deletion** — edit, delete, and fetch sent messages
- **Built-in queue** — every Client has an internal worker goroutine with a buffered queue; call `Send()` or `SendAsync()` as fast as you want, the library handles rate limiting
- **Smart rate limiting** — reads `X-RateLimit-Remaining` / `X-RateLimit-Reset-After` headers, sleeps proactively before hitting 429s
- **Auto-retry on 429, 5xx and network errors** — parses `retry_after` from the JSON body (not the buggy header), exponential backoff otherwise
- **Typed errors** — non-2xx responses are returned as `*APIError` with the status code and Discord's error body
- **Context support** — `SendContext`, `EditContext`, `DeleteContext`, `GetContext`
- **Proxy support** — HTTP/HTTPS/SOCKS5 proxy per client
- **Zero dependencies** — standard library only

## Install

```bash
go get github.com/peepsii/discord-webhook-go
```

## Quick start

```go
package main

import (
    "log"

    discordwebhook "github.com/peepsii/discord-webhook-go"
)

func main() {
    client := discordwebhook.New("https://discord.com/api/webhooks/.../...")
    defer client.Close()

    resp, err := client.SendContent("Hello, Discord!")
    if err != nil {
        log.Fatal(err)
    }
    resp.Body.Close() // the caller owns the response body
}
```

## Error handling

Any non-2xx response is returned as an error. 4xx responses (except 429) are
returned immediately; 429, 5xx and network errors are retried up to
`MaxRetries` times.

```go
_, err := client.Send(msg)
var apiErr *discordwebhook.APIError
if errors.As(err, &apiErr) {
    log.Printf("discord said %d: %s", apiErr.StatusCode, apiErr.Body)
}
```

`ErrClientClosed`, `ErrNilMessage` and `ErrInvalidMessageID` can be matched with `errors.Is`.

## Embeds

```go
embed := discordwebhook.NewEmbed().
    SetTitle("Server Status").
    SetDescription("All systems operational").
    SetColor(0x5865F2).              // hex int
    SetColorFromHex("#5865F2").      // or hex string
    SetTimestampNow().
    SetFooter("github.com/me/repo", "https://icon.url/icon.png").
    SetThumbnail("https://icon.url/thumb.png").
    AddInlineField("CPU", "12%").
    AddInlineField("RAM", "34%").
    AddFieldBlock("Notes", "Updated every 60s")

client.SendEmbed(embed)
```

## File attachments

```go
// From bytes
att := discordwebhook.NewAttachmentFromBytes("report.txt", []byte("content"))

// From file path (opened and closed automatically)
att, err := discordwebhook.NewAttachmentFromFile("./data.csv")

// From any io.Reader (not closed by the library; buffered in memory
// if it does not implement io.Seeker, so retries resend the full content)
att := discordwebhook.NewAttachmentFromReader("log.txt", someReader)

msg := &discordwebhook.Message{
    Content:     "Here are the files:",
    Attachments: []*discordwebhook.Attachment{att},
}
client.Send(msg)
```

## Message options

```go
msg := &discordwebhook.Message{
    Content:   "Custom name and avatar",
    Username:  "My Bot",
    AvatarURL: "https://example.com/avatar.png",
    TTS:       true,
    Embeds:    []*discordwebhook.Embed{embed1, embed2},  // max 10
    Flags:     discordwebhook.FlagSuppressNotifications,
    AllowedMentions: &discordwebhook.AllowedMentions{
        Parse: []string{discordwebhook.MentionUsers},
    },
    // AllowedMentions: discordwebhook.NoMentions(), // suppress every ping
    ThreadID: "123456789", // post in an existing thread
}
client.Send(msg)
```

## Components

```go
msg := &discordwebhook.Message{
    Content: "Check this out",
    Components: []discordwebhook.Component{
        discordwebhook.NewActionRow(
            discordwebhook.NewLinkButton("Docs", "https://pkg.go.dev/github.com/peepsii/discord-webhook-go"),
        ),
    },
}
```

## Context

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

resp, err := client.SendContext(ctx, msg) // gives up when ctx is done
```

## High-volume sending

Every Client has an internal queue with a background worker. Rate limits are handled automatically — just call `Send()` as fast as you want.

### Blocking (simple)

```go
for i := 0; i < 100; i++ {
    client.SendContent(fmt.Sprintf("Message %d", i))  // blocks until sent
}
```

### Non-blocking (fire-and-forget)

```go
for i := 0; i < 100; i++ {
    ch := client.SendAsync(&discordwebhook.Message{Content: fmt.Sprintf("Message %d", i)})
    // ch receives one SendResult when the message is sent
    _ = ch  // or read it later
}
```

### Batch (wait for all)

```go
msgs := make([]*discordwebhook.Message, 100)
for i := range msgs {
    msgs[i] = &discordwebhook.Message{Content: fmt.Sprintf("Message %d", i)}
}
errs := client.SendBatch(msgs)  // blocks until all 100 are sent, in order
```

### Throughput

Discord rate limits at **5 requests / 2 seconds per webhook**. The library respects this automatically.

| Webhooks | Throughput     |
|----------|----------------|
| 1        | ~2.5 msg/s     |
| 5        | ~12.5 msg/s    |
| 10       | ~25 msg/s      |
| 40       | ~100 msg/s     |

To go faster, create multiple Clients (one per webhook in different channels) and send to them in parallel — each has its own rate limiter.

```go
c1 := discordwebhook.New("https://discord.com/api/webhooks/111/aaa")
defer c1.Close()
c2 := discordwebhook.New("https://discord.com/api/webhooks/222/bbb")
defer c2.Close()

// Each client has its own worker + rate limiter
go c1.SendContent("from c1")
go c2.SendContent("from c2")
```

## Edit / Delete / Get

```go
// Send returns message JSON (with ?wait=true), read the ID:
resp, _ := client.SendContent("hello")
body, _ := io.ReadAll(resp.Body)
resp.Body.Close()
var data struct{ ID string `json:"id"` }
json.Unmarshal(body, &data)

// Edit
client.Edit(data.ID, &discordwebhook.Message{Content: "edited"})

// Delete
client.Delete(data.ID)

// Get
client.Get(data.ID)
```

## Custom options

```go
client := discordwebhook.NewWithOptions("https://discord.com/api/webhooks/.../...", discordwebhook.ClientOptions{
    MaxRetries:      10,                     // negative disables retries
    RateLimitBuffer: 300 * time.Millisecond,
    DefaultWait:     500 * time.Millisecond, // base backoff, doubled on each retry
    MaxBackoff:      10 * time.Second,
    HTTPTimeout:     30 * time.Second,
    QueueBuffer:     500,
    ProxyURL:        "http://user:pass@proxy:8080",
    UserAgent:       "my-app/2.0",
})
defer client.Close()
```

## Stats

```go
stats := client.Stats()
fmt.Printf("sent=%d failed=%d rateLimited=%d queue=%d\n",
    stats.TotalSent, stats.TotalFailed, stats.TotalRateLimited, stats.QueueDepth)
```

## API reference

### Client

| Method | Description |
|--------|-------------|
| `New(url)` | Create client (starts internal worker) |
| `NewWithOptions(url, opts)` | Create client with custom options |
| `Send(msg)` | Queue + block until sent (auto rate-limit + retry) |
| `SendContext(ctx, msg)` | Same as `Send`, cancellable |
| `SendAsync(msg)` | Queue + return `<-chan SendResult` (non-blocking) |
| `SendContent(text)` | Send a simple text message (blocks) |
| `SendEmbed(embed)` | Send a single embed (blocks) |
| `SendBatch(msgs)` | Send multiple messages, block until all done |
| `Edit(messageID, msg)` / `EditContext` | Edit a sent message |
| `Delete(messageID)` / `DeleteContext` | Delete a sent message |
| `Get(messageID)` / `GetContext` | Get a sent message |
| `Close()` | Stop worker after draining queue |
| `Stats()` | Get sent/failed/rate-limited/depth counts |

### Embed builders

All embed setters return `*Embed` for chaining:

`SetTitle` · `SetDescription` · `SetURL` · `SetColor` · `SetColorFromHex` · `SetTimestamp` · `SetTimestampNow` · `SetFooter` · `SetImage` · `SetThumbnail` · `SetAuthor` · `AddField` · `AddInlineField` · `AddFieldBlock`

## Development

```bash
go test -race ./...
golangci-lint run
```

CI runs formatting, `go vet`, [golangci-lint](https://golangci-lint.run), tests with the race detector on Go 1.22 / oldstable / stable, and [govulncheck](https://go.dev/doc/security/vuln/) on every push and pull request.

## License

MIT — see [LICENSE](LICENSE)
