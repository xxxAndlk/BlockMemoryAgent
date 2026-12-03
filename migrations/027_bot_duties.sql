-- 027_bot_duties.sql Bot = domain 的副本 + 一份给定的职责（D27，2026-12-02）
--
-- 背景（doc/计划_SuperAgent与Bot模式重构.md §2.6.1）：Bot 不再是「某个固定角色的
-- 化身」。建 Bot 不选类型、不选岗位，只给职责 —— 预置的 8 个与用户新建的是同一种行，
-- 只有数据不同。合成为运行时角色时复制 domain（「domain 复制做实事」）：
--   - 类型恒为 domain（CanCall 规则 3 的硬前置：派 domain 的调用方必须 meta）；
--   - 没指定模型时继承 domain_agent 的模型配置；
--   - 提示词 = Worker 通用纪律 + 本行 duties + 人设；工具面 = 本行 tools。
--
-- 列变更：
--   新增 duties / thinking / temperature / wall_clock_min
--   退役 role_id / custom_post（**不 DROP**：底账 append-only，老行的值留作历史；
--   读写两侧均已移除，见 internal/bot/bot.go 与 store/bots.go 的文件头）
--
-- 运行时权威 DDL 在 store.EnsureBotsSchema（同一份 ALTER 列表），本文件供
-- make migrate / 审计参照。两者必须保持一致。

ALTER TABLE bots ADD COLUMN IF NOT EXISTS duties TEXT NOT NULL DEFAULT '';
ALTER TABLE bots ADD COLUMN IF NOT EXISTS thinking TEXT NOT NULL DEFAULT '';
ALTER TABLE bots ADD COLUMN IF NOT EXISTS temperature REAL NOT NULL DEFAULT 0;
ALTER TABLE bots ADD COLUMN IF NOT EXISTS wall_clock_min INT NOT NULL DEFAULT 0;

-- 旧格式的自定义岗位行：职责从 custom_post 搬进 duties（custom_post.prompt 优先，
-- 退到 title）。幂等：已有 duties 的行不动；重复执行匹配 0 行。
-- 与 store.BackfillLegacyCustomPosts 同一口径（启动时也会跑一次）。
UPDATE bots
SET duties = COALESCE(NULLIF(custom_post->>'prompt', ''), custom_post->>'title', duties),
    updated_at = now()
WHERE custom_post IS NOT NULL
  AND btrim(COALESCE(duties, '')) = ''
  AND archived = FALSE;

-- 退役列的语义说明（不改列本身）：
--   role_id     曾是「内置岗位 → roles.yaml 角色」的指针。D27 起 Bot 不再引用固定角色，
--               预置 8 个的定义在 internal/bot/builtin.go（自带职责/工具/模型）。
--   custom_post 曾是自定义岗位的 {title,prompt,tools}。职责已搬到 duties，工具面搬进 tools。
COMMENT ON COLUMN bots.role_id IS 'D27 起退役：Bot 不再引用固定角色（读取侧忽略，写入侧不写）';
COMMENT ON COLUMN bots.custom_post IS 'D27 起退役：职责已搬进 duties（读取侧忽略，写入侧不写）';
