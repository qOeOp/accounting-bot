package accountingbot

import (
	"encoding/json"
	"testing"
)

func TestCleanText(t *testing.T) {
	got := CleanText("  买菜 20 元\r\n\r\n\r\n\u200B 现金 ")
	want := "买菜 20 元\n\n现金"
	if got != want {
		t.Fatalf("CleanText() = %q, want %q", got, want)
	}
}

func TestPickMessage(t *testing.T) {
	picked, ok := PickMessage(TelegramUpdate{
		UpdateID:      1,
		EditedMessage: &TelegramMessage{MessageID: 2},
	})

	if !ok {
		t.Fatal("PickMessage() did not find edited_message")
	}
	if picked.Type != "edited_message" || picked.Message.MessageID != 2 {
		t.Fatalf("PickMessage() = %#v", picked)
	}
}

func TestDropRules(t *testing.T) {
	tests := []struct {
		name        string
		message     *TelegramMessage
		cleanedText string
		wantReason  string
	}{
		{
			name:        "command",
			message:     &TelegramMessage{Text: "/start"},
			cleanedText: "/start",
			wantReason:  "command",
		},
		{
			name:        "bot",
			message:     &TelegramMessage{From: &TelegramUser{IsBot: true}, Text: "hello"},
			cleanedText: "hello",
			wantReason:  "bot_message",
		},
		{
			name:        "empty",
			message:     &TelegramMessage{Photo: []any{map[string]any{}}},
			cleanedText: "",
			wantReason:  "empty_text",
		},
		{
			name:        "plain text",
			message:     &TelegramMessage{Text: "午饭 36"},
			cleanedText: "午饭 36",
			wantReason:  "plain_text",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EvaluateMessage(tt.message, tt.cleanedText, Config{})
			if got.Reason != tt.wantReason {
				t.Fatalf("EvaluateMessage().Reason = %q, want %q", got.Reason, tt.wantReason)
			}
		})
	}
}

func TestKeepsChineseAndEnglishColonKeyValueBlock(t *testing.T) {
	text := CleanText(`
		平台名称：保利体育
		会员账号: qqaazz123
		人工上分：18
		上分钱包：中心钱包
		流水要求：5倍流水
		活动名称：回归彩金
		上分部门：BL105
	`)

	if !IsKeyValueBlock(text) {
		t.Fatalf("IsKeyValueBlock() = false")
	}

	got := EvaluateMessage(&TelegramMessage{Text: text}, text, Config{})
	want := Decision{Action: "forward", Reason: "key_value_block"}
	if got != want {
		t.Fatalf("EvaluateMessage() = %#v, want %#v", got, want)
	}
}

func TestKeyValueLineRequiresBothSides(t *testing.T) {
	if IsKeyValueBlock("平台名称：\n会员账号:") {
		t.Fatal("IsKeyValueBlock() accepted empty values")
	}
}

func TestServiceMessageFromTelegramJSON(t *testing.T) {
	update, err := ParseUpdate([]byte(`{
		"update_id": 1,
		"message": {
			"message_id": 2,
			"new_chat_title": "new title"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}

	picked, ok := PickMessage(update)
	if !ok {
		t.Fatal("message not picked")
	}

	got := EvaluateMessage(picked.Message, "new title", Config{})
	if got.Reason != "service_message" {
		t.Fatalf("EvaluateMessage().Reason = %q, want service_message", got.Reason)
	}
}

func TestBuildCozeRequestBody(t *testing.T) {
	picked := PickedMessage{
		Type: "message",
		Message: &TelegramMessage{
			MessageID: 88,
			Text:      "午饭 36",
			Chat:      &TelegramChat{ID: -1001},
		},
	}
	payload := BuildCozePayload(
		TelegramUpdate{UpdateID: 9},
		picked,
		"午饭 36",
		Decision{Action: "forward", Reason: "plain_text"},
	)
	body := BuildCozeRequestBody(Config{CozeWorkflowID: "workflow-id"}, payload)

	if body["workflow_id"] != "workflow-id" {
		t.Fatalf("workflow_id = %v", body["workflow_id"])
	}

	parameters := body["parameters"].(map[string]any)
	if parameters["text"] != "午饭 36" {
		t.Fatalf("text = %v", parameters["text"])
	}
	if parameters["chat_id"] != "-1001" {
		t.Fatalf("chat_id = %v", parameters["chat_id"])
	}

	var telegramPayload map[string]any
	if err := json.Unmarshal([]byte(parameters["telegram_payload"].(string)), &telegramPayload); err != nil {
		t.Fatal(err)
	}
	filter := telegramPayload["filter"].(map[string]any)
	if filter["reason"] != "plain_text" {
		t.Fatalf("filter.reason = %v", filter["reason"])
	}
}
