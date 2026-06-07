# Accounting Bot Worker

这个项目只做 Cloudflare Worker 中间层：

```text
Telegram 群消息
  -> Telegram Bot Webhook
  -> Cloudflare Worker
  -> 基础过滤 / 去重 / 清洗
  -> Coze Workflow
```

Coze Workflow 继续负责结构化解析、LLM 兜底和写入表格。
Worker 也会把 Coze 成功返回的四列表结果写入 Cloudflare D1，供 `/csv` 命令导出。

完整部署、迁移、更新和排障步骤见 [docs/RUNBOOK.md](docs/RUNBOOK.md)。
Coze 节点配置、规则解析代码和 LLM 提示词见 [docs/COZE_WORKFLOW.md](docs/COZE_WORKFLOW.md)。
开发记录见 [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md)。

## Worker 做什么

- 校验 Telegram webhook secret token
- 按 `update_id` 用 Cloudflare KV 去重
- 丢弃明显无用消息：服务消息、空文本、bot 消息、命令消息
- 明确保留多行键值对消息，例如 `平台名称：保利体育`、`会员账号: qqaazz123`
- 清洗文本：去掉不可见字符、统一换行、修剪首尾空白
- 把可能有用的消息转发给 Coze Workflow
- 保存 Coze 成功解析后的四列表记录到 Cloudflare D1
- 支持 Telegram 调试命令：`/status`、`/inspect`、`/last`、`/csv`

## Go 实现

业务逻辑用 Go 写在仓库根目录：

- `worker.go`：清洗、过滤、Coze payload
- `json.go`：Telegram JSON 解析和服务消息识别
- `cmd/worker/main.go`：Cloudflare Worker 的 WASM 入口

`src/index.js` 只负责加载 Go 编译出来的 WASM，不放业务规则。

## 过滤规则

过滤规则在 `worker.go`。

- `DropRules`：先执行，只放明显无用的硬丢弃规则
- `KeepRules`：后执行，只保留至少 2 行且至少 1 行是中/英文冒号键值对的消息

新增规则时，在对应数组里加一个 `{ name, match }` 对象即可，不需要改 webhook 主流程。

## 配置

先创建 KV，并把返回的 namespace id 填到 `wrangler.toml`：

```bash
wrangler kv namespace create DEDUPE_KV
wrangler kv namespace create DEDUPE_KV --preview
```

创建 D1，并把返回的 database id 填到 `wrangler.toml`：

```bash
wrangler d1 create accounting-bot-db
wrangler d1 migrations apply accounting-bot-db --remote
```

设置变量和密钥：

```bash
wrangler secret put TELEGRAM_SECRET_TOKEN
wrangler secret put TELEGRAM_BOT_TOKEN
wrangler secret put COZE_AUTH_TOKEN
wrangler secret put COZE_WORKFLOW_URL
```

如果你用的是 Coze Workflow API，而不是一个已经绑定好的 webhook URL，再设置：

```bash
wrangler secret put COZE_WORKFLOW_ID
```

可选：只接收指定 Telegram 群：

```bash
wrangler secret put TELEGRAM_CHAT_ID
```

## Coze 入参

如果设置了 `COZE_WORKFLOW_ID`，Worker 会发给 Coze：

```json
{
  "workflow_id": "your-workflow-id",
  "parameters": {
    "telegram_payload": "{\"source\":\"telegram\"}",
    "text": "午饭 36",
    "update_id": "123",
    "chat_id": "-100123",
    "message_id": "456"
  }
}
```

Coze Workflow 可以优先使用 `text`，需要更多 Telegram 上下文时解析 `telegram_payload`。

如果没有设置 `COZE_WORKFLOW_ID`，Worker 会直接把完整 payload POST 到 `COZE_WORKFLOW_URL`。

## 设置 Telegram Webhook

部署后，把 webhook 设置到 Worker URL，并带上同一个 secret token：

```bash
curl "https://api.telegram.org/bot$TELEGRAM_BOT_TOKEN/setWebhook" \
  -d "url=https://your-worker.your-subdomain.workers.dev" \
  -d "secret_token=$TELEGRAM_SECRET_TOKEN"
```

## 本地命令

```bash
make build
make test
make dev
make deploy
```

`wrangler dev` 和 `wrangler deploy` 会按 `wrangler.toml` 自动执行 `scripts/build-wasm.sh`。

构建脚本会把 Go 编译成 `build/worker.wasm`，并生成 `src/wasm_exec.js`。这两个都是构建产物，不提交到仓库。
