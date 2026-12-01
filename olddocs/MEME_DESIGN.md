# 表情包入库与关键词生成设计文档

## 1. 目标与范围

本文档描述 NJK Go 表情包持久化入库、旧白名单切换与 VLM 关键词生成的设计方案。

本次范围：
- 群聊收到表情包图片（`isEmojiImage` 为真且 `sha256` 首次出现）时，采用**两阶段处理**：
  1. 同步落盘原文件到本地 `images/` 目录并写入 `meme` 表（四类关键词先为 `NULL`），免重复提醒立即生效。
  2. 异步启动 goroutine 调用默认主模型 `s.aiClient` 生成四类关键词，成功后按 `id` 回写该行记录。
- 停止写入旧 `img_whitelist` 表，免重复提醒查询统一切换到 `meme` 表（继续保持 `phash` 精确匹配）。

明确不在本次范围内（保持最小影响范围）：
- **不替换** `image.url` 及 `message` 各存储字段中的原始图片 URL。
- **不改造**现有聊天多模态调用链路。
- 普通非表情图不落盘到 `images/`，仍按现有逻辑仅记录 `image` 表。
- 关键词召回命令与查询交互在后续阶段接入。

---

## 2. 数据结构与旧数据迁移

### 2.1 `meme` 表结构

对应 [sql/create_njk_tables.sql](sql/create_njk_tables.sql)：

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | `BIGINT GENERATED ALWAYS AS IDENTITY` | 主键 |
| `sha256` | `TEXT NOT NULL` | 原文件 SHA-256（Hex）；旧迁移记录为 `''`；无唯一约束，建普通索引 `idx_meme_sha256` |
| `phash` | `TEXT NOT NULL` | 规范化后的 16 位 Hex pHash（无 `p:` 前缀）；建普通索引 `idx_meme_phash` |
| `file_name` | `TEXT NOT NULL` | 本地 `images/` 下的原文件名；旧迁移记录为 `''` |
| `ocr_words` | `TEXT NULL` | 图片文字关键词（空格分隔） |
| `emotion_words` | `TEXT NULL` | 情绪关键词（空格分隔） |
| `scene_words` | `TEXT NULL` | 使用场景关键词（空格分隔） |
| `visual_words` | `TEXT NULL` | 视觉特征关键词（空格分隔） |

状态约定：
- 四类关键词**全为 `NULL`**：尚未识别成功。
- 识别成功后，四类关键词**一次性写入**；某类无内容时写入空字符串 `''`。
- `file_name = ''`：仅保留历史 pHash 的旧白名单记录，后台识别任务直接跳过。

### 2.2 旧白名单迁移 SQL

上线前执行一次（支持幂等重复执行）：

```sql
WITH normalized AS (
    SELECT DISTINCT
        regexp_replace(btrim(image_hash), '^p:', '') AS phash
    FROM img_whitelist
)
INSERT INTO meme (sha256, phash, file_name)
SELECT '', n.phash, ''
FROM normalized n
WHERE n.phash <> ''
  AND NOT EXISTS (
      SELECT 1
      FROM meme m
      WHERE m.phash = n.phash
  );
```

---

## 3. 表情包入库与免重链路

### 3.1 现状问题
目前在 [internal/service/save_message.go](internal/service/save_message.go) 与 [internal/service/save_image.go](internal/service/save_image.go) 中，同一张表情图会先在 `EnsureEmojiWhitelist` 下载一次，随后又在 `SaveAndCheckDuplicate` 下载一次，存在重复下载与重复计算 pHash 的问题。

### 3.2 改造后的处理流程

在消息入库处理图片段时，对每张图片**只下载一次**：

1. **下载与计算哈希**
   - 调用 `s.DownloadImageBytes(ctx, imageURL)` 获取原始字节 `data`。
   - 计算 `phash`（复用现有 `calculatePHash(data)`）和 `sha256`（`sha256.Sum256(data)` 转小写 Hex）。
2. **表情包两阶段收录与关键词生成（当 `isEmojiImage(segment)` 为真）**
   - 查 `meme` 表是否已存在相同 `sha256`（非空）；配合进程内按 `sha256` 轻量去重，避免并发重复处理同一张新图。
   - **若不存在**：
     - **阶段一（同步入库）**：
       - 根据图片实际字节嗅探真实 MIME 与对应后缀（`image/jpeg`→`.jpg`、`image/png`→`.png`、`image/gif`→`.gif`、`image/webp`→`.webp` 等），确保格式声明与实际内容一致，保留原始格式不做重编码。
       - 生成本地文件名（如 `meme_<sha256前16位>.<ext>`），通过 `imagestore.SaveRaw` 将原始字节写入 `images/` 目录。
       - 立即 `INSERT` 到 `meme` 表（`sha256`、`phash`、`file_name`，四类关键词为 `NULL`），拿到新记录 `id`。免重复提醒资格立即生效，不阻塞消息主链。
     - **阶段二（异步 VLM 回写）**：
       - 开启 goroutine，直接复用内存中的图片字节和真实 MIME，调用 `s.aiClient` 生成四类关键词。
       - 识别成功：按 `id` 一次性 `UPDATE` 该行的四类关键词（无内容的类别写 `""`）。
       - 超过最大重试次数仍失败：记录日志，四类关键词保持 `NULL` 不变。
   - **若已存在**：复用已有记录与本地文件，不重复落盘、不重复调用 VLM、不重复插表。
   - **旧白名单记录兼容**：若之前仅从 `img_whitelist` 迁移过 `sha256=''` 的记录，后续再次收到原图时因 `sha256` 未命中会直接新插一条完整记录；白名单免重只要查到 `phash` 就不提示，后期召回只查有关键词/有文件的记录，互不影响。
3. **常规 `image` 表记录与重复图检查**
   - 仍向 `image` 表写入 `(messageID, phash, originalImageURL)`，保持原 URL 不变。
   - 免重复提醒判断从 `s.store.IsHashWhitelisted(ctx, phash)` 切换为 `s.store.IsMemePHash(ctx, phash)`（查 `meme` 表）。
   - 若命中 `meme`，直接跳过重复图提醒；否则按现有逻辑与同群历史图片比对汉明距离。
4. **停止 `img_whitelist` 写入**
   - 不再调用 `AddWhitelistHash` 和 `IsHashWhitelisted`。

---

## 4. 本地文件存储扩展（`internal/client/imagestore`）

现有 `ImageStoreClient` 仅提供 `SavePNG`、`SaveGIF`（均会重新编码）和 `ReadImage`。为保留表情包原始文件并供后台 VLM 读取，需新增：

- `SaveRaw(data []byte, fileName string) error`
  - 校验文件名安全性（允许字母、数字、下划线及常见图片后缀，防止路径穿越）。
  - 确保 `images/` 目录存在，直接将原始字节落盘（若目标文件已存在可直接复用或原子覆盖，避免损坏文件）。
- `ReadBytes(fileName string) ([]byte, error)`
  - 校验文件名安全性后，从 `images/` 读取完整字节，供后台 VLM 任务使用。

---

## 5. VLM 异步关键词生成

### 5.1 触发时机
- 不引入后台定时轮询 worker。
- 新表情图在阶段一同步入库拿到 `meme.id` 后，立即启动异步 goroutine，直接复用内存中已下载的图片字节调用 `s.aiClient` 生成四类关键词，成功后按 `id` 回写数据库。
- 异步任务使用独立带超时的 `context`（如单次 VLM 调用超时 30 秒），不依赖上游消息处理 `ctx`，也不阻塞消息主链。

### 5.2 图片编码（原生支持 GIF）
- 当前主模型原生支持 JPEG、PNG、GIF、WEBP 等格式的 Base64 传入，要求声明的 Content-Type 与图片实际格式一致。
- 因此**无需对 GIF 抽帧**：直接根据图片实际字节识别 MIME（`image/gif`、`image/png`、`image/jpeg`、`image/webp` 等），构造 `data:<mime>;base64,<encoded>` 作为 `image_url` 传给 `s.aiClient.CompleteMultimodal`。

### 5.3 Prompt 与输出解析
- 使用默认主模型 `s.aiClient`，不新增模型配置。
- 要求模型仅返回 JSON 对象，包含四个字符串字段：
  ```json
  {
    "ocr_words": "配图中的文字关键词 空格分隔",
    "emotion_words": "表达的情绪关键词 空格分隔",
    "scene_words": "适合使用的聊天场景关键词 空格分隔",
    "visual_words": "画面主体与视觉特征关键词 空格分隔"
  }
  ```
- 解析策略：
  - 兼容模型可能包裹的 Markdown 代码块（```` ```json ... ``` ````），提取并反序列化 JSON。
  - 对每个字段做规范化：合并多余空白、去重、统一用单个空格分隔；某类无内容时保留空字符串 `""`。
  - 解析成功后，按 `id` 一次性 `UPDATE meme SET ocr_words=?, emotion_words=?, scene_words=?, visual_words=? WHERE id=?`。

### 5.4 失败重试与边界
- **JSON 解析失败重试**：若模型返回内容无法解析为合法的四类关键词 JSON，按设定的最大重试次数（如最多尝试 3 次，即失败后重试 2 次）重新调用 VLM；若遇到 `ai.ErrHighRiskRejection` 等明确拒绝错误则直接终止，不再重试。
- **严禁降级**：超过最大重试次数或 VLM 调用持续失败、超时时，**绝不**降级为纯文本生成标签。
- **不阻塞免重**：由于阶段一已将记录写入 `meme`，即使阶段二最终失败，也仅打日志，四类关键词保持 `NULL` 不变，后续如有需要可按 `file_name <> '' AND ocr_words IS NULL ...` 统一补跑。

---

## 6. 建议改动清单与实施顺序

1. **存储层 (`internal/client/pgstore/pgstore.go`)**
   - 新增 `MemeExistsBySHA256`、`CreateMeme`（返回 `id`）、`UpdateMemeKeywords`、`IsMemePHash`（精确匹配）。
2. **文件层 (`internal/client/imagestore/image_store.go`)**
   - 新增 `SaveRaw`、`ReadBytes` 及单元测试。
3. **VLM 关键词生成 (`internal/service/meme_tagger.go`)**
   - 实现图片真实 MIME 检测、Base64 `data:` URL 编码、`s.aiClient.CompleteMultimodal` 调用、JSON 解析清洗与最大重试逻辑。
4. **入库链路 (`internal/service/save_message.go`, `internal/service/save_image.go`)**
   - 合并图片单次下载逻辑，表情图首次 `sha256` 同步落盘并插入 `meme`（带进程内并发去重），随后异步触发 VLM 回写关键词；免重查询切到 `IsMemePHash`，移除 `img_whitelist` 写入。
5. **测试验证**
   - 单元测试：SHA-256 去重与并发保护、MIME 检测与 Base64 编码、JSON 解析清洗与最大重试、免重精确匹配、VLM 失败不影响 `meme` 入库。
   - 联调验证：主模型对 `data:image/gif;base64,...` 等格式的实测，以及迁移 SQL 在目标库中的幂等执行。
