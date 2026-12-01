# NJK 人格回复门控设计方案

## 1. 背景与目标

当前 NJK 人格回复（概率随机触发或关键词/`@` 触发）统一进入 `Service.GenerateNJKReply`，随机取最近 `10~30` 条消息直接调用主模型生成文字回复。

本次改造在主模型发言前增加一层基于 `freeAIClient` 的**轻量门控**：
- 先由 `freeAIClient` 根据纯文本上文输出一个动作权重分布（以及发表情包所需的检索关键词）。
- 后端按权重做加权随机抽样，路由到以下三个分支之一：
  1. **`text`（发文字）**：按原路径调用主模型生成文字回复。
  2. **`more_context`（更多上文）**：在更大的随机数范围内重新拉取更多历史消息，再调用主模型生成文字回复。
  3. **`meme`（发表情包）**：用门控生成的关键词检索 `meme` 表，取 Top 5 随机抽 1 张发送；若检索为空或文件缺失，附带“找表情包失败”的情境提示回退到主模型发文字。

不引入 `silent`（不回复）分支，保证触发后始终有产出。

---

## 2. 总体流程

```mermaid
flowchart TD
    A["触发 GenerateNJKReply"] --> B["随机取 10~30 条历史消息与图片"]
    B --> C{"历史为空?"}
    C -- 是 --> Z["返回 nil"]
    C -- 否 --> D["格式化纯文本历史，调用 freeAIClient 门控\n(单次超时 + 最多重试 N 次)"]
    D --> E{"门控成功且权重有效?"}
    E -- 否 --> T["分支: text\n原路径调用主模型(多模态)"]
    E -- 是 --> F["按 weights 加权随机抽样"]

    F -- text --> T
    F -- more_context --> M["在更大范围(如 40~80)重新取历史消息与图片"]
    M --> M1["调用主模型(多模态)生成文字"]

    F -- meme --> K{"meme_keywords 非空?"}
    K -- 否 --> TF["回退: text + 找图失败情境提示"]
    K -- 是 --> Q["pgstore: tsvector OR 检索 Top 5"]
    Q --> R{"命中且本地文件可读?"}
    R -- 是 --> S["随机抽 1 张 -> 返回 ImageURLs"]
    R -- 否 --> TF
    TF --> T2["调用主模型(多模态)生成文字"]
```

---

## 3. 门控输入与输出协议

### 3.1 输入
- **仅传纯文本**：复用 `formatStoredMessagesWithImages(history)` 拼接的文本历史，不传图片 URL，降低 `freeAIClient` 延迟与失败率。
- System Prompt 明确要求模型：
  - 结合当前群聊语境，评估“直接发文字”“需要看更多上文再说”“直接丢一张表情包”三个动作的相对权重（非负整数）。
  - 同时给出 `meme_keywords`（2~5 个简短中文/英文词，贴合表情包的文字、情绪、场景或画面特征），用于在抽中 `meme` 时直接检索，避免二次调用 LLM。
  - 只输出合法 JSON，不附加解释。

### 3.2 输出 JSON 格式

```json
{
  "weights": {
    "text": 60,
    "more_context": 20,
    "meme": 20
  },
  "meme_keywords": ["无语", "地铁", "老人"]
}
```

### 3.3 解析与容错规则
- 剥离可能存在的 Markdown 代码块包裹（如 ```` ```json ... ``` ````）及首尾非 JSON 字符（截取首个 `{` 到最后一个 `}`）。
- 权重校验：
  - 负数按 `0` 处理。
  - 若三个权重总和 `<= 0`，视为本次解析无效，触发重试。
- `meme_keywords` 清洗：
  - 过滤空串、纯标点；对包含空格的条目按空白拆分为单词并去重。
  - 若抽中 `meme` 但清洗后关键词为空，直接走“找表情包失败”回退流程。

---

## 4. 超时与重试策略

- **单次超时**：为每次门控请求创建独立 `context.WithTimeout(ctx, gateTimeout)`（建议默认 `8s`）。
- **重试次数**：最多重试 `2` 次（共最多 `3` 次尝试）。
- **可重试条件**：
  - `freeAIClient.Complete` 返回错误（含超时、网络波动、限流）。
  - 返回内容无法解析为合法 JSON 或权重总和 `<= 0`。
- **最终兜底**：
  - 若 `freeAIClient == nil` 或重试耗尽仍失败，记录日志并直接降级走 `text` 分支（原逻辑），不影响正常发言。

---

## 5. 三大分支详细设计

### 5.1 `text`（发文字）
- 直接复用首次拉取的 `history`（`10~30` 条消息与图片），执行现有主模型多模态回复链（含温度 `0.8~0.9` 与 5 次防复读重试）。

### 5.2 `more_context`（更多上文）
- 在更大范围内生成新的条数（建议 `urand.Range(40, 80)`，并保证大于首次条数）。
- 重新调用 `s.store.RecentMessageAndImages(ctx, cmdCtx.GroupID, expandedCount)`。
- 若重查失败，记录日志并降级复用首次 `history`；成功则用扩展后的 `history` 走主模型多模态回复链。
- 门控只执行一次，不循环。

### 5.3 `meme`（发表情包）

#### 1) 数据库检索（`OR` 语义 + GIN 索引）
`sql/create_njk_tables.sql` 中已建立 `idx_meme_keywords` 表达式 GIN 索引，查询必须复用**完全一致**的 `to_tsvector` 表达式才能命中索引：

```sql
WITH q AS (
    SELECT websearch_to_tsquery('pg_catalog.simple'::regconfig, $1) AS query
)
SELECT
    m.id,
    m.file_name,
    ts_rank(
        to_tsvector('pg_catalog.simple'::regconfig,
            COALESCE(m.ocr_words, '') || ' ' ||
            COALESCE(m.emotion_words, '') || ' ' ||
            COALESCE(m.scene_words, '') || ' ' ||
            COALESCE(m.visual_words, '')
        ),
        q.query
    ) AS rank
FROM meme m, q
WHERE to_tsvector('pg_catalog.simple'::regconfig,
    COALESCE(m.ocr_words, '') || ' ' ||
    COALESCE(m.emotion_words, '') || ' ' ||
    COALESCE(m.scene_words, '') || ' ' ||
    COALESCE(m.visual_words, '')
) @@ q.query
ORDER BY rank DESC, m.id DESC
LIMIT $2;
```

- 参数 `$1`：将清洗后的 `meme_keywords` 用 `" OR "` 拼接（例如 `"无语 OR 地铁 OR 老人"`）。使用 `websearch_to_tsquery` 可避免特殊字符引发 SQL 语法错误。
- 参数 `$2`：默认 `5`（取 Top 5）。
- 排序效果：命中关键词越多的表情包 `ts_rank` 越高，自然排在 Top 5 中；后端再从结果中随机抽取 1 张。

#### 2) 发送表情包
- 调用 `s.imageStore.ReadImage(selected.FileName)` 获取静态访问 URL。
- 返回 `&OutboundAction{GroupID: cmdCtx.GroupID, ImageURLs: []string{imageURL}}`，由现有 `handler/napcat` 发图链路直接发出。
- 若随机抽到的文件本地缺失，可顺次尝试 Top 5 中其余候选；若全部不可用，进入回退逻辑。

#### 3) 空结果回退（带情境发文字）
- 当 `meme_keywords` 为空、SQL 检索 0 命中、或 Top 5 本地文件均不可用时，回退到 `text` 分支调用主模型。
- 在传给主模型的 `userPrompt` 末尾追加情境提示（不修改 `SystemPrompt`），例如：
  ```text
  （补充情境：你本来想找一张关于「无语、地铁、老人」的表情包发出来，但翻了半天图库没找到合适的，只好改用文字回复。）
  ```
- 若关键词为空导致回退，则使用通用文案：
  ```text
  （补充情境：你本来想发一张表情包，但翻了半天图库没找到合适的，只好改用文字回复。）
  ```

---

## 6. 代码改动落点

| 文件 | 改动内容 |
| :--- | :--- |
| `internal/client/pgstore/pgstore.go` | 新增 `SearchMemesByKeywords(ctx, keywords []string, limit int) ([]model.Meme, error)`，封装 `OR` 拼接与 `tsvector` Top N 检索。 |
| `internal/service/prompts.go` | 新增门控专用的 `njkGateSystemPrompt`。 |
| `internal/service/njk_gate.go`（新建） | 门控结构体定义、JSON 解析与清洗、超时重试封装、加权随机抽样、表情包检索与回退情境拼接。 |
| `internal/service/command_ai.go` | 调整 `GenerateNJKReply` 接入 `njk_gate.go` 的三分支编排，复用现有的主模型生成辅助函数。 |
| `internal/service/njk_gate_test.go`（新建） | 覆盖 JSON 容错解析、超时重试与降级、加权抽样、`more_context` 扩展、`meme` 命中与空结果带情境回退等单测。 |

---

## 7. 可调参数清单

| 参数 | 建议默认值 | 说明 |
| :--- | :--- | :--- |
| 首次历史条数 | `10~30` | 保持现有范围 |
| `more_context` 历史条数 | `40~80` | 更大范围重新拉取 |
| 门控单次超时 | `8s` | 避免免费模型卡死回复链路 |
| 门控最大重试次数 | `2`（共 3 次尝试） | 覆盖偶发超时与格式错误 |
| 表情包召回数量 | Top `5` 随机抽 `1` | 兼顾相关性与多样性 |
