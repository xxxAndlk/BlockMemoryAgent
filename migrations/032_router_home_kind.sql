-- 032_router_home_kind.sql
-- SuperAgent S4/S7（2026-12-06）：会话 kind 从 superagent_home 迁到 router_home。
--
-- 背景：群从"项目边界 + 入口"降级为"协作房间"，路由成为默认入口且不再要求先建群。
-- 老常量 superagent_home（要求 group_id 必填）由 router_home 取代（group_id 可空）。
--
-- 读侧已做兼容（建会话时若传 superagent_home 会归一成 router_home），
-- 这条迁移只是让存量行在 `WHERE kind='router_home'` 这类查询里也能被看见。
-- 幂等：重复跑不产生副作用。

UPDATE session_history SET kind = 'router_home' WHERE kind = 'superagent_home';
