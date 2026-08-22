package discordwebhook

import "time"

// timeNowFunc returns the current time. It is stored as a variable so it can
// be replaced in tests for deterministic timestamp behavior.
var timeNowFunc = time.Now
