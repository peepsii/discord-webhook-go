// Package discordwebhook provides a high-throughput Discord webhook client
// with built-in rate limiting, retries, file attachments, and rich embeds.
//
// The Client type manages an internal queue with a background worker goroutine
// that automatically handles rate limits and retries. Use New to create a
// client with default options, or NewWithOptions for custom configuration.
//
// # Quick start
//
//	client := discordwebhook.New("https://discord.com/api/webhooks/.../...")
//	defer client.Close()
//	client.SendContent("Hello, Discord!")
//
// # High-volume sending
//
// Every Client has its own worker and rate limiter. Call Send or SendAsync
// as fast as needed — the library serializes requests and respects
// Discord's rate limits automatically.
//
//	for i := 0; i < 100; i++ {
//	    client.SendAsync(&discordwebhook.Message{
//	        Content: fmt.Sprintf("Message %d", i),
//	    })
//	}
//
// # Errors
//
// Non-2xx responses are returned as *APIError. 429, 5xx and network errors
// are retried with backoff before giving up; other 4xx errors are returned
// immediately. When an error is nil, the caller must close the response body.
//
// See the README for full usage examples including embeds, attachments,
// batch sending, and proxy support.
package discordwebhook
