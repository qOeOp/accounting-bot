package accountingbot

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type Command struct {
	Name string
	Args string
}

func ParseCommand(text string) (Command, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return Command{}, false
	}

	withoutSlash := strings.TrimPrefix(text, "/")
	nameEnd := strings.IndexAny(withoutSlash, " \n\t")
	name := withoutSlash
	args := ""
	if nameEnd >= 0 {
		name = withoutSlash[:nameEnd]
		args = strings.TrimSpace(withoutSlash[nameEnd+1:])
	}

	if at := strings.IndexByte(name, '@'); at >= 0 {
		name = name[:at]
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return Command{}, false
	}

	return Command{Name: name, Args: args}, true
}

func BuildCommandReply(command Command, update TelegramUpdate, picked PickedMessage, cfg Config, lastCozeResult string) (string, bool) {
	switch command.Name {
	case "start", "help", "debug":
		return debugHelpText(), true
	case "status":
		return statusText(update, picked, cfg), true
	case "inspect":
		return inspectText(command.Args, picked.Message, cfg), true
	case "last":
		return lastCozeText(lastCozeResult), true
	default:
		return "", false
	}
}

func debugHelpText() string {
	return strings.Join([]string{
		"Accounting bot debug commands:",
		"/status - show worker and chat config status",
		"/inspect <text> - show how a message would be filtered",
		"/last - show the latest Coze run for this chat",
		"/csv - show recent accounting records as CSV",
		"/help - show this help",
	}, "\n")
}

func statusText(update TelegramUpdate, picked PickedMessage, cfg Config) string {
	chatID := ""
	chatType := ""
	if picked.Message != nil && picked.Message.Chat != nil {
		chatID = strconv.FormatInt(picked.Message.Chat.ID, 10)
		chatType = picked.Message.Chat.Type
	}

	chatFilter := "all chats"
	chatAllowed := "yes"
	if cfg.TelegramChatID != "" {
		chatFilter = cfg.TelegramChatID
		if chatID != cfg.TelegramChatID {
			chatAllowed = "no"
		}
	}

	messageID := int64(0)
	if picked.Message != nil {
		messageID = picked.Message.MessageID
	}

	return strings.Join([]string{
		"Worker status: ok",
		"update_id: " + strconv.FormatInt(update.UpdateID, 10),
		"chat_id: " + emptyStatus(chatID),
		"chat_type: " + emptyStatus(chatType),
		"message_id: " + strconv.FormatInt(messageID, 10),
		"chat_filter: " + chatFilter,
		"chat_allowed: " + chatAllowed,
		"telegram_bot_token: " + setStatus(cfg.TelegramBotToken),
		"coze_url: " + setStatus(cfg.CozeWorkflowURL),
		"coze_token: " + setStatus(cfg.CozeAuthToken),
		"workflow_id: " + setStatus(cfg.CozeWorkflowID),
		"dedupe_ttl_seconds: " + strconv.Itoa(cfg.DedupeTTLSeconds),
	}, "\n")
}

func inspectText(text string, message *TelegramMessage, cfg Config) string {
	if strings.TrimSpace(text) == "" {
		return "Usage: /inspect <text>"
	}

	cleaned := CleanText(text)
	decision := EvaluateMessage(message, cleaned, cfg)

	return strings.Join([]string{
		"Inspect result:",
		"cleaned_text:",
		clip(cleaned, 800),
		"key_value_block: " + yesNo(IsKeyValueBlock(cleaned)),
		"action: " + decision.Action,
		"reason: " + decision.Reason,
	}, "\n")
}

func lastCozeText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "No Coze run has been recorded for this chat yet."
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return "Last Coze run exists, but it could not be decoded."
	}

	lines := []string{
		"Latest Coze run:",
		"status: " + valueString(decoded["status"]),
		"code: " + valueString(decoded["code"]),
		"message: " + emptyStatus(valueString(decoded["message"])),
		"update_id: " + valueString(decoded["update_id"]),
		"message_id: " + valueString(decoded["message_id"]),
		"execute_id: " + emptyStatus(valueString(decoded["execute_id"])),
	}
	debugURL := valueString(decoded["debug_url"])
	if debugURL == "" {
		lines = append(lines, "debug_url: not returned by Coze")
	} else {
		lines = append(lines, "debug_url: "+debugURL)
	}

	return strings.Join(lines, "\n")
}

func setStatus(value string) string {
	if strings.TrimSpace(value) == "" {
		return "missing"
	}
	return "set"
}

func emptyStatus(value string) string {
	if strings.TrimSpace(value) == "" {
		return "(empty)"
	}
	return value
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func valueString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case float64:
		if typed == float64(int64(typed)) {
			return strconv.FormatInt(int64(typed), 10)
		}
		return fmt.Sprint(typed)
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "..."
}
