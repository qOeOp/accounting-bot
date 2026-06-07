# Accounting Bot Runbook

这份文档用于换电脑、换 Cloudflare 账号、换 Coze 工作流、换 Telegram bot 时重新搭建整条链路。

```text
Telegram 群消息
  -> Telegram Bot Webhook
  -> Cloudflare Worker
  -> 过滤 / 去重 / 清洗
  -> Coze Workflow
  -> 表格或后续系统
```

## 1. 准备账号和工具

需要准备：

- Telegram bot token：从 BotFather 创建 bot 后获得。
- Cloudflare 账号：用于部署 Worker 和 KV。
- Cloudflare D1：用于保存 Coze 成功解析后的四列表记录。
- Coze Personal Access Token：用于 Worker 调用 Coze API。
- Coze workflow_id：从工作流编辑页 URL 里复制。
- Node.js/npm：用于 `npx wrangler`。
- Go：用于编译 Worker WASM。

本机检查：

```bash
node --version
npm --version
go version
```

Wrangler 不一定要全局安装，后续统一用：

```bash
npx wrangler ...
```

## 2. Coze 设置

在 Coze 里创建一个 Workflow，并发布。

节点配置、标准解析代码和 LLM 提示词见 [COZE_WORKFLOW.md](COZE_WORKFLOW.md)。

Start 节点至少保留这些入参：

```text
text
telegram_payload
update_id
chat_id
message_id
```

建议类型都先用 string。Worker 会优先把清洗后的群消息放到 `text`，完整上下文放到 `telegram_payload`。

工作流可以继续做：

```text
LLM 解析
  -> 结构化字段
  -> End 节点返回统一四列表结果
```

Worker 会读取 Coze End 返回里的这些字段并写入 D1：

```text
parse_status
parse_source
account
amount
activity_name
level
```

其中 `parse_status` 必须是 `standard_ok` 或 `llm_ok` 才会入库；`needs_review` 不会写入 CSV 账本。

获取 `workflow_id`：

```text
打开工作流编辑页
复制 URL 里的 workflow_id 参数
```

例如：

```text
https://www.coze.cn/work_flow?space_id=xxx&workflow_id=7648639642480787496
```

这里的 `7648639642480787496` 就是 `COZE_WORKFLOW_ID`。

获取 Coze Personal Access Token：

```text
Coze / 扣子
  -> 开放平台 / API
  -> 个人访问令牌 / Personal Access Tokens
  -> 创建令牌
```

保存 `pat_...` 本体，不要在 Worker secret 里加 `Bearer `。

国内版 Coze API URL 通常是：

```text
https://api.coze.cn/v1/workflow/run
```

国际版通常是：

```text
https://api.coze.com/v1/workflow/run
```

以 Coze 后台给出的调用地址为准。

## 3. Cloudflare 首次部署

登录 Cloudflare：

```bash
cd /Users/vx/GolandProjects/accounting-bot
npx wrangler login
```

创建 KV namespace：

```bash
npx wrangler kv namespace create DEDUPE_KV
npx wrangler kv namespace create DEDUPE_KV --preview
```

把命令输出里的 `id` 和 `preview_id` 填到 `wrangler.toml`：

```toml
[[kv_namespaces]]
binding = "DEDUPE_KV"
id = "真实 namespace id"
preview_id = "真实 preview namespace id"
```

创建 D1 数据库：

```bash
npx wrangler d1 create accounting-bot-db
```

把命令输出里的 `database_id` 填到 `wrangler.toml`：

```toml
[[d1_databases]]
binding = "ACCOUNTING_DB"
database_name = "accounting-bot-db"
database_id = "真实 database id"
```

应用 D1 migration：

```bash
npx wrangler d1 migrations apply accounting-bot-db --remote
```

生成 Telegram webhook secret：

```bash
export TELEGRAM_SECRET_TOKEN="$(openssl rand -hex 32)"
```

设置 Worker secrets：

```bash
printf "%s" "$TELEGRAM_SECRET_TOKEN" | npx wrangler secret put TELEGRAM_SECRET_TOKEN
printf "%s" "你的 Coze PAT" | npx wrangler secret put COZE_AUTH_TOKEN
printf "%s" "你的 Coze Workflow API URL" | npx wrangler secret put COZE_WORKFLOW_URL
printf "%s" "你的 workflow_id" | npx wrangler secret put COZE_WORKFLOW_ID
```

可选：只接收指定群：

```bash
printf "%s" "-100xxxxxxxxxx" | npx wrangler secret put TELEGRAM_CHAT_ID
```

部署：

```bash
go test ./...
make build
npx wrangler deploy
```

部署成功后记录 Worker URL，例如：

```text
https://accounting-bot-worker.future-vincent.workers.dev
```

健康检查：

```bash
curl -sS "https://accounting-bot-worker.future-vincent.workers.dev"
```

正常返回：

```json
{"ok":true,"service":"accounting-bot-worker"}
```

## 4. Telegram 设置

创建 bot：

```text
BotFather
  -> /newbot
  -> 复制 TELEGRAM_BOT_TOKEN
```

让 bot 能收到群里所有消息：

```text
BotFather
  -> /setprivacy
  -> 选择 bot
  -> Disable
```

如果之前已经把 bot 加进群，改完隐私后建议把 bot 移出群再重新加回去。也可以把 bot 设置为群管理员。

本地设置变量：

```bash
export TELEGRAM_BOT_TOKEN="BotFather 给的 token"
export WORKER_URL="https://你的-worker.workers.dev"
```

先检查 token：

```bash
curl -sS "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/getMe"
```

正常应该返回：

```json
{"ok":true,"result":{...}}
```

设置 webhook：

```bash
curl -sS -X POST "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/setWebhook" \
  -d "url=${WORKER_URL}" \
  -d "secret_token=${TELEGRAM_SECRET_TOKEN}" \
  --data-urlencode 'allowed_updates=["message","edited_message","channel_post","edited_channel_post"]' \
  -d "drop_pending_updates=true"
```

检查 webhook：

```bash
curl -sS "https://api.telegram.org/bot${TELEGRAM_BOT_TOKEN}/getWebhookInfo"
```

确认：

```text
url 是 Worker URL
allowed_updates 包含 message
last_error_message 为空
```

## 5. 验证整条链路

打开 Worker 实时日志：

```bash
npx wrangler tail
```

在 Telegram 群里发一条多行键值对文本。Worker 成功调用 Coze 后，日志里会出现：

```json
{
  "event": "coze_workflow_result",
  "update_id": 799519723,
  "message_id": 9,
  "status": 200,
  "execute_id": "7648652926176886847",
  "debug_url": "https://www.coze.cn/work_flow?execute_id=..."
}
```

打开 `debug_url` 可以看这次 Coze 工作流的执行详情。日志里如果看到 `\u0026`，把它当成 `&` 即可。

也可以直接在 Telegram 群里用调试命令：

```text
/help
/status
/inspect 平台名称：保利体育
会员账号: qqaazz123
/last
/csv
```

命令说明：

- `/help`：显示可用调试命令。
- `/status`：显示当前 Worker、群、Coze 配置是否已设置。不会显示 token 或 secret 值。
- `/inspect <text>`：只检查这段文本会被怎么清洗和过滤，不会调用 Coze。
- `/last`：显示当前群最近一次 Coze 调用的 `execute_id` 和 `debug_url`。
- `/csv`：返回当前群最近 20 条成功入库记录的 CSV 文件。Worker 会生成 5 分钟有效的下载链接，并优先使用 `TELEGRAM_BOT_TOKEN` 主动调用 Telegram `sendDocument`，通过 multipart 直接上传 CSV 文件。

如果 `TELEGRAM_BOT_TOKEN` 不正确，Telegram 会返回类似 `Bad Request: chat not found`。这通常表示 Worker secret 里的 bot token 不是当前 webhook 群里的 bot。重新用 BotFather 里对应 bot 的 token 执行：

```bash
npx wrangler secret put TELEGRAM_BOT_TOKEN
```

粘贴 `@future_accounting_bot` 的完整 token 后，再发 `/csv` 测试。

也可以手动绕过 Telegram 测 Worker：

```bash
TEST_UPDATE_ID=$(date +%s)

curl -i -sS -X POST "$WORKER_URL" \
  -H "Content-Type: application/json" \
  -H "X-Telegram-Bot-Api-Secret-Token: $TELEGRAM_SECRET_TOKEN" \
  -d "{
    \"update_id\": ${TEST_UPDATE_ID},
    \"message\": {
      \"message_id\": 1,
      \"date\": 1780843000,
      \"chat\": {\"id\": -1001, \"type\": \"supergroup\", \"title\": \"manual-test\"},
      \"from\": {\"id\": 1, \"is_bot\": false, \"first_name\": \"test\"},
      \"text\": \"午饭 36\"
    }
  }"
```

## 6. 日常更新代码

只改过滤、清洗、payload 等 Worker 代码时：

```bash
cd /Users/vx/GolandProjects/accounting-bot
go test ./...
make build
npx wrangler deploy
```

不需要重新设置 Telegram webhook，只要 Worker URL 和 `TELEGRAM_SECRET_TOKEN` 没变。

如果新增或修改了 D1 migration：

```bash
npx wrangler d1 migrations apply accounting-bot-db --remote
npx wrangler deploy
```

需要重新设置 webhook 的情况：

- 换了 Telegram bot。
- 换了 Worker URL。
- 重新生成了 `TELEGRAM_SECRET_TOKEN`。

需要重新设置 Worker secrets 的情况：

- 换了 Coze PAT。
- 换了 Coze workflow_id。
- 换了 Coze API URL。
- 换了允许接收的 Telegram 群。

修改 secret 示例：

```bash
printf "%s" "新的值" | npx wrangler secret put SECRET_NAME
```

Cloudflare secret 不要写进代码或提交到 git。

## 7. 换环境迁移

换电脑但 Cloudflare/Coze/Telegram 都不变：

```bash
git clone ...
cd accounting-bot
npx wrangler login
go test ./...
npx wrangler deploy
```

换 Cloudflare 账号：

```text
1. npx wrangler login
2. 重新创建 DEDUPE_KV
3. 重新创建 accounting-bot-db
4. 更新 wrangler.toml 里的 KV id、preview_id 和 D1 database_id
5. npx wrangler d1 migrations apply accounting-bot-db --remote
6. 重新设置所有 wrangler secrets
7. npx wrangler deploy
8. 用新的 Worker URL 重新 setWebhook
```

换 Coze 工作流：

```text
1. 新工作流保留 Start 入参
2. 发布工作流
3. 复制新的 workflow_id
4. wrangler secret put COZE_WORKFLOW_ID
5. 如果 API 地址变了，也更新 COZE_WORKFLOW_URL
6. 发 Telegram 测试消息
7. 在 wrangler tail 里打开新的 debug_url
```

换 Telegram bot：

```text
1. BotFather 创建新 bot
2. /setprivacy Disable
3. 把新 bot 加进群
4. export TELEGRAM_BOT_TOKEN="新 token"
5. 确认 getMe 成功
6. 用同一个 WORKER_URL 和 TELEGRAM_SECRET_TOKEN 重新 setWebhook
```

## 8. 当前过滤规则

过滤规则在 `worker.go`。

当前 DropRules 会丢弃：

```text
其他群消息
bot 消息
服务消息
空文本
命令消息
```

当前 KeepRules 会保留：

```text
至少 2 行
至少 1 行是中/英文冒号键值对
```

也就是说 `qqaazz123 回归彩金 上分18 级别BL105` 这种单行普通文本不会进 Coze。
`会员账号: qqaazz123\n人工上分：18` 这种多行键值对文本会进 Coze。

当前去重是按 Telegram `update_id` 去重，避免 Telegram 重试导致重复处理。它不是按文本内容去重；同一个人重复发同样文字，仍然会有不同 `update_id`。

## 9. 常见问题

`getMe` 返回 HTML 400：

```text
TELEGRAM_BOT_TOKEN 格式错了。正确格式是 数字:一长串字符，不要带 bot 前缀或 API URL。
```

`wrangler tail` 没有任何 POST：

```text
检查 webhook URL、BotFather /setprivacy、bot 是否在群里、是否重新加过群。
```

Worker 返回 `bad_telegram_secret`：

```text
setWebhook 用的 secret_token 和 Worker 里的 TELEGRAM_SECRET_TOKEN 不一致。
```

Worker 返回 `coze_request_failed` 或 Telegram webhookInfo 有 502：

```text
检查 COZE_WORKFLOW_URL、COZE_AUTH_TOKEN、COZE_WORKFLOW_ID。
确认 Coze workflow 已发布，Start 入参名称正确。
如果 HTTP 是 200 但 Coze body 里的 code 不是 0，Worker 也会当作 Coze 失败。
```

Coze 没有执行记录：

```text
先看 wrangler tail。
如果没有 coze_workflow_result，消息可能被 Worker 过滤了，或 Coze 请求失败。
如果有 coze_workflow_result，复制 debug_url 打开单次执行详情。
```

重复测试没有反应：

```text
手动 POST 时不要重复使用同一个 update_id。可以用 TEST_UPDATE_ID=$(date +%s)。
```
