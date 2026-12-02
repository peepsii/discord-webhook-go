package discordwebhook_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	discordwebhook "github.com/peepsii/discord-webhook-go"
)

func Example() {
	client := discordwebhook.New("https://discord.com/api/webhooks/ID/TOKEN")
	defer client.Close()

	resp, err := client.SendContent("Hello, Discord!")
	if err != nil {
		log.Print(err)
		return
	}
	defer resp.Body.Close()
}

func ExampleClient_SendEmbed() {
	client := discordwebhook.New("https://discord.com/api/webhooks/ID/TOKEN")
	defer client.Close()

	embed := discordwebhook.NewEmbed().
		SetTitle("Server Status").
		SetDescription("All systems operational").
		SetColorFromHex("#5865F2").
		SetTimestampNow().
		AddInlineField("CPU", "12%").
		AddInlineField("RAM", "34%")

	resp, err := client.SendEmbed(embed)
	if err != nil {
		var apiErr *discordwebhook.APIError
		if errors.As(err, &apiErr) {
			log.Printf("discord rejected the message (%d): %s", apiErr.StatusCode, apiErr.Body)
			return
		}
		log.Print(err)
		return
	}
	defer resp.Body.Close()
}

func ExampleClient_SendContext() {
	client := discordwebhook.New("https://discord.com/api/webhooks/ID/TOKEN")
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resp, err := client.SendContext(ctx, &discordwebhook.Message{Content: "with a deadline"})
	if err != nil {
		log.Print(err)
		return
	}
	defer resp.Body.Close()
}

func ExampleClient_SendBatch() {
	client := discordwebhook.New("https://discord.com/api/webhooks/ID/TOKEN")
	defer client.Close()

	msgs := make([]*discordwebhook.Message, 10)
	for i := range msgs {
		msgs[i] = &discordwebhook.Message{Content: fmt.Sprintf("Message %d", i)}
	}
	for i, err := range client.SendBatch(msgs) {
		if err != nil {
			log.Printf("message %d failed: %v", i, err)
		}
	}
}
