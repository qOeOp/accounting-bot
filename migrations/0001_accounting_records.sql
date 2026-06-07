CREATE TABLE IF NOT EXISTS accounting_records (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  update_id TEXT NOT NULL UNIQUE,
  chat_id TEXT NOT NULL,
  message_id TEXT NOT NULL,
  account TEXT NOT NULL,
  amount REAL NOT NULL,
  activity_name TEXT NOT NULL,
  level TEXT NOT NULL,
  parse_status TEXT NOT NULL,
  parse_source TEXT NOT NULL,
  coze_execute_id TEXT,
  coze_debug_url TEXT,
  raw_text TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_accounting_records_created_at
  ON accounting_records(created_at);

CREATE INDEX IF NOT EXISTS idx_accounting_records_chat_created_at
  ON accounting_records(chat_id, created_at);
