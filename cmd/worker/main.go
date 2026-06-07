//go:build js && wasm

package main

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"syscall/js"
	"time"

	bot "accountingbot"
)

func main() {
	js.Global().Set("handleTelegramWebhook", js.FuncOf(handleTelegramWebhook))
	select {}
}

func handleTelegramWebhook(_ js.Value, args []js.Value) any {
	request := args[0]
	env := js.ValueOf(nil)
	if len(args) > 1 {
		env = args[1]
	}

	return promise(func(resolve, reject js.Value) {
		response, err := handleRequest(request, env)
		if err != nil {
			reject.Invoke(err.Error())
			return
		}
		resolve.Invoke(response)
	})
}

func handleRequest(request js.Value, env js.Value) (js.Value, error) {
	method := request.Get("method").String()
	if method == "GET" || method == "HEAD" {
		if requestPath(request) == "/accounting-records.csv" {
			return csvDownloadResponse(request, env, method == "HEAD")
		}
		return jsonResponse(map[string]any{"ok": true, "service": "accounting-bot-worker"}, 200), nil
	}
	if method != "POST" {
		return jsonResponse(map[string]any{"ok": false, "error": "method_not_allowed"}, 405), nil
	}

	cfg := configFromEnv(env)
	if cfg.TelegramSecret != "" {
		secret := headersGet(request.Get("headers"), "X-Telegram-Bot-Api-Secret-Token")
		if secret != cfg.TelegramSecret {
			return jsonResponse(map[string]any{"ok": false, "error": "bad_telegram_secret"}, 401), nil
		}
	}

	textValue, err := await(request.Call("text"))
	if err != nil {
		return js.Value{}, err
	}

	update, err := bot.ParseUpdate([]byte(textValue.String()))
	if err != nil {
		return jsonResponse(map[string]any{"ok": false, "error": "bad_json"}, 400), nil
	}

	if processed, err := hasProcessedUpdate(env, update.UpdateID); err != nil {
		return js.Value{}, err
	} else if processed {
		return jsonResponse(map[string]any{"ok": true, "duplicate": true}, 200), nil
	}

	picked, ok := bot.PickMessage(update)
	if !ok {
		if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
			return js.Value{}, err
		}
		return jsonResponse(map[string]any{"ok": true, "dropped": true, "reason": "no_message"}, 200), nil
	}

	cleanedText := bot.CleanText(picked.Message.Text)
	if cleanedText == "" {
		cleanedText = bot.CleanText(picked.Message.Caption)
	}

	if command, ok := bot.ParseCommand(cleanedText); ok {
		if otherChat(picked.Message, cfg) {
			if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
				return js.Value{}, err
			}
			return jsonResponse(map[string]any{"ok": true, "dropped": true, "reason": "other_chat"}, 200), nil
		}

		lastCozeResult := ""
		if command.Name == "last" && picked.Message.Chat != nil {
			lastCozeResult, err = getLastCozeResult(env, picked.Message.Chat.ID)
			if err != nil {
				return js.Value{}, err
			}
		}
		if command.Name == "csv" || command.Name == "export" {
			response, err := csvCommandResponse(request, env, picked.Message, cfg)
			if err != nil {
				return js.Value{}, err
			}
			if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
				return js.Value{}, err
			}
			return response, nil
		}

		if reply, ok := bot.BuildCommandReply(command, update, picked, cfg, lastCozeResult); ok {
			if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
				return js.Value{}, err
			}
			return telegramSendMessageResponse(picked.Message, reply), nil
		}
	}

	decision := bot.EvaluateMessage(picked.Message, cleanedText, cfg)
	if decision.Action == "drop" {
		if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
			return js.Value{}, err
		}
		return jsonResponse(map[string]any{"ok": true, "dropped": true, "reason": decision.Reason}, 200), nil
	}

	payload := bot.BuildCozePayload(update, picked, cleanedText, decision)
	cozeResult, err := sendToCoze(cfg, payload)
	if err != nil {
		return js.Value{}, err
	}
	if !cozeResult.OK {
		return jsonResponse(map[string]any{
			"ok":      false,
			"error":   "coze_request_failed",
			"status":  cozeResult.Status,
			"code":    cozeResult.Code,
			"message": cozeResult.Message,
			"body":    bodyPreview(cozeResult.Body),
		}, 502), nil
	}
	logCozeResult(update, picked, cozeResult)
	logStorageError(rememberCozeResult(env, update, picked, cozeResult))
	logStorageError(writeAccountingRecord(env, update, picked, cleanedText, cozeResult))

	if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
		return js.Value{}, err
	}
	return jsonResponse(map[string]any{"ok": true, "forwarded": true}, 200), nil
}

type cozeResult struct {
	OK        bool
	Status    int
	Code      int
	CodeSet   bool
	Message   string
	Body      string
	DebugURL  string
	ExecuteID string
}

func sendToCoze(cfg bot.Config, payload map[string]any) (cozeResult, error) {
	if cfg.CozeWorkflowURL == "" {
		return cozeResult{OK: false, Status: 500, Body: "COZE_WORKFLOW_URL is not set"}, nil
	}

	body, err := json.Marshal(bot.BuildCozeRequestBody(cfg, payload))
	if err != nil {
		return cozeResult{}, err
	}

	headers := js.Global().Get("Object").New()
	headers.Set("Content-Type", "application/json")
	if cfg.CozeAuthToken != "" {
		headers.Set("Authorization", "Bearer "+cfg.CozeAuthToken)
	}

	init := js.Global().Get("Object").New()
	init.Set("method", "POST")
	init.Set("headers", headers)
	init.Set("body", string(body))

	response, err := await(js.Global().Call("fetch", cfg.CozeWorkflowURL, init))
	if err != nil {
		return cozeResult{}, err
	}

	result := cozeResult{
		OK:     response.Get("ok").Bool(),
		Status: response.Get("status").Int(),
	}
	text, err := await(response.Call("text"))
	if err != nil {
		return cozeResult{}, err
	}
	result.Body = text.String()
	if code, ok := jsonIntField(result.Body, "code"); ok {
		result.Code = code
		result.CodeSet = true
		if code != 0 {
			result.OK = false
		}
	}
	result.Message = jsonStringField(result.Body, "msg")
	if result.Message == "" {
		result.Message = jsonStringField(result.Body, "message")
	}
	result.DebugURL = jsonStringField(result.Body, "debug_url")
	result.ExecuteID = jsonStringField(result.Body, "execute_id")
	if result.OK {
		return result, nil
	}
	return result, nil
}

func bodyPreview(value string) string {
	if len(value) <= 1000 {
		return value
	}
	return value[:1000]
}

func jsonIntField(raw string, name string) (int, bool) {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return 0, false
	}

	switch value := decoded[name].(type) {
	case float64:
		return int(value), true
	case int:
		return value, true
	default:
		return 0, false
	}
}

func jsonStringField(raw string, name string) string {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return ""
	}

	value, ok := decoded[name].(string)
	if !ok {
		return ""
	}
	return value
}

func jsonBoolField(raw string, name string) (bool, bool) {
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return false, false
	}

	value, ok := decoded[name].(bool)
	return value, ok
}

func logCozeResult(update bot.TelegramUpdate, picked bot.PickedMessage, result cozeResult) {
	messageID := int64(0)
	if picked.Message != nil {
		messageID = picked.Message.MessageID
	}

	entry := map[string]any{
		"event":      "coze_workflow_result",
		"update_id":  update.UpdateID,
		"message_id": messageID,
		"status":     result.Status,
		"code":       result.Code,
		"message":    result.Message,
		"debug_url":  result.DebugURL,
		"execute_id": result.ExecuteID,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	js.Global().Get("console").Call("log", string(raw))
}

func rememberCozeResult(env js.Value, update bot.TelegramUpdate, picked bot.PickedMessage, result cozeResult) error {
	if picked.Message == nil || picked.Message.Chat == nil {
		return nil
	}

	kv := envBinding(env, "DEDUPE_KV")
	if kv.IsUndefined() || kv.IsNull() {
		return nil
	}

	entry := map[string]any{
		"update_id":  update.UpdateID,
		"message_id": picked.Message.MessageID,
		"status":     result.Status,
		"code":       result.Code,
		"message":    result.Message,
		"debug_url":  result.DebugURL,
		"execute_id": result.ExecuteID,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	options := js.Global().Get("Object").New()
	options.Set("expirationTtl", 604800)
	_, err = await(kv.Call("put", lastCozeKey(picked.Message.Chat.ID), string(raw), options))
	return err
}

func getLastCozeResult(env js.Value, chatID int64) (string, error) {
	kv := envBinding(env, "DEDUPE_KV")
	if kv.IsUndefined() || kv.IsNull() {
		return "", nil
	}

	value, err := await(kv.Call("get", lastCozeKey(chatID)))
	if err != nil {
		return "", err
	}
	if value.IsUndefined() || value.IsNull() {
		return "", nil
	}
	return value.String(), nil
}

func lastCozeKey(chatID int64) string {
	return "coze-last:" + strconv.FormatInt(chatID, 10)
}

func otherChat(message *bot.TelegramMessage, cfg bot.Config) bool {
	if cfg.TelegramChatID == "" {
		return false
	}
	if message == nil || message.Chat == nil {
		return true
	}
	return strconv.FormatInt(message.Chat.ID, 10) != cfg.TelegramChatID
}

func logStorageError(err error) {
	if err == nil {
		return
	}
	js.Global().Get("console").Call("warn", "storage write failed: "+err.Error())
}

func logCSVEvent(event string, message *bot.TelegramMessage, fields map[string]any) {
	entry := map[string]any{
		"event": event,
	}
	if message != nil {
		entry["message_id"] = message.MessageID
		if message.Chat != nil {
			entry["chat_id"] = message.Chat.ID
		}
	}
	for key, value := range fields {
		entry[key] = value
	}

	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	js.Global().Get("console").Call("log", string(raw))
}

func logCSVDownload(chatID int64, rows int) {
	entry := map[string]any{
		"event":   "csv_download",
		"chat_id": chatID,
		"rows":    rows,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	js.Global().Get("console").Call("log", string(raw))
}

func writeAccountingRecord(env js.Value, update bot.TelegramUpdate, picked bot.PickedMessage, cleanedText string, result cozeResult) error {
	if picked.Message == nil || picked.Message.Chat == nil {
		return nil
	}

	record, ok := bot.ExtractAccountingRecord(result.Body)
	if !ok {
		return nil
	}

	db := envBinding(env, "ACCOUNTING_DB")
	if db.IsUndefined() || db.IsNull() {
		return nil
	}

	statement := db.Call("prepare", `
		INSERT OR IGNORE INTO accounting_records (
			update_id,
			chat_id,
			message_id,
			account,
			amount,
			activity_name,
			level,
			parse_status,
			parse_source,
			coze_execute_id,
			coze_debug_url,
			raw_text
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	_, err := await(statement.Call(
		"bind",
		strconv.FormatInt(update.UpdateID, 10),
		strconv.FormatInt(picked.Message.Chat.ID, 10),
		strconv.FormatInt(picked.Message.MessageID, 10),
		record.Account,
		record.Amount,
		record.ActivityName,
		record.Level,
		record.ParseStatus,
		record.ParseSource,
		result.ExecuteID,
		result.DebugURL,
		cleanedText,
	).Call("run"))
	return err
}

func csvCommandResponse(request js.Value, env js.Value, message *bot.TelegramMessage, cfg bot.Config) (js.Value, error) {
	if message == nil || message.Chat == nil {
		return telegramSendMessageResponse(message, "No chat found for CSV export."), nil
	}

	rows, err := listAccountingRecords(env, message.Chat.ID, 20)
	if err != nil {
		return js.Value{}, err
	}
	if len(rows) == 0 {
		logCSVEvent("csv_command_empty", message, map[string]any{"rows": 0})
		return telegramSendMessageResponse(message, "No accounting records have been stored for this chat yet."), nil
	}

	token, ok, err := rememberCSVExport(env, message.Chat.ID)
	if err != nil {
		return js.Value{}, err
	}
	if ok {
		documentURL := publicURL(request, "/accounting-records.csv?token="+url.QueryEscape(token))
		csvText := bot.BuildAccountingCSV(rows)
		if cfg.TelegramBotToken != "" {
			result, err := sendTelegramDocument(cfg, message, csvText)
			if err != nil {
				return js.Value{}, err
			}
			if result.OK {
				logCSVEvent("csv_command_sent", message, map[string]any{"rows": len(rows), "mode": "active_upload_document", "status": result.Status})
				return jsonResponse(map[string]any{"ok": true, "csv_sent": true}, 200), nil
			}

			logCSVEvent("csv_command_failed", message, map[string]any{
				"rows":        len(rows),
				"mode":        "active_upload_document",
				"status":      result.Status,
				"description": result.Description,
			})
			return telegramSendMessageResponse(message, "CSV export failed: "+result.Description+"\nDownload link:\n"+documentURL), nil
		}

		logCSVEvent("csv_command_link", message, map[string]any{"rows": len(rows), "mode": "download_link"})
		return telegramSendMessageResponse(message, "CSV download link:\n"+documentURL), nil
	}

	csvText := bot.BuildAccountingCSV(rows)
	reply := "Recent accounting records CSV:\n" + csvText
	if len(reply) > 3900 {
		reply = reply[:3900] + "\n..."
	}
	return telegramSendMessageResponse(message, reply), nil
}

type telegramAPIResult struct {
	OK          bool
	Status      int
	Description string
	Body        string
}

func sendTelegramDocument(cfg bot.Config, message *bot.TelegramMessage, csvText string) (telegramAPIResult, error) {
	formData := js.Global().Get("FormData").New()
	formData.Call("append", "chat_id", strconv.FormatInt(message.Chat.ID, 10))
	formData.Call("append", "caption", "accounting-records.csv")
	if message.MessageID != 0 {
		replyParameters, err := json.Marshal(map[string]any{
			"message_id": message.MessageID,
		})
		if err != nil {
			return telegramAPIResult{}, err
		}
		formData.Call("append", "reply_parameters", string(replyParameters))
	}

	parts := js.Global().Get("Array").New()
	parts.Call("push", "\ufeff"+csvText)
	blobOptions := js.Global().Get("Object").New()
	blobOptions.Set("type", "text/csv; charset=utf-8")
	blob := js.Global().Get("Blob").New(parts, blobOptions)
	formData.Call("append", "document", blob, "accounting-records.csv")

	init := js.Global().Get("Object").New()
	init.Set("method", "POST")
	init.Set("body", formData)

	response, err := await(js.Global().Call("fetch", "https://api.telegram.org/bot"+cfg.TelegramBotToken+"/sendDocument", init))
	if err != nil {
		return telegramAPIResult{}, err
	}

	text, err := await(response.Call("text"))
	if err != nil {
		return telegramAPIResult{}, err
	}

	result := telegramAPIResult{
		Status: response.Get("status").Int(),
		Body:   text.String(),
	}
	result.OK = response.Get("ok").Bool()
	if telegramOK, ok := jsonBoolField(result.Body, "ok"); ok {
		result.OK = telegramOK
	}
	result.Description = jsonStringField(result.Body, "description")
	if result.Description == "" && !result.OK {
		result.Description = bodyPreview(result.Body)
	}
	return result, nil
}

func listAccountingRecords(env js.Value, chatID int64, limit int) ([]bot.AccountingCSVRow, error) {
	db := envBinding(env, "ACCOUNTING_DB")
	if db.IsUndefined() || db.IsNull() {
		return nil, nil
	}

	statement := db.Call("prepare", `
		SELECT created_at, account, amount, activity_name, level
		FROM accounting_records
		WHERE chat_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`)
	value, err := await(statement.Call("bind", strconv.FormatInt(chatID, 10), limit).Call("all"))
	if err != nil {
		return nil, err
	}

	results := value.Get("results")
	if results.IsUndefined() || results.IsNull() {
		return nil, nil
	}

	rows := make([]bot.AccountingCSVRow, 0, results.Get("length").Int())
	for index := 0; index < results.Get("length").Int(); index++ {
		row := results.Index(index)
		rows = append(rows, bot.AccountingCSVRow{
			CreatedAt:    jsString(row.Get("created_at")),
			Account:      jsString(row.Get("account")),
			Amount:       jsFloat(row.Get("amount")),
			ActivityName: jsString(row.Get("activity_name")),
			Level:        jsString(row.Get("level")),
		})
	}
	return rows, nil
}

func rememberCSVExport(env js.Value, chatID int64) (string, bool, error) {
	kv := envBinding(env, "DEDUPE_KV")
	if kv.IsUndefined() || kv.IsNull() {
		return "", false, nil
	}

	token := newExportToken()
	options := js.Global().Get("Object").New()
	options.Set("expirationTtl", 300)
	_, err := await(kv.Call("put", csvExportKey(token), strconv.FormatInt(chatID, 10), options))
	return token, true, err
}

func csvDownloadResponse(request js.Value, env js.Value, headOnly bool) (js.Value, error) {
	token := queryParam(request, "token")
	if token == "" {
		return textResponse("missing token", 403, "text/plain; charset=utf-8"), nil
	}

	chatID, ok, err := getCSVExportChatID(env, token)
	if err != nil {
		return js.Value{}, err
	}
	if !ok {
		return textResponse("invalid or expired token", 403, "text/plain; charset=utf-8"), nil
	}
	if headOnly {
		return csvResponse("", true), nil
	}

	rows, err := listAccountingRecords(env, chatID, 100)
	if err != nil {
		return js.Value{}, err
	}
	logCSVDownload(chatID, len(rows))

	return csvResponse(bot.BuildAccountingCSV(rows), false), nil
}

func getCSVExportChatID(env js.Value, token string) (int64, bool, error) {
	kv := envBinding(env, "DEDUPE_KV")
	if kv.IsUndefined() || kv.IsNull() {
		return 0, false, nil
	}

	value, err := await(kv.Call("get", csvExportKey(token)))
	if err != nil {
		return 0, false, err
	}
	if value.IsUndefined() || value.IsNull() {
		return 0, false, nil
	}

	chatID, err := strconv.ParseInt(strings.TrimSpace(value.String()), 10, 64)
	return chatID, err == nil, err
}

func csvExportKey(token string) string {
	return "csv-export:" + token
}

func newExportToken() string {
	crypto := js.Global().Get("crypto")
	if !crypto.IsUndefined() && !crypto.IsNull() {
		randomUUID := crypto.Get("randomUUID")
		if !randomUUID.IsUndefined() && !randomUUID.IsNull() {
			return crypto.Call("randomUUID").String()
		}
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

func jsString(value js.Value) string {
	if value.IsUndefined() || value.IsNull() {
		return ""
	}
	return value.String()
}

func jsFloat(value js.Value) float64 {
	if value.IsUndefined() || value.IsNull() {
		return 0
	}
	switch value.Type() {
	case js.TypeNumber:
		return value.Float()
	case js.TypeString:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value.String()), 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}

func telegramSendMessageResponse(message *bot.TelegramMessage, text string) js.Value {
	chatID := int64(0)
	messageID := int64(0)
	if message != nil {
		messageID = message.MessageID
		if message.Chat != nil {
			chatID = message.Chat.ID
		}
	}

	body := map[string]any{
		"method":                   "sendMessage",
		"chat_id":                  chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	if messageID != 0 {
		body["reply_parameters"] = map[string]any{
			"message_id": messageID,
		}
	}
	return jsonResponse(body, 200)
}

func telegramSendDocumentURLResponse(message *bot.TelegramMessage, documentURL string) js.Value {
	chatID := int64(0)
	messageID := int64(0)
	if message != nil {
		messageID = message.MessageID
		if message.Chat != nil {
			chatID = message.Chat.ID
		}
	}

	body := map[string]any{
		"method":   "sendDocument",
		"chat_id":  chatID,
		"document": documentURL,
		"caption":  "accounting-records.csv",
	}
	if messageID != 0 {
		body["reply_parameters"] = map[string]any{
			"message_id": messageID,
		}
	}
	return jsonResponse(body, 200)
}

func hasProcessedUpdate(env js.Value, updateID int64) (bool, error) {
	kv := envBinding(env, "DEDUPE_KV")
	if kv.IsUndefined() || kv.IsNull() {
		return false, nil
	}

	value, err := await(kv.Call("get", dedupeKey(updateID)))
	if err != nil {
		return false, err
	}
	return !value.IsUndefined() && !value.IsNull() && value.String() != "", nil
}

func markProcessedUpdate(env js.Value, updateID int64, cfg bot.Config) error {
	kv := envBinding(env, "DEDUPE_KV")
	if kv.IsUndefined() || kv.IsNull() {
		return nil
	}

	ttl := cfg.DedupeTTLSeconds
	if ttl <= 0 {
		ttl = 172800
	}

	options := js.Global().Get("Object").New()
	options.Set("expirationTtl", ttl)
	_, err := await(kv.Call("put", dedupeKey(updateID), "1", options))
	return err
}

func dedupeKey(updateID int64) string {
	return "telegram-update:" + strconv.FormatInt(updateID, 10)
}

func configFromEnv(env js.Value) bot.Config {
	ttl := 172800
	if value := envString(env, "DEDUPE_TTL_SECONDS"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			ttl = parsed
		}
	}

	return bot.Config{
		TelegramChatID:   envString(env, "TELEGRAM_CHAT_ID"),
		TelegramSecret:   envString(env, "TELEGRAM_SECRET_TOKEN"),
		TelegramBotToken: envString(env, "TELEGRAM_BOT_TOKEN"),
		CozeWorkflowURL:  envString(env, "COZE_WORKFLOW_URL"),
		CozeAuthToken:    envString(env, "COZE_AUTH_TOKEN"),
		CozeWorkflowID:   envString(env, "COZE_WORKFLOW_ID"),
		DedupeTTLSeconds: ttl,
	}
}

func envString(env js.Value, name string) string {
	value := envBinding(env, name)
	if value.IsUndefined() || value.IsNull() {
		return ""
	}
	return value.String()
}

func envBinding(env js.Value, name string) js.Value {
	if env.IsUndefined() || env.IsNull() {
		return js.ValueOf(nil)
	}
	return env.Get(name)
}

func headersGet(headers js.Value, name string) string {
	value := headers.Call("get", name)
	if value.IsUndefined() || value.IsNull() {
		return ""
	}
	return value.String()
}

func requestPath(request js.Value) string {
	parsed, err := url.Parse(request.Get("url").String())
	if err != nil {
		return ""
	}
	return parsed.Path
}

func queryParam(request js.Value, name string) string {
	parsed, err := url.Parse(request.Get("url").String())
	if err != nil {
		return ""
	}
	return parsed.Query().Get(name)
}

func publicURL(request js.Value, pathAndQuery string) string {
	parsed, err := url.Parse(request.Get("url").String())
	if err != nil {
		return pathAndQuery
	}
	return parsed.Scheme + "://" + parsed.Host + pathAndQuery
}

func await(promiseValue js.Value) (js.Value, error) {
	result := make(chan js.Value, 1)
	failure := make(chan js.Value, 1)

	then := js.FuncOf(func(_ js.Value, args []js.Value) any {
		result <- args[0]
		return nil
	})
	catch := js.FuncOf(func(_ js.Value, args []js.Value) any {
		failure <- args[0]
		return nil
	})
	promiseValue.Call("then", then).Call("catch", catch)

	select {
	case value := <-result:
		then.Release()
		catch.Release()
		return value, nil
	case err := <-failure:
		then.Release()
		catch.Release()
		return js.Value{}, js.Error{Value: err}
	}
}

func promise(run func(resolve, reject js.Value)) js.Value {
	var handler js.Func
	handler = js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve := args[0]
		reject := args[1]
		go func() {
			defer handler.Release()
			run(resolve, reject)
		}()
		return nil
	})

	return js.Global().Get("Promise").New(handler)
}

func jsonResponse(data map[string]any, status int) js.Value {
	body, _ := json.Marshal(data)

	headers := js.Global().Get("Object").New()
	headers.Set("Content-Type", "application/json; charset=utf-8")

	init := js.Global().Get("Object").New()
	init.Set("status", status)
	init.Set("headers", headers)

	return js.Global().Get("Response").New(string(body), init)
}

func csvResponse(csvText string, headOnly bool) js.Value {
	headers := js.Global().Get("Object").New()
	headers.Set("Content-Type", "text/csv; charset=utf-8")
	headers.Set("Content-Disposition", `attachment; filename="accounting-records.csv"`)

	init := js.Global().Get("Object").New()
	init.Set("status", 200)
	init.Set("headers", headers)

	if headOnly {
		return js.Global().Get("Response").New(js.ValueOf(nil), init)
	}
	return js.Global().Get("Response").New("\ufeff"+csvText, init)
}

func textResponse(text string, status int, contentType string) js.Value {
	headers := js.Global().Get("Object").New()
	headers.Set("Content-Type", contentType)

	init := js.Global().Get("Object").New()
	init.Set("status", status)
	init.Set("headers", headers)

	return js.Global().Get("Response").New(text, init)
}
