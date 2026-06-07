package accountingbot

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	TelegramChatID   string
	TelegramSecret   string
	TelegramBotToken string
	CozeWorkflowURL  string
	CozeAuthToken    string
	CozeWorkflowID   string
	DedupeTTLSeconds int
}

type TelegramUpdate struct {
	UpdateID          int64            `json:"update_id"`
	Message           *TelegramMessage `json:"message,omitempty"`
	EditedMessage     *TelegramMessage `json:"edited_message,omitempty"`
	ChannelPost       *TelegramMessage `json:"channel_post,omitempty"`
	EditedChannelPost *TelegramMessage `json:"edited_channel_post,omitempty"`
}

type TelegramMessage struct {
	MessageID      int64               `json:"message_id"`
	Date           int64               `json:"date,omitempty"`
	Text           string              `json:"text,omitempty"`
	Caption        string              `json:"caption,omitempty"`
	Chat           *TelegramChat       `json:"chat,omitempty"`
	From           *TelegramUser       `json:"from,omitempty"`
	SenderChat     *TelegramChat       `json:"sender_chat,omitempty"`
	ReplyToMessage *TelegramMessageRef `json:"reply_to_message,omitempty"`
	Photo          any                 `json:"photo,omitempty"`
	Document       any                 `json:"document,omitempty"`
	Video          any                 `json:"video,omitempty"`
	Voice          any                 `json:"voice,omitempty"`
	Audio          any                 `json:"audio,omitempty"`
	Animation      any                 `json:"animation,omitempty"`
	ServiceFields  map[string]any      `json:"-"`
}

type TelegramChat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type,omitempty"`
	Title    string `json:"title,omitempty"`
	Username string `json:"username,omitempty"`
}

type TelegramUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot,omitempty"`
	Username  string `json:"username,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
}

type TelegramMessageRef struct {
	MessageID int64 `json:"message_id"`
}

type PickedMessage struct {
	Type    string
	Message *TelegramMessage
}

type Decision struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

type AccountingRecord struct {
	ParseStatus  string
	ParseSource  string
	Account      string
	Amount       float64
	ActivityName string
	Level        string
}

type Rule struct {
	Name  string
	Match func(MessageContext) bool
}

type MessageContext struct {
	Message     *TelegramMessage
	CleanedText string
	Config      Config
}

var DropRules = []Rule{
	{
		Name: "other_chat",
		Match: func(ctx MessageContext) bool {
			if ctx.Config.TelegramChatID == "" {
				return false
			}
			if ctx.Message.Chat == nil {
				return true
			}
			return strconv.FormatInt(ctx.Message.Chat.ID, 10) != ctx.Config.TelegramChatID
		},
	},
	{
		Name: "bot_message",
		Match: func(ctx MessageContext) bool {
			return ctx.Message.From != nil && ctx.Message.From.IsBot
		},
	},
	{
		Name: "service_message",
		Match: func(ctx MessageContext) bool {
			return IsServiceMessage(ctx.Message)
		},
	},
	{
		Name: "empty_text",
		Match: func(ctx MessageContext) bool {
			return ctx.CleanedText == ""
		},
	},
	{
		Name: "command",
		Match: func(ctx MessageContext) bool {
			return strings.HasPrefix(ctx.CleanedText, "/")
		},
	},
}

var KeepRules = []Rule{
	{
		Name: "key_value_block",
		Match: func(ctx MessageContext) bool {
			return IsKeyValueBlock(ctx.CleanedText)
		},
	},
}

var (
	zeroWidthPattern = regexp.MustCompile(`[\x{200B}-\x{200D}\x{FEFF}]`)
	blankLinePattern = regexp.MustCompile(`\n{3,}`)
	keyValuePattern  = regexp.MustCompile(`^([^:：\n]{1,40})\s*[:：]\s*(.+)$`)
)

func PickMessage(update TelegramUpdate) (PickedMessage, bool) {
	if update.Message != nil {
		return PickedMessage{Type: "message", Message: update.Message}, true
	}
	if update.EditedMessage != nil {
		return PickedMessage{Type: "edited_message", Message: update.EditedMessage}, true
	}
	if update.ChannelPost != nil {
		return PickedMessage{Type: "channel_post", Message: update.ChannelPost}, true
	}
	if update.EditedChannelPost != nil {
		return PickedMessage{Type: "edited_channel_post", Message: update.EditedChannelPost}, true
	}
	return PickedMessage{}, false
}

func CleanText(text string) string {
	text = zeroWidthPattern.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\u00a0", " ")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	lines := strings.Split(text, "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSpace(line)
	}

	text = strings.Join(lines, "\n")
	text = blankLinePattern.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

func EvaluateMessage(message *TelegramMessage, cleanedText string, cfg Config) Decision {
	ctx := MessageContext{
		Message:     message,
		CleanedText: cleanedText,
		Config:      cfg,
	}

	for _, rule := range DropRules {
		if rule.Match(ctx) {
			return Decision{Action: "drop", Reason: rule.Name}
		}
	}

	for _, rule := range KeepRules {
		if rule.Match(ctx) {
			return Decision{Action: "forward", Reason: rule.Name}
		}
	}

	return Decision{Action: "drop", Reason: "no_keep_rule"}
}

func IsKeyValueBlock(text string) bool {
	lines := strings.Split(text, "\n")
	meaningfulLines := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			meaningfulLines = append(meaningfulLines, line)
		}
	}

	if len(meaningfulLines) < 2 {
		return false
	}

	keyValueLineCount := 0
	for _, line := range meaningfulLines {
		if IsKeyValueLine(line) {
			keyValueLineCount++
		}
	}

	return keyValueLineCount >= 1
}

func IsKeyValueLine(line string) bool {
	match := keyValuePattern.FindStringSubmatch(line)
	return len(match) == 3 && strings.TrimSpace(match[1]) != "" && strings.TrimSpace(match[2]) != ""
}

func IsServiceMessage(message *TelegramMessage) bool {
	if message == nil {
		return false
	}

	return len(message.ServiceFields) > 0
}

func BuildCozePayload(update TelegramUpdate, picked PickedMessage, cleanedText string, decision Decision) map[string]any {
	if decision.Action == "" {
		decision = Decision{Action: "forward", Reason: "key_value_block"}
	}

	return map[string]any{
		"source":      "telegram",
		"update_id":   update.UpdateID,
		"update_type": picked.Type,
		"received_at": time.Now().UTC().Format(time.RFC3339),
		"filter": map[string]any{
			"action": decision.Action,
			"reason": decision.Reason,
		},
		"message": map[string]any{
			"message_id":          picked.Message.MessageID,
			"date":                messageDate(picked.Message.Date),
			"text":                cleanedText,
			"chat":                PickChat(picked.Message.Chat),
			"from":                PickUser(picked.Message.From),
			"sender_chat":         PickChat(picked.Message.SenderChat),
			"reply_to_message_id": replyToMessageID(picked.Message.ReplyToMessage),
			"has_media":           HasMedia(picked.Message),
		},
	}
}

func BuildCozeRequestBody(cfg Config, payload map[string]any) map[string]any {
	if cfg.CozeWorkflowID == "" {
		return payload
	}

	message := payload["message"].(map[string]any)
	chat := map[string]any{}
	if message["chat"] != nil {
		chat = message["chat"].(map[string]any)
	}

	return map[string]any{
		"workflow_id": cfg.CozeWorkflowID,
		"parameters": map[string]any{
			"telegram_payload": MustJSON(payload),
			"text":             message["text"],
			"update_id":        valueToString(payload["update_id"]),
			"chat_id":          valueToString(chat["id"]),
			"message_id":       valueToString(message["message_id"]),
		},
	}
}

func ExtractAccountingRecord(raw string) (AccountingRecord, bool) {
	payload := firstObject(raw)
	if payload == nil {
		return AccountingRecord{}, false
	}

	if data := objectFromAny(payload["data"]); data != nil {
		payload = data
	}
	if output := objectFromAny(payload["output"]); output != nil {
		payload = output
	}

	parseStatus := strings.TrimSpace(valueToString(payload["parse_status"]))
	if parseStatus != "standard_ok" && parseStatus != "llm_ok" {
		return AccountingRecord{}, false
	}

	account := strings.TrimSpace(valueToString(payload["account"]))
	activityName := strings.TrimSpace(valueToString(payload["activity_name"]))
	level := strings.TrimSpace(valueToString(payload["level"]))
	amount, ok := valueToFloat(payload["amount"])
	if !ok || account == "" || activityName == "" || level == "" {
		return AccountingRecord{}, false
	}

	parseSource := strings.TrimSpace(valueToString(payload["parse_source"]))
	if parseSource == "" {
		if parseStatus == "standard_ok" {
			parseSource = "standard_rule"
		} else {
			parseSource = "llm_fallback"
		}
	}

	return AccountingRecord{
		ParseStatus:  parseStatus,
		ParseSource:  parseSource,
		Account:      account,
		Amount:       amount,
		ActivityName: activityName,
		Level:        level,
	}, true
}

func firstObject(raw string) map[string]any {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	return decoded
}

func objectFromAny(value any) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		return typed
	case string:
		return firstObject(typed)
	default:
		return nil
	}
}

func PickChat(chat *TelegramChat) map[string]any {
	if chat == nil {
		return nil
	}

	return map[string]any{
		"id":       chat.ID,
		"type":     emptyToNil(chat.Type),
		"title":    emptyToNil(chat.Title),
		"username": emptyToNil(chat.Username),
	}
}

func PickUser(user *TelegramUser) map[string]any {
	if user == nil {
		return nil
	}

	return map[string]any{
		"id":         user.ID,
		"is_bot":     user.IsBot,
		"username":   emptyToNil(user.Username),
		"first_name": emptyToNil(user.FirstName),
		"last_name":  emptyToNil(user.LastName),
	}
}

func HasMedia(message *TelegramMessage) bool {
	return message.Photo != nil ||
		message.Document != nil ||
		message.Video != nil ||
		message.Voice != nil ||
		message.Audio != nil ||
		message.Animation != nil
}

func messageDate(unixSeconds int64) any {
	if unixSeconds == 0 {
		return nil
	}
	return time.Unix(unixSeconds, 0).UTC().Format(time.RFC3339)
}

func replyToMessageID(message *TelegramMessageRef) any {
	if message == nil {
		return nil
	}
	return message.MessageID
}

func emptyToNil(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func valueToString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

func valueToFloat(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case string:
		cleaned := strings.TrimSpace(typed)
		if cleaned == "" {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(cleaned, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}
