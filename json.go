package accountingbot

import (
	"encoding/json"
)

var serviceFieldNames = []string{
	"new_chat_members",
	"left_chat_member",
	"new_chat_title",
	"new_chat_photo",
	"delete_chat_photo",
	"group_chat_created",
	"supergroup_chat_created",
	"channel_chat_created",
	"message_auto_delete_timer_changed",
	"migrate_to_chat_id",
	"migrate_from_chat_id",
	"pinned_message",
	"forum_topic_created",
	"forum_topic_edited",
	"forum_topic_closed",
	"forum_topic_reopened",
	"general_forum_topic_hidden",
	"general_forum_topic_unhidden",
	"video_chat_scheduled",
	"video_chat_started",
	"video_chat_ended",
	"video_chat_participants_invited",
}

func ParseUpdate(raw []byte) (TelegramUpdate, error) {
	var update TelegramUpdate
	err := json.Unmarshal(raw, &update)
	return update, err
}

func (message *TelegramMessage) UnmarshalJSON(raw []byte) error {
	type telegramMessage TelegramMessage

	var decoded telegramMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}

	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}

	decoded.ServiceFields = map[string]any{}
	for _, name := range serviceFieldNames {
		if value, ok := fields[name]; ok {
			decoded.ServiceFields[name] = value
		}
	}

	*message = TelegramMessage(decoded)
	return nil
}

func MustJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(raw)
}
