# NJK 历史记忆原文召回（Memory Recall）设计文档

## 1. 目标概述

在现有 NJK 人格回复链路中，为门控模型新增 `memory` 决策分支，使 NJK 在遇到需要回忆历史具体事件、原话或细节的对话时，能够：

1. **一次门控同时完成决策与查询体生成**：门控（AI #1）输出 `action = "memory"` 及结构化 `memory_query`。
2. **结构化检索 + 双向外延窗口**：系统基于 PostgreSQL 索引查询命中锚点消息，并向前后展开上下文窗口、去重合并。
3. **续接同一会话吃 Prompt Cache 总结**：将召回原文续接到门控会话后作为第二轮 `user` 输入，复用第一轮前缀缓存，输出精炼的纯文本问答结论（不含冗长原文）。
4. **解耦人格回复**：将 `group_context` + 最近聊天记录 + 问答结论交给 NJK 人格模型（AI #3）生成最终群聊回复。

---

## 2. NJK Agent Loop 全路径状态机图

```mermaid
stateDiagram-v2
    [*] --> Triggered : 关键词 / @或Reply / 随机触发(非--test)

    Triggered --> LoadContext : 读取近期消息(10~30条) + 最新group_context

    LoadContext --> [*] : 无历史消息
    LoadContext --> GateDecision : 调用门控AI(system含group_context与当前时间)

    GateDecision --> GenerateTextReply : 门控失败/超时/降级 或 action=text
    GateDecision --> ExpandHistory : action=more_context
    GateDecision --> PickMeme : action=meme
    GateDecision --> PickSendFace : action=send_face
    GateDecision --> PickStickFace : action=stick_face
    GateDecision --> MemoryQueryCheck : action=memory

    ExpandHistory --> GenerateTextReply : 拉取30~50条近期消息

    PickMeme --> SendImage : 命中表情包
    PickMeme --> [*] : 无可用表情包

    PickSendFace --> SendFaceText : 命中face
    PickSendFace --> [*] : 无可用face

    PickStickFace --> SendEmojiLike : 命中face且有message_id
    PickStickFace --> SendFaceText : 命中face但缺message_id(降级发face)
    PickStickFace --> [*] : 无可用face

    MemoryQueryCheck --> GenerateTextReply : memory_query无效或全空(降级text)
    MemoryQueryCheck --> SearchDB : memory_query有效

    SearchDB --> RelaxSearch : 严格条件命中0条
    SearchDB --> ExpandWindows : 命中锚点消息

    RelaxSearch --> ExpandWindows : 放宽条件后命中锚点
    RelaxSearch --> MemoryMiss : 仍命中0条(短路跳过总结)

    ExpandWindows --> SummarizeMemory : 双向外延窗口 + 重叠合并\n续接门控会话(吃Prompt Cache)

    SummarizeMemory --> GenerateTextReply : 注入问答结论(不含原文)
    MemoryMiss --> GenerateTextReply : 注入“未查到相关历史记录”提示

    GenerateTextReply --> SendText : 人格模型(AI #3)生成回复(含多模态与回退)
    GenerateTextReply --> [*] : 生成结果为空

    SendText --> [*]
    SendImage --> [*]
    SendFaceText --> [*]
    SendEmojiLike --> [*]
```

---

## 3. 门控协议与 `memory_query` 定义

### 3.1 门控输出 JSON Schema

在现有 `njkGateDecision` 上扩展可选字段 `memory_query`（仅 `action == "memory"` 时填写）：

```json
{
  "action": "memory",
  "keywords": [],
  "memory_query": {
    "question": "需要从历史记录中查证的具体问题",
    "start_time": "2026-12-01 00:00",
    "end_time": "2026-12-02 15:00",
    "qq_ids": ["123456789"],
    "aliases": ["老王", "王哥"],
    "keywords": ["火锅", "聚餐"]
  }
}
```

字段约束：
- `question`：必填（为空则降级为 `text`），用于第二轮续接提问与最终注入人格模型。
- `start_time` / `end_time`：可选，支持 `YYYY-MM-DD HH:00`（精确到小时）、`YYYY-MM-DD`（仅日期，自动展开为当天 `00:00:00` ~ `23:59:59`）或留空 `""`（不限时间）；门控 `system_prompt` 中注入当前准确时间供相对时间换算。
- `qqs` / `aliases` / `keywords`：三个维度（时间、人物、关键词）各自均允许留空，非空维度之间以 `AND` 组合；仅当三个维度全部为空时才视为无效查询体并降级为 `text`。

### 3.2 门控 `system_prompt` 两阶段规则（保缓存）

为保证第二轮续接时 **100% 命中前缀 Prompt Cache**，第一轮与第二轮使用完全相同的 `system_prompt`，在规则中明确：
1. **高门槛触发**：日常闲聊优先 `text / meme / face / stick_face / more_context`；仅当对话明确涉及过去的具体事件、原话或细节，且当前上下文与已有记忆均无法回答时，才选 `memory`。
2. **两阶段输出规则**：第一轮做门控决策时只输出 JSON；若后续收到系统返回的历史查询结果，则不再输出 JSON，直接用纯文本简明回答 `question`。

---

## 4. 数据库检索与双向外延窗口

### 4.1 严格查询逻辑（基于结构化字段 + `idx_message_text_trgm`）

在当前群 `m.group_id = $groupID` 下，各非空维度以 `AND` 组合：

- **时间维度**（非空时生效）：`m."time" >= $start AND m."time" <= $end`
- **人物维度**（`qqs` 或 `aliases` 非空时生效，内部为 `OR`）：
  - 发送者：`m.sender_id = ANY($qqs)`
  - 被 @：`EXISTS (SELECT 1 FROM at_user a WHERE a.message_id = m.message_id AND a.user_id = ANY($qqs))`
  - 被回复：`EXISTS (SELECT 1 FROM message rm WHERE rm.message_id = m.reply_id AND rm.sender_id = ANY($qqs))`
  - 别名出现在正文：`m.text ILIKE ANY($aliasPatterns)`（只匹配干净的 `text`，不匹配含 CQ 码噪声的 `raw_message`）
- **关键词维度**（`keywords` 非空时生效）：`m.text ILIKE ANY($keywordPatterns)`

### 4.2 分级退化（防召回为 0）

当严格条件命中 0 条时，最多执行一次自动放宽：
1. 若同时有时间 + 人物 + 关键词：先放宽为「时间 + 关键词」（或无时间限制的「人物 + 关键词」）。
2. 若仍为 0 条：短路跳过第二轮总结，直接告知人格模型“未查到相关历史记录”。

### 4.3 锚点限流与双向外延窗口

1. **锚点限流**：按时间倒序最多取 `K = 5` 条命中消息作为锚点。
2. **双向外延**：对每个锚点消息，在同群内按时间向前取 `N = 5` 条、向后取 `N = 5` 条消息。
3. **去重合并**：将所有外延片段按 `message_id` 去重、按 `time ASC` 排序，把相邻/重叠的窗口合并成若干段连续对话片段（中间用 `---` 分隔），同时设置总消息条数上限（例如 60 条）控制 token。

---

## 5. 多轮续接与 AI Client 扩展

### 5.1 `AICompleter` 新增多轮接口

在 `internal/client/ai` 与 `internal/service/service.go` 中扩展：

```go
type ChatMessage struct {
    Role    string
    Content string
}

CompleteMessages(ctx context.Context, messages []ChatMessage, temperature *float64) (string, error)
```

### 5.2 第二轮续接消息构造

```text
[system]    门控提示词 + group_context + 当前时间          <-- 与第一轮完全一致（命中缓存）
[user]      当前最近聊天记录                                <-- 与第一轮完全一致（命中缓存）
[assistant] 第一轮门控输出的原始 JSON                        <-- 第一轮输出
[user]      以下是系统根据你的查询条件检索到的历史聊天片段：
            <合并后的外延窗口原文>

            请根据以上历史记录，直接用纯文本简明回答你刚才提出的问题：<question>。
            不要输出JSON，不要编造原文中不存在的细节。
```

### 5.3 注入第三轮 NJK 人格回复

将第二轮返回的精炼问答结论（不含历史原文）通过 `generateNJKTextReply` 现有的 `extraContextNote` 参数注入：

```text
【历史记忆查证结果】
问题：<question>
结论：<第二轮回答>
```

---

## 6. 涉及文件清单

| 文件 | 改动内容 |
| --- | --- |
| `internal/client/ai/ai.go` | 新增 `ChatMessage` 与 `CompleteMessages` 多轮文本补全方法 |
| `internal/client/pgstore/memory_recall.go` | 新增 `MemoryQueryParams`、三元组检索（含退化）、单锚点双向外延窗口查询 |
| `internal/service/njk_gate.go` | 新增 `njkGateActionMemory`、`njkMemoryQuery` 解析、更新门控 `system_prompt`（注入当前时间与两阶段规则）并保留原始 JSON 供续接 |
| `internal/service/memory_recall.go` | 实现检索编排、窗口去重合并、第二轮续接总结及短路兜底 |
| `internal/service/command_ai.go` | 在 `GenerateNJKReply` 中接入 `njkGateActionMemory` 分支，将问答结论传给 `generateNJKTextReply` |
| `internal/service/prompts.go` | 更新 `commandUpdateContext` 的 `SystemPrompt`，明确要求在 `group_context` 中保留群友 QQ 号与常用别名 |
| `internal/service/memory_recall_test.go` | 单元测试：门控 JSON 解析、时间解析、窗口去重合并、命中 0 条短路、多轮续接消息前缀一致性 |
