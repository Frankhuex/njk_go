# Group Context 实现方案

## 1. 目标概述

为每个群维护一份随聊天演进的长期上下文记忆 `group_context`：

- **读链路**：
  - 每次 NJK 人格回复（关键词触发、@ / reply 触发、随机触发）生成文本回复时，实时读取该群最新一版 `group_context`，附加简短前导后注入 `system_prompt`；原有 `user_prompt` 及聊天记录拼装逻辑保持不变。
  - 提供 `.context` 指令，直接输出当前群最新一版 `group_context` 原文。
- **写链路**：
  - 后端定时任务每 30 分钟扫描最近 30 分钟有新消息的群，将“当前最新 `group_context` + 过去 30 分钟聊天记录”发给 LLM，生成更新后的 context 并写入 `version + 1` 新记录。
  - 提供 `.updatecontext n` 指令，与现有 `.概括 n` / `.总结 n` 等历史消息指令格式一致，读取前 `n` 条聊天记录（上限沿用 `maxAIHistoryMessages = 500`）+ 当前最新 `group_context`，调用 LLM 输出更新后的 context 并写入新版本。

---

## 2. 数据表与存储层 (`pgstore`)

### 2.1 表结构（已写入 `sql/create_njk_tables.sql`）

```sql
CREATE TABLE IF NOT EXISTS group_context (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    group_id VARCHAR(30) NOT NULL REFERENCES "group"(group_id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_group_context_group_version UNIQUE (group_id, version)
);
```

### 2.2 `internal/client/pgstore/` 新增方法

建议新增 `group_context.go`（或放在 `pgstore.go`），提供以下数据访问方法：

1. **`LatestGroupContext(ctx context.Context, groupID string) (*StoredGroupContext, error)`**
   - 查询当前群最新版本：
     ```sql
     SELECT id, group_id, version, content, created_at
     FROM group_context
     WHERE group_id = $1
     ORDER BY version DESC
     LIMIT 1
     ```
   - 若不存在记录，返回 `(nil, nil)`，由上层按“暂无记忆”处理。

2. **`SaveGroupContext(ctx context.Context, groupID string, content string) (*StoredGroupContext, error)`**
   - 在事务内原子计算下一版本号并插入，防止定时任务与手动 `.updatecontext n` 并发写冲突：
     ```sql
     INSERT INTO group_context (group_id, version, content)
     SELECT $1, COALESCE(MAX(version), 0) + 1, $2
     FROM group_context
     WHERE group_id = $1
     RETURNING id, group_id, version, content, created_at
     ```
   - 若遇到 `uq_group_context_group_version` 唯一约束冲突，可有限次重试（例如 3 次）或由 Service 层按群加互斥锁串行化。

3. **`ActiveGroupIDsSince(ctx context.Context, since time.Time) ([]string, error)`**
   - 供 30 分钟定时任务使用，只查询在 `[since, now]` 内有消息的群，避免对不活跃的群空跑 LLM：
     ```sql
     SELECT DISTINCT group_id
     FROM message
     WHERE group_id IS NOT NULL AND "time" >= $1
     ```

4. **复用现有消息查询**：
   - 定时任务拉取过去 30 分钟消息：直接复用 `store.MessagesSince(ctx, groupID, since)`（如需支持多模态图片，可复用 `messageImagesSince` 或新增 `MessageAndImagesSince`）。
   - `.updatecontext n` 拉取前 `n` 条消息：直接复用 `store.RecentMessageAndImages(ctx, groupID, count)`。

---

## 3. 读链路设计

### 3.1 NJK 人格回复注入 `system_prompt`

- **入口确认**：关键词触发、@ / reply 触发、随机触发最终统一进入 `Service.GenerateNJKReply` -> `Service.generateNJKTextReply`（见 `internal/service/command_ai.go`）。
- **改动位置**：仅在 `generateNJKTextReply` 中读取 `group_context`（门控决策 `decideNJKGate`、发表情包/贴表情分支不消耗 context 查询）：
  1. 调用 `s.store.LatestGroupContext(ctx, groupID)`。
  2. 若查询失败：记录日志并降级为不注入 context，不阻塞正常回复。
  3. 若查询到非空 `content`：基于 `command` 的副本拼接 `SystemPrompt`，不修改 `commandMap` 中的原始定义：
     ```go
     memoryBlock := "以下是你的记忆：\n" + strings.TrimSpace(latest.Content)
     if strings.TrimSpace(command.SystemPrompt) != "" {
         command.SystemPrompt = strings.TrimSpace(command.SystemPrompt) + "\n\n" + memoryBlock
     } else {
         command.SystemPrompt = memoryBlock
     }
     ```
  4. `command.UserPromptTemplate`、`historyPrompt`、`imageURLs` 与现有多模态回退逻辑完全保持不变。

### 3.2 `.context` 指令

- **命令定义**（`internal/service/prompts.go`）：
  - 新增 `commandKey`: `commandContext = "context"`
  - 正则：`^(?:\.|。)context\s*$`（忽略大小写或按现有指令习惯）
- **处理逻辑**（建议新建 `internal/service/command_context.go`）：
  - 调用 `s.store.LatestGroupContext(ctx, groupID)`。
  - 若无记录：回复 `"当前群暂无 context 记录"`。
  - 若有记录：直接输出 `latest.Content` 原文（`simpleOutbound(groupID, latest.Content)`，不入库）。

---

## 4. 写链路设计

### 4.1 统一的 Context 更新核心逻辑

在 `internal/service/command_context.go` 中抽一个内部方法，供定时任务和 `.updatecontext n` 共用：

```go
func (s *Service) updateGroupContextWithHistory(
    ctx context.Context,
    groupID string,
    formattedHistory []string,
    imageURLs []string,
) (*pgstore.StoredGroupContext, error)
```

执行步骤：
1. **按群加锁**：在 `Service` 中维护 `contextUpdateMu`（按 `groupID` 的互斥锁或 in-flight map），防止同一群的定时任务与手动 `.updatecontext n` 同时更新导致覆盖或重复调用 LLM。
2. **读取当前最新版 context**：`latest, err := s.store.LatestGroupContext(ctx, groupID)`。
3. **拼装 Prompt**：
   - `SystemPrompt`：在 `prompts.go` 中定义 `commandUpdateContext` 的专用系统提示词，明确要求：
     - 基于「当前记忆」与「新增聊天记录」，输出更新后的完整群聊记忆；
     - 保留仍然有效的长期事实、群友称呼/梗/关系、正在进行的话题，合并新信息，淘汰过时或琐碎流水账；
     - 控制篇幅，直接输出更新后的正文，不要附加解释性前后缀。
   - `UserPrompt`：将当前 context（若为空则写“（无）”）和格式化后的聊天记录拼在一起传入。
4. **调用 LLM**：复用 `s.completeCommand(...)`（自动享受现有的多模态 + 降级纯文本 + 模型回退能力）。
5. **校验与落库**：若 LLM 返回非空文本，调用 `s.store.SaveGroupContext(ctx, groupID, strings.TrimSpace(result))` 写入新版本。

### 4.2 `.updatecontext n` 指令

- **命令定义**（`internal/service/prompts.go`）：
  - 新增 `commandKey`: `commandUpdateContext = "update_context"`
  - 正则：参考 `.概括 n` / `.总结 n` 的写法，例如 `^(?:\.|。)updatecontext\s*(\d+)$`（与现有 `parseAIHistoryCount` 一致，最多 500 条）。
- **处理逻辑**（`internal/service/command_context.go`）：
  1. `count := parseAIHistoryCount(match.Groups[1])`
  2. `history, err := s.store.RecentMessageAndImages(ctx, groupID, count)`
  3. 若 `len(history) == 0`，返回 `insufficientHistory(groupID)`。
  4. 调用 `s.updateGroupContextWithHistory(ctx, groupID, formatStoredMessagesWithImages(history), imageURLs)`。
  5. 成功后回复简短确认信息（例如 `fmt.Sprintf("已更新群 context（v%d），使用 .context 查看完整内容", saved.Version)`），不入库。

### 4.3 每 30 分钟定时任务

- **调度方式**：
  - 在 `Service` 上提供 `StartGroupContextScheduler(ctx context.Context)` 方法，内部使用 `time.NewTicker(30 * time.Minute)` 后台 goroutine 运行。
  - 在 `cmd/server/main.go` 启动 WebSocket 服务前启动该 goroutine（传入可取消的 `context`）。
- **单次执行流程 `runGroupContextTick(ctx context.Context, now time.Time)`**：
  1. 计算窗口起点 `since := now.Add(-30 * time.Minute)`。
  2. 调用 `s.store.ActiveGroupIDsSince(ctx, since)` 获取过去 30 分钟有消息的群列表。
  3. 逐群处理（串行，避免瞬时打满 LLM API 限流）：
     - 查询该群 `MessagesSince(ctx, groupID, since)` 及对应图片 URL（复用 `messageImagesSince`），同样走多模态与逐级回退机制。
     - 若无有效消息则跳过。
     - 调用 `s.updateGroupContextWithHistory(...)`。
     - 单个群失败只记日志，不中断其他群的更新。

---

## 5. 涉及文件清单

| 文件 | 改动内容 |
| --- | --- |
| `internal/client/pgstore/group_context.go` | 新增 `StoredGroupContext`、`LatestGroupContext`、`SaveGroupContext`、`ActiveGroupIDsSince` |
| `internal/service/prompts.go` | 新增 `commandContext`、`commandUpdateContext` 常量、正则、更新用 `SystemPrompt`、更新 `helpText` |
| `internal/service/commands.go` | 注册 `commandContext`、`commandUpdateContext` 的 handler 分发 |
| `internal/service/command_context.go` | 实现 `.context`、`.updatecontext n`、`updateGroupContextWithHistory` 及 30 分钟定时调度器 |
| `internal/service/command_ai.go` | 在 `generateNJKTextReply` 中读取最新 `group_context` 并注入 `system_prompt` |
| `internal/service/service.go` | 在 `Service` 结构体中增加按群防并发更新锁 |
| `cmd/server/main.go` | 启动 30 分钟 `group_context` 定时任务 |
| `internal/service/command_context_test.go` | 单元测试：NJK system_prompt 注入、`.context` 空/非空输出、`.updatecontext n`、定时任务窗口跳过与并发保护 |

---

## 6. 已确认细节

1. **`.updatecontext n` 回复形式**：只回简短提示（如 `已更新群 context（v3），使用 .context 查看完整内容`）。
2. **指令范围**：不做直接覆写原文的指令，仅保留 `.context` 与结合 LLM 的 `.updatecontext n`。
3. **定时任务输入**：同样携带图片 URL，复用现有的多模态与逐级回退机制。
