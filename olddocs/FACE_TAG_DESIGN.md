# Face Tag 标注与检索实现方案

## 1. 背景与数据模型

`face` 表已新增 `tags TEXT NULL` 字段及 `idx_face_tags` GIN 索引（`model.Face.Tags` 为 `*string`）：
- `tags IS NULL`：新收录的系统表情，尚未人工标注（待标注状态）。
- `tags = ''`：已人工清空或确认无标签。
- `tags = 'tag1 tag2 ...'`：空格分隔的标签字符串；写入前过滤中英文标点/符号并去重，保证与 PostgreSQL `pg_catalog.simple` 分词器兼容。

---

## 2. 指令规范与正则

> 注意：`Service.MatchCommand` 采用**倒序匹配**，更具体的指令（`add tag`、`delete tag`、`tag` 后缀）需定义在原 `commandFaceID` 之后。

### 2.1 读指令

| 指令形式 | 正则 | 行为 |
| :--- | :--- | :--- |
| `.faceid n` | `^ *\.faceid *(\d+) *$`（原样） | 保持原样：发 1 个 `face(n)` 并贴该表情，不展示 `tags`。 |
| `.faceid x-y` | `^ *\.faceid *(\d+) *- *(\d+) *$`（原样） | 保持原样：一行紧凑输出区间内所有 `face`，并贴前 10 个，不展示 `tags`。 |
| `.faceid n tag` | `(?i)^ *\.faceid *(\d+) *tag *$` | 单发纯文本 CQ 码 `[CQ:face,id=n]`；若该 `face` 存在且 `tags` 非空，则为 `[CQ:face,id=n] {tags}`；同时贴该表情。 |
| `.faceid x-y tag` | `(?i)^ *\.faceid *(\d+) *- *(\d+) *tag *$` | 纯文本 CQ 码格式（走 `OutboundAction.Message`）：每个 `id` 格式化为 `{id}[CQ:face,id={id}]`（若 `tags` 非空则为 `{id}[CQ:face,id={id}] {tags}`），多项之间用中文逗号 `，` 拼接；同时贴前 10 个表情。 |
| `.sendallface` | `^ *\.sendallface *$`（原样） | 读取全部 `face`（含 `tags`），改为纯文本 CQ 码格式（走 `OutboundAction.Message`）：`{id}[CQ:face,id={id}]`（若 `tags` 非空后接 ` {tags}`），多项之间用中文逗号 `，` 拼接。 |

### 2.2 写指令

| 指令形式 | 正则 | 规则与行为 |
| :--- | :--- | :--- |
| `.faceid n add tag xxx yyy` | `(?i)^ *\.faceid *(\d+) *add *tag +(.+?) *$` | `n` 前后、`add` 与 `tag` 之间允许 0~任意空格；`tag` 后必须有至少 1 个空格；多个 tag 间以空格分隔。<br>- 若 `face_id` 不存在：不自动插入，回复 `face <n> 不存在`。<br>- 若存在：清洗标点、按序追加到现有 `tags` 后面并自动去重，空格分隔写入库，回复更新后的结果（如 `face <n> tags: xxx yyy`）。 |
| `.faceid n delete tag` | `(?i)^ *\.faceid *(\d+) *delete *tag *$` | `n` 前后、`delete` 与 `tag` 之间允许 0~任意空格。<br>- 若 `face_id` 不存在：回复 `face <n> 不存在`。<br>- 若存在：将 `tags` 清空为 `""`（空字符串，非 `NULL`），回复 `已清空 face <n> 的 tags`。 |

---

## 3. 数据访问层设计（`internal/client/pgstore/pgstore.go`）

新增 5 个方法：

1. **`FaceTagsByIDs(ctx, faceIDs []string) (map[string]string, error)`**
   - 批量查询指定 `face_id` 集合的非空 `tags`，供 `.faceid n tag` 与 `.faceid x-y tag` 使用。
2. **`AllFaces(ctx) ([]model.Face, error)`**
   - 查询 `face` 表全部记录（`face_id`, `tags`），按数值顺序排序（复用 `uslice.SortIntStrings` 规则），供 `.sendallface` 使用。
3. **`AppendFaceTags(ctx, faceID string, newTags []string) (updatedTags string, found bool, err error)`**
   - 先查 `face` 记录；若不存在返回 `"", false, nil`。
   - 将已有 `tags`（若非 `NULL`）与 `newTags` 合并、过滤中英文标点与空白、去重后以空格拼接，更新 `face.tags`，返回 `updatedTags, true, nil`。
4. **`ClearFaceTags(ctx, faceID string) (found bool, err error)`**
   - 执行 `UPDATE face SET tags = '' WHERE face_id = ?`，根据 `RowsAffected > 0` 返回 `found`。
5. **`SearchFacesByKeywords(ctx, keywords []string, limit int) ([]model.Face, error)`**
   - 对齐 `SearchMemesByKeywords`：清洗关键词并拼成 `token1:* | token2:*`，使用与 `idx_face_tags` 完全一致的 `to_tsvector('pg_catalog.simple'::regconfig, COALESCE(tags, ''))` 表达式 + `to_tsquery` + `ts_rank(...) DESC` 排序取 Top N，供后续检索/门控复用。

---

## 4. 业务层改动落点

| 文件 | 改动内容 |
| :--- | :--- |
| `internal/client/pgstore/pgstore.go` | 新增上述 5 个 `face` 数据访问方法。 |
| `internal/service/prompts.go` | 新增 `commandFaceIDTag`、`commandFaceIDAddTag`、`commandFaceIDDeleteTag`，注册对应正则，更新 `.help 3`。 |
| `internal/service/commands.go` | 在 `buildCommandHandler` 中绑定上述 3 个新命令的处理函数。 |
| `internal/service/command_faceid.go` | 扩展支持 `showTag` 逻辑（单点 `[CQ:face,id=n]` + 可选 ` {tags}`；区间走 `formatFacesWithTagsCQ`）；新增 `handleFaceIDAddTagCommand`、`handleFaceIDDeleteTagCommand`。 |
| `internal/service/command_send_all_face.go` | 改为调用 `s.store.AllFaces(ctx)`，复用 `formatFacesWithTagsCQ` 输出纯字符串 CQ 码消息（`simpleOutbound`）。 |
| `internal/service/command_faceid_test.go`（新建） | 覆盖正则匹配（空格边界、`tag` 后无空格不匹配、`add tag`/`delete tag` 优先级）、CQ 码纯字符串格式拼接（单点/区间带 tag、`.sendallface`）。 |
