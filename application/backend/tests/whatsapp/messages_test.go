package whatsapp_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/proto/waE2E"

	"whatsapp-mcp/src/whatsapp"
)

// The content of each kind of message
func TestFromMessage(test *testing.T) {
	cases := []struct {
		// The name of the case
		name string

		// The message from WhatsApp
		message *waE2E.Message

		// The content to store
		content whatsapp.Content
	}{
		{
			name: "plain text",
			message: &waE2E.Message{
				Conversation: new("hello"),
			},
			content: whatsapp.Content{
				Text: "hello",
			},
		},
		{
			name: "text with a quote",
			message: &waE2E.Message{
				ExtendedTextMessage: &waE2E.ExtendedTextMessage{
					Text: new("quoted"),
				},
			},
			content: whatsapp.Content{
				Text: "quoted",
			},
		},
		{
			name: "image with its caption",
			message: &waE2E.Message{
				ImageMessage: &waE2E.ImageMessage{
					Caption: new("a cat"),
				},
			},
			content: whatsapp.Content{
				Text:      "a cat",
				MediaType: "image",
			},
		},
		{
			name: "a voice note is not a plain audio",
			message: &waE2E.Message{
				AudioMessage: &waE2E.AudioMessage{
					PTT: new(true),
				},
			},
			content: whatsapp.Content{
				MediaType: "voice",
			},
		},
		{
			name: "document with no caption",
			message: &waE2E.Message{
				DocumentMessage: &waE2E.DocumentMessage{
					FileName: new("plan.pdf"),
				},
			},
			content: whatsapp.Content{
				Text:      "[plan.pdf]",
				MediaType: "document",
			},
		},
		{
			name: "video with its caption",
			message: &waE2E.Message{
				VideoMessage: &waE2E.VideoMessage{
					Caption: new("a dog"),
				},
			},
			content: whatsapp.Content{
				Text:      "a dog",
				MediaType: "video",
			},
		},
		{
			name: "a round video note",
			message: &waE2E.Message{
				PtvMessage: &waE2E.VideoMessage{},
			},
			content: whatsapp.Content{
				MediaType: "video",
			},
		},
		{
			name: "audio that is not a voice note",
			message: &waE2E.Message{
				AudioMessage: &waE2E.AudioMessage{},
			},
			content: whatsapp.Content{
				MediaType: "audio",
			},
		},
		{
			name: "a sticker",
			message: &waE2E.Message{
				StickerMessage: &waE2E.StickerMessage{},
			},
			content: whatsapp.Content{
				MediaType: "sticker",
			},
		},
		{
			name: "a live location",
			message: &waE2E.Message{
				LiveLocationMessage: &waE2E.LiveLocationMessage{
					Caption: new("on my way"),
				},
			},
			content: whatsapp.Content{
				Text:      "on my way",
				MediaType: "location",
			},
		},
		{
			name: "some contacts",
			message: &waE2E.Message{
				ContactsArrayMessage: &waE2E.ContactsArrayMessage{
					DisplayName: new("2 contacts"),
				},
			},
			content: whatsapp.Content{
				Text:      "2 contacts",
				MediaType: "contact",
			},
		},
		{
			name: "a poll of a newer WhatsApp",
			message: &waE2E.Message{
				PollCreationMessageV3: &waE2E.PollCreationMessage{
					Name: new("When?"),
				},
			},
			content: whatsapp.Content{
				Text:      "When?",
				MediaType: "poll",
			},
		},
	}

	for _, testCase := range cases {
		test.Run(testCase.name, func(test *testing.T) {
			require.Equal(test, testCase.content, whatsapp.FromMessage(testCase.message))
		})
	}
}
