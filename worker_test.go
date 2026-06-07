package accountingbot

import (
	"encoding/json"
	"strings"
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
			wantReason:  "no_keep_rule",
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

func TestKeyValueBlockRequiresMultipleLines(t *testing.T) {
	if IsKeyValueBlock("会员账号: qqaazz123") {
		t.Fatal("IsKeyValueBlock() accepted single-line key-value text")
	}
}

func TestKeepsMultipleLinesWithOneKeyValueLine(t *testing.T) {
	text := CleanText("会员账号: qqaazz123\n请处理")
	if !IsKeyValueBlock(text) {
		t.Fatal("IsKeyValueBlock() rejected multi-line text with one key-value line")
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
			Text:      "会员账号: qqaazz123\n人工上分：18",
			Chat:      &TelegramChat{ID: -1001},
		},
	}
	payload := BuildCozePayload(
		TelegramUpdate{UpdateID: 9},
		picked,
		"会员账号: qqaazz123\n人工上分：18",
		Decision{Action: "forward", Reason: "key_value_block"},
	)
	body := BuildCozeRequestBody(Config{CozeWorkflowID: "workflow-id"}, payload)

	if body["workflow_id"] != "workflow-id" {
		t.Fatalf("workflow_id = %v", body["workflow_id"])
	}

	parameters := body["parameters"].(map[string]any)
	if parameters["text"] != "会员账号: qqaazz123\n人工上分：18" {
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
	if filter["reason"] != "key_value_block" {
		t.Fatalf("filter.reason = %v", filter["reason"])
	}
}

func TestParseCommand(t *testing.T) {
	command, ok := ParseCommand("/status@future_accounting_bot extra")
	if !ok {
		t.Fatal("ParseCommand() did not detect command")
	}
	if command.Name != "status" || command.Args != "extra" {
		t.Fatalf("ParseCommand() = %#v", command)
	}
}

func TestInspectCommandReply(t *testing.T) {
	reply, ok := BuildCommandReply(
		Command{Name: "inspect", Args: "平台名称：保利体育\n会员账号: qqaazz123"},
		TelegramUpdate{UpdateID: 1},
		PickedMessage{Message: &TelegramMessage{Text: "/inspect"}},
		Config{},
		"",
	)
	if !ok {
		t.Fatal("BuildCommandReply() did not handle inspect")
	}
	if !strings.Contains(reply, "key_value_block: yes") {
		t.Fatalf("inspect reply = %q", reply)
	}
}

func TestLastCommandReply(t *testing.T) {
	reply, ok := BuildCommandReply(
		Command{Name: "last"},
		TelegramUpdate{UpdateID: 1},
		PickedMessage{Message: &TelegramMessage{Text: "/last"}},
		Config{},
		`{"status":200,"code":0,"message":"Success","update_id":9,"message_id":88,"execute_id":"exec-1","debug_url":"https://example.test/debug"}`,
	)
	if !ok {
		t.Fatal("BuildCommandReply() did not handle last")
	}
	if !strings.Contains(reply, "exec-1") || !strings.Contains(reply, "Success") || !strings.Contains(reply, "https://example.test/debug") {
		t.Fatalf("last reply = %q", reply)
	}
}

func TestExtractAccountingRecordFromCozeDataObject(t *testing.T) {
	record, ok := ExtractAccountingRecord(`{
		"code": 0,
		"data": {
			"parse_status": "standard_ok",
			"account": "qqaazz123",
			"amount": 18,
			"activity_name": "回归彩金",
			"level": "BL105"
		}
	}`)
	if !ok {
		t.Fatal("ExtractAccountingRecord() did not find record")
	}
	if record.ParseSource != "standard_rule" || record.Account != "qqaazz123" || record.Amount != 18 || record.ActivityName != "回归彩金" || record.Level != "BL105" {
		t.Fatalf("ExtractAccountingRecord() = %#v", record)
	}
}

func TestExtractAccountingRecordFromCozeDataString(t *testing.T) {
	record, ok := ExtractAccountingRecord(`{
		"code": 0,
		"data": "{\"parse_status\":\"llm_ok\",\"account\":\"qqaazz123\",\"amount\":\"18\",\"activity_name\":\"回归彩金\",\"level\":\"BL105\"}"
	}`)
	if !ok {
		t.Fatal("ExtractAccountingRecord() did not find record")
	}
	if record.ParseSource != "llm_fallback" || record.Amount != 18 {
		t.Fatalf("ExtractAccountingRecord() = %#v", record)
	}
}

func TestExtractAccountingRecordSkipsNeedsReview(t *testing.T) {
	if _, ok := ExtractAccountingRecord(`{
		"code": 0,
		"data": {
			"parse_status": "needs_review",
			"account": "qqaazz123",
			"amount": 18
		}
	}`); ok {
		t.Fatal("ExtractAccountingRecord() accepted needs_review")
	}
}

func TestBuildAccountingCSV(t *testing.T) {
	got := BuildAccountingCSV([]AccountingCSVRow{
		{
			CreatedAt:    "2026-06-08 10:00:00",
			Account:      "qqaazz123",
			Amount:       18,
			ActivityName: "回归彩金",
			Level:        "BL105",
		},
	})
	want := "created_at,会员账号,上分金额,活动名称,上分级别\n2026-06-08 10:00:00,qqaazz123,18,回归彩金,BL105\n"
	if got != want {
		t.Fatalf("BuildAccountingCSV() = %q, want %q", got, want)
	}
}
