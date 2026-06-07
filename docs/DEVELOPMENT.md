# Development Notes

## 2026-06-08

新增 Cloudflare D1 账本存储和 Telegram `/csv` 导出命令。

Worker 变更：

- 新增 D1 binding：`ACCOUNTING_DB`
- 新增 D1 database：`accounting-bot-db`
- 新增 migration：`migrations/0001_accounting_records.sql`
- Coze 成功返回后，Worker 从响应里读取：
  - `parse_status`
  - `parse_source`
  - `account`
  - `amount`
  - `activity_name`
  - `level`
- 只有 `parse_status = standard_ok` 或 `parse_status = llm_ok` 会写入 D1。
- 新增 Telegram 命令：
  - `/csv`：返回当前群最近 20 条成功入库记录的 CSV 文件。
- `/csv` 使用短期下载 token 生成 CSV 下载 URL。
- 如果 Worker secret 里有正确的 `TELEGRAM_BOT_TOKEN`，Worker 会主动调用 Telegram `sendDocument`，用 multipart 表单直接上传 CSV 文件。
- 如果主动发送失败，Worker 会把 Telegram 错误和 5 分钟下载链接回到群里。

远程资源：

```text
D1 database_name: accounting-bot-db
D1 database_id: fb46476e-e43b-452e-b19c-4940b4b0c17f
Worker version: 4fa3cf04-2704-4023-978a-40487162af1f
```

已执行验证：

```bash
go test ./...
make build
npx wrangler d1 migrations apply accounting-bot-db --remote
npx wrangler d1 execute accounting-bot-db --remote --command "SELECT COUNT(*) AS count FROM accounting_records;"
npx wrangler deploy
curl -sS https://accounting-bot-worker.future-vincent.workers.dev
```

当前 D1 里 `chat_id = -5181672805` 有 3 条测试记录。

CSV 调试记录：

- 2026-06-08 tail 看到 `/csv` 已进入 Worker，D1 查到 3 条记录，但 Telegram 主动 `sendDocument` 返回 `Bad Request: chat not found`。
- 这表示线上 `TELEGRAM_BOT_TOKEN` secret 不是当前 webhook 群里的 bot token，或该 bot 不在这个群。
- 修复方式：用 BotFather 里 `@future_accounting_bot` 的 token 重新执行 `npx wrangler secret put TELEGRAM_BOT_TOKEN`。
- token 修好后，URL 方式返回 `Bad Request: failed to get HTTP URL content`。
- 已改为 multipart 文件上传，tail 验证成功：`csv_command_sent`，`mode = active_upload_document`，`status = 200`。
