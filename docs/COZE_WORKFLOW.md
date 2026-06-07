# Coze Workflow Setup

这份文档记录 Coze 侧怎么搭工作流。当前目标很简单：

```text
Telegram 文本
  -> 标准解析代码节点
  -> 得到 WPS 表格需要的四列
  -> End 返回给 Worker
  -> Worker 写 Cloudflare D1
```

WPS 目标列：

```text
会员账号
上分金额
活动名称
上分级别
```

示例输入：

```text
平台名称：保利体育
会员账号: qqaazz123
人工上分：18
上分钱包：中心钱包
流水要求：5倍流水
活动名称：回归彩金
上分部门：BL105
```

示例输出：

```text
会员账号: qqaazz123
上分金额: 18
活动名称: 回归彩金
上分级别: BL105
```

`平台名称`、`上分钱包`、`流水要求` 暂时不进 WPS 四列表，只作为原始文本的一部分保留在 Coze 调试详情里。

## 1. Start 节点入参

在 Coze Workflow 的 Start 节点里添加这些输入：

```text
text
telegram_payload
update_id
chat_id
message_id
```

建议都先用 string 类型。

Worker 会把 Telegram 清洗后的文本放到 `text`。

## 2. 标准解析代码节点

在 Start 后面添加一个代码节点，命名为：

```text
标准解析
```

输入参数配置：

```text
text = Start.text
```

如果你的代码节点默认输入叫 `input`，也可以用：

```text
input = Start.text
```

下面的代码同时兼容 `params.text` 和 `params.input`。

输出参数不要保留默认的 `key0/key1/key2`。把默认输出删掉，只新增这些：

```text
parse_status    String
cleaned_text    String
account         String
amount          Number
activity_name   String
level           String
missing_fields  Array
```

如果你看到 `key0/key1/key2` 都是 null，说明输出参数还没改。Coze 代码节点只会显示你声明过的输出字段。

代码节点语言选 JavaScript/TypeScript，然后粘这段：

```ts
const FIELD_ALIASES: Record<string, string> = {
    "会员账号": "account",
    "会员帐号": "account",
    "账号": "account",
    "帐号": "account",
    "人工上分": "amount",
    "上分金额": "amount",
    "金额": "amount",
    "活动名称": "activity_name",
    "活动": "activity_name",
    "上分级别": "level",
    "上分部门": "level",
    "级别": "level",
    "部门": "level",
};

const REQUIRED_FIELDS = ["account", "amount", "activity_name", "level"];

function cleanText(value: unknown): string {
    return String(value || "")
        .replace(/\r\n/g, "\n")
        .replace(/\r/g, "\n")
        .split("\n")
        .map((line) => line.trim())
        .filter((line) => line.length > 0)
        .join("\n");
}

function parseNumber(value: unknown): number | null {
    const text = String(value || "").replace(/[^\d.-]/g, "");
    if (text === "" || text === "-" || text === "." || text === "-.") {
        return null;
    }

    const numberValue = Number(text);
    return Number.isFinite(numberValue) ? numberValue : null;
}

async function main({ params }: Args): Promise<Output> {
    const text = cleanText(params.text || params.input);
    const row: Record<string, string | number | null> = {
        account: "",
        amount: null,
        activity_name: "",
        level: "",
    };

    for (const line of text.split("\n")) {
        const match = line.match(/^([^:：\n]{1,40})\s*[:：]\s*(.+)$/);
        if (!match) {
            continue;
        }

        const rawKey = match[1].trim();
        const rawValue = match[2].trim();
        const field = FIELD_ALIASES[rawKey];
        if (!field) {
            continue;
        }

        if (field === "amount") {
            row.amount = parseNumber(rawValue);
        } else {
            row[field] = rawValue;
        }
    }

    const missingFields = REQUIRED_FIELDS.filter((field) => {
        const value = row[field];
        return value === null || value === "";
    });

    return {
        parse_status: missingFields.length === 0 ? "standard_ok" : "needs_llm",
        cleaned_text: text,
        account: row.account,
        amount: row.amount,
        activity_name: row.activity_name,
        level: row.level,
        missing_fields: missingFields,
    };
}
```

正常输出应该类似：

```text
parse_status: standard_ok
account: qqaazz123
amount: 18
activity_name: 回归彩金
level: BL105
missing_fields: []
```

如果 `cleaned_text` 是空字符串，说明代码节点没有拿到输入。检查：

```text
代码节点输入 text 是否绑定了 Start.text
或者输入 input 是否绑定了 Start.text
```

## 3. 判断节点和统一输出

在标准解析节点后添加判断节点：

```text
标准解析.parse_status == "standard_ok"
```

分支：

```text
Yes -> 统一输出
No  -> LLM 兜底解析 -> 统一输出
统一输出 -> End
```

`统一输出` 是一个代码节点，负责把规则解析和 LLM 兜底整理成同一组字段。

输入参数建议：

```text
standard_parse_status = 标准解析.parse_status
standard_account = 标准解析.account
standard_amount = 标准解析.amount
standard_activity_name = 标准解析.activity_name
standard_level = 标准解析.level

llm_parse_status = LLM兜底解析.parse_status
llm_account = LLM兜底解析.account
llm_amount = LLM兜底解析.amount
llm_activity_name = LLM兜底解析.activity_name
llm_level = LLM兜底解析.level
```

代码：

```ts
async function main({ params }: Args): Promise<Output> {
    const useStandard = params.standard_parse_status === "standard_ok";

    return {
        parse_status: useStandard ? params.standard_parse_status : params.llm_parse_status,
        parse_source: useStandard ? "standard_rule" : "llm_fallback",
        account: useStandard ? params.standard_account : params.llm_account,
        amount: useStandard ? params.standard_amount : params.llm_amount,
        activity_name: useStandard ? params.standard_activity_name : params.llm_activity_name,
        level: useStandard ? params.standard_level : params.llm_level,
    };
}
```

## 4. End 节点先验证

End 只接 `统一输出`，返回：

```text
parse_status  = 统一输出.parse_status
parse_source  = 统一输出.parse_source
account       = 统一输出.account
amount        = 统一输出.amount
activity_name = 统一输出.activity_name
level         = 统一输出.level
```

然后在 Telegram 群发标准格式消息，再发：

```text
/last
```

打开 `debug_url` 看代码节点输出。

## 5. LLM 兜底节点

LLM 只兜底已经通过 Worker 的消息。也就是说，消息仍然必须是：

```text
至少 2 行
至少 1 行是中/英文冒号键值对
```

像 `qqaazz123 回归彩金 上分18 级别BL105` 这种单行普通文本会被 Worker 丢弃，不会进入 Coze。

LLM 节点输入：

```text
text = Start.text
missing_fields = 标准解析.missing_fields
```

提示词：

```text
你是一个严格的信息抽取器。请把 Telegram 文本解析成 WPS 表格的一行。

只输出 JSON，不要输出 Markdown，不要解释。

目标字段：
- account: 会员账号
- amount: 上分金额，数字；无法确定时填 null
- activity_name: 活动名称
- level: 上分级别；如果文本里是“上分部门”，也填到 level
- parse_status: llm_ok 或 needs_review
- missing_fields: 缺失字段数组

不要编造不存在的信息。
如果 account、amount、activity_name、level 任意一个缺失，parse_status 必须是 needs_review。

输入文本：
{{text}}

规则解析缺失字段：
{{missing_fields}}

输出 JSON 结构：
{
  "parse_status": "llm_ok",
  "account": "",
  "amount": null,
  "activity_name": "",
  "level": "",
  "missing_fields": []
}
```

温度建议：

```text
0 或 0.1
```

## 6. Worker 写 D1

等标准解析和 LLM 兜底都验证成功后，先保持 End 输出统一字段。Worker 会读取 End 返回结果并写入 Cloudflare D1。

End 需要返回：

```text
parse_status
parse_source
account
amount
activity_name
level
```

Worker 只入库：

```text
parse_status = standard_ok
parse_status = llm_ok
```

`needs_review` 不会进入 `/csv`。

Telegram 里可以用：

```text
/csv
```

下载当前群最近 20 条成功入库记录的 CSV 文件。Worker 会生成一个 5 分钟有效的下载链接，并优先使用 Worker secret 里的 `TELEGRAM_BOT_TOKEN` 主动发送 `accounting-records.csv`。

以后如果还要接 WPS/飞书/表格节点，可以直接映射同一组字段：

```text
会员账号   account
上分金额   amount
活动名称   activity_name
上分级别   level
```

## 7. 怎么改规则

新增别名只改代码顶部：

```ts
FIELD_ALIASES["会员名"] = "account";
FIELD_ALIASES["彩金名称"] = "activity_name";
FIELD_ALIASES["上级"] = "level";
```

如果以后 WPS 表格要新增列，再新增输出参数、代码返回字段、表格映射。
