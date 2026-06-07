//go:build js && wasm

package main

import (
	"encoding/json"
	"strconv"
	"syscall/js"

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
	if method == "GET" {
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
			"ok":     false,
			"error":  "coze_request_failed",
			"status": cozeResult.Status,
			"body":   cozeResult.Body,
		}, 502), nil
	}

	if err := markProcessedUpdate(env, update.UpdateID, cfg); err != nil {
		return js.Value{}, err
	}
	return jsonResponse(map[string]any{"ok": true, "forwarded": true}, 200), nil
}

type cozeResult struct {
	OK     bool
	Status int
	Body   string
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
	if result.OK {
		return result, nil
	}

	text, err := await(response.Call("text"))
	if err != nil {
		return cozeResult{}, err
	}
	result.Body = text.String()
	if len(result.Body) > 1000 {
		result.Body = result.Body[:1000]
	}
	return result, nil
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
