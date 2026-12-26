package whatsapp

import (
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

// The text and the media type of one WhatsApp message. WhatsApp MCP keeps no media, only its type and its caption.
type Content struct {
	// The text of the message, or the caption, the file name or the title of its media
	Text string

	// The kind of media, empty for a plain text message
	MediaType string
}

// A message with no text and no media, for example a key exchange, is not stored
func (content Content) Empty() bool {
	return content.Text == "" && content.MediaType == ""
}

// The content of each kind of message that a person reads in a chat
func FromMessage(message *waE2E.Message) Content {
	// A plain text message
	if message.GetConversation() != "" {
		return Content{
			Text: message.GetConversation(),
		}
	}

	// A text message with a quote, a mention or a link
	if message.GetExtendedTextMessage() != nil {
		return Content{
			Text: message.GetExtendedTextMessage().GetText(),
		}
	}

	// An image, with its caption
	if message.GetImageMessage() != nil {
		return Content{
			Text:      message.GetImageMessage().GetCaption(),
			MediaType: "image",
		}
	}

	// A video, with its caption
	if message.GetVideoMessage() != nil {
		return Content{
			Text:      message.GetVideoMessage().GetCaption(),
			MediaType: "video",
		}
	}

	// A round video note has no caption
	if message.GetPtvMessage() != nil {
		return Content{
			MediaType: "video",
		}
	}

	// A document, with its caption and its file name
	if message.GetDocumentMessage() != nil {
		document := message.GetDocumentMessage()

		return Content{
			Text:      strings.TrimSpace(document.GetCaption() + " [" + document.GetFileName() + "]"),
			MediaType: "document",
		}
	}

	// A voice note is an audio message with the push-to-talk flag
	if message.GetAudioMessage().GetPTT() {
		return Content{
			MediaType: "voice",
		}
	}

	// Any other audio message
	if message.GetAudioMessage() != nil {
		return Content{
			MediaType: "audio",
		}
	}

	// A sticker has no text
	if message.GetStickerMessage() != nil {
		return Content{
			MediaType: "sticker",
		}
	}

	// A location, with the name of the place
	if message.GetLocationMessage() != nil {
		return Content{
			Text:      message.GetLocationMessage().GetName(),
			MediaType: "location",
		}
	}

	// A live location, with its caption
	if message.GetLiveLocationMessage() != nil {
		return Content{
			Text:      message.GetLiveLocationMessage().GetCaption(),
			MediaType: "location",
		}
	}

	// A contact card, with the name of the contact
	if message.GetContactMessage() != nil {
		return Content{
			Text:      message.GetContactMessage().GetDisplayName(),
			MediaType: "contact",
		}
	}

	// More than one contact card, with the title that WhatsApp gives them
	if message.GetContactsArrayMessage() != nil {
		return Content{
			Text:      message.GetContactsArrayMessage().GetDisplayName(),
			MediaType: "contact",
		}
	}

	// A poll, with its question. Each version of WhatsApp sends it in another field.
	for _, poll := range []*waE2E.PollCreationMessage{
		message.GetPollCreationMessage(),
		message.GetPollCreationMessageV2(),
		message.GetPollCreationMessageV3(),
		message.GetPollCreationMessageV5(),
		message.GetPollCreationMessageV6(),
	} {
		// The fields of the other versions are empty
		if poll == nil {
			continue
		}

		return Content{
			Text:      poll.GetName(),
			MediaType: "poll",
		}
	}

	// Any other kind is not a message that a person reads
	return Content{}
}
