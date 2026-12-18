package botapi

import (
	"encoding/json"
	"testing"

	"telesrv/internal/domain"
)

// P0-3: markup parsing must ignore unknown keys and false optional fields the
// way tdlib/telegram-bot-api Client.cpp does (telegraf adds "hide": false to
// every button).
func TestReplyMarkupIgnoresUnknownAndFalseFields(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		kind     domain.MessageReplyMarkupType
		button   domain.MarkupButtonType
		inline   bool
		noMarkup bool
	}{
		{name: "telegraf callback button", raw: `{"inline_keyboard":[[{"text":"a","callback_data":"d","hide":false}]]}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonCallback, inline: true},
		{name: "telegraf url button", raw: `{"inline_keyboard":[[{"text":"a","url":"https://example.com","hide":false}]]}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonURL, inline: true},
		{name: "unknown markup key", raw: `{"inline_keyboard":[[{"text":"a","callback_data":"d"}]],"something":1}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonCallback, inline: true},
		{name: "telegraf text button", raw: `{"keyboard":[[{"text":"a","hide":false}]],"resize_keyboard":true}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonText},
		{name: "request_contact false", raw: `{"keyboard":[[{"text":"a","request_contact":false,"request_location":false}]]}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonText},
		{name: "request_contact false then location", raw: `{"keyboard":[[{"text":"a","request_contact":false,"request_location":true,"hide":false}]]}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonRequestLocation},
		{name: "request_phone_number alias", raw: `{"keyboard":[[{"text":"a","request_phone_number":true}]]}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonRequestPhone},
		{name: "contact wins over location", raw: `{"keyboard":[[{"text":"a","request_contact":true,"request_location":true}]]}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonRequestPhone},
		{name: "null fields are absent", raw: `{"keyboard":[[{"text":"a","request_contact":null,"web_app":null,"style":null}]],"is_persistent":null}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonText},
		{name: "empty url falls through to callback", raw: `{"inline_keyboard":[[{"text":"a","url":"","callback_data":"d"}]]}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonCallback, inline: true},
		{name: "remove with telegraf extras", raw: `{"remove_keyboard":true,"selective":false}`, kind: domain.MessageReplyMarkupHide},
		{name: "force reply with extras", raw: `{"force_reply":true,"selective":false,"input_field_placeholder":""}`, kind: domain.MessageReplyMarkupForceReply},
		{name: "remove_keyboard false is no markup", raw: `{"remove_keyboard":false}`, noMarkup: true},
		{name: "force_reply false is no markup", raw: `{"force_reply":false}`, noMarkup: true},
		{name: "empty inline keyboard is no markup", raw: `{"inline_keyboard":[]}`, noMarkup: true},
		{name: "empty object is no markup", raw: `{}`, noMarkup: true},
		{name: "empty rows dropped", raw: `{"inline_keyboard":[[],[{"text":"a","callback_data":"d"}]]}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonCallback, inline: true},
		{name: "style is case-insensitive", raw: `{"inline_keyboard":[[{"text":"a","callback_data":"d","style":"Danger"}]]}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonCallback, inline: true},
		{name: "default style", raw: `{"keyboard":[[{"text":"a","style":"default","icon_custom_emoji_id":""}]]}`, kind: domain.MessageReplyMarkupKeyboard, button: domain.MarkupButtonText},
		{name: "numeric callback data", raw: `{"inline_keyboard":[[{"text":"a","callback_data":12}]]}`, kind: domain.MessageReplyMarkupInline, button: domain.MarkupButtonCallback, inline: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			markup, err := replyMarkupFromAPI(json.RawMessage(tt.raw))
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			if tt.noMarkup {
				if markup != nil {
					t.Fatalf("markup = %#v, want none", markup)
				}
				return
			}
			if markup == nil || markup.Kind() != tt.kind {
				t.Fatalf("markup = %#v, want kind %s", markup, tt.kind)
			}
			if tt.button == "" {
				return
			}
			rows := markup.Keyboard
			if tt.inline {
				rows = markup.Inline
			}
			if len(rows) != 1 || len(rows[0]) != 1 || rows[0][0].Type != tt.button {
				t.Fatalf("rows = %#v, want one %s button", rows, tt.button)
			}
		})
	}
}

func TestReplyMarkupRejectsWhatTelegramRejects(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		err  string
	}{
		{name: "text button in inline keyboard", raw: `{"inline_keyboard":[[{"text":"a","hide":false}]]}`, err: "BUTTON_TYPE_INVALID"},
		{name: "callback data too long", raw: `{"inline_keyboard":[[{"text":"a","callback_data":"` + string(make65('x')) + `"}]]}`, err: "BUTTON_DATA_INVALID"},
		{name: "callback_game without games", raw: `{"inline_keyboard":[[{"text":"a","callback_game":{}}]]}`, err: "BUTTON_TYPE_INVALID"},
		{name: "pay outside an invoice", raw: `{"inline_keyboard":[[{"text":"a","pay":true}]]}`, err: "BUTTON_TYPE_INVALID"},
		{name: "bad style", raw: `{"keyboard":[[{"text":"a","style":"rainbow"}]]}`, err: "BUTTON_INVALID"},
		{name: "non-boolean flag", raw: `{"keyboard":[[{"text":"a","request_contact":"yes"}]]}`, err: "BUTTON_INVALID"},
		{name: "keyboard not an array", raw: `{"keyboard":{"text":"a"}}`, err: "BUTTON_INVALID"},
		{name: "markup not an object", raw: `[1]`, err: "BUTTON_INVALID"},
		{name: "button without text", raw: `{"inline_keyboard":[[{"callback_data":"d"}]]}`, err: "BUTTON_INVALID"},
		{name: "request_users without id", raw: `{"keyboard":[[{"text":"a","request_users":{}}]]}`, err: "BUTTON_INVALID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			markup, err := replyMarkupFromAPI(json.RawMessage(tt.raw))
			if err == nil || err.Error() != tt.err {
				t.Fatalf("markup = %#v err = %v, want %s", markup, err, tt.err)
			}
		})
	}
}

func TestInvoiceReplyMarkupAcceptsPayButton(t *testing.T) {
	markup, err := invoiceReplyMarkupFromAPI(json.RawMessage(`{"inline_keyboard":[[{"text":"Pay 5 XTR","pay":true,"hide":false}],[{"text":"Help","callback_data":"help"}]]}`))
	if err != nil || markup == nil || markup.Inline[0][0].Type != domain.MarkupButtonBuy || markup.Inline[1][0].Type != domain.MarkupButtonCallback {
		t.Fatalf("invoice markup = %#v err=%v", markup, err)
	}
}

func make65(c byte) []byte {
	out := make([]byte, domain.MaxCallbackDataLen+1)
	for i := range out {
		out[i] = c
	}
	return out
}
