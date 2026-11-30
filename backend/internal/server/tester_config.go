package server

// 测试助手验收开关的工作目录级 API（测试助手大改，2026-09-12）：
// 读写 <workDir>/.bma/tester.yaml，workDir 解析方式仿项目偏好
//（SaveProjectPreferencesHandler：可选 work_dir 参数与 /api/sessions 同规则）。

import (
	"net/http" // HTTP 状态码

	"github.com/gin-gonic/gin" // Gin Web 框架

	"github.com/blockmemory/agent/backend/internal/domain/subagent" // TesterConfig 与 .bma/tester.yaml 读写
	"github.com/blockmemory/agent/backend/internal/domain/tool"     // WorkDirFromContext
)

// testerWorkDir 解析 tester.yaml 所属工作目录：可选 work_dir 参数经 prefsWorkDirCtx
// 校验并注入 ctx（非空转绝对路径，不存在/非目录已在此处返回 400）；为空时回落
// 进程默认工作目录（bootstrap 经 SetDefaultWorkDir 注入）。
func (h *APIHandler) testerWorkDir(c *gin.Context, dir string) (string, bool) {
	ctx, ok := prefsWorkDirCtx(c, dir)
	if !ok {
		return "", false
	}
	wd := tool.WorkDirFromContext(ctx)
	if wd == "" {
		wd = h.defaultWorkDir
	}
	if wd == "" {
		c.String(http.StatusInternalServerError, "work dir not resolved")
		return "", false
	}
	return wd, true
}

// TesterConfigHandler 处理 GET /api/project/tester-config — 返回当前 workDir 的
// 测试助手开关（缺文件时返回默认值 {mode:off, auto_prompt:"", max_rounds:2}）。
//
// 响应同时回传实际生效路径与配置 hash（2026-11-24 WP0 §9.3）：前端保存后必须
// 能核验“界面显示的 mode == 实际持久化 mode”，不能只凭 PUT 200 就宣称已关闭。
func (h *APIHandler) TesterConfigHandler(c *gin.Context) {
	wd, ok := h.testerWorkDir(c, c.Query("work_dir"))
	if !ok {
		return
	}
	cfg, path, hash, exists := subagent.LoadTesterConfigWithMeta(wd)
	resp := map[string]any{
		"mode":        cfg.Mode,
		"auto_prompt": cfg.AutoPrompt,
		"max_rounds":  cfg.MaxRounds,
		"work_dir":    wd,
		"config_path": path,
		"config_hash": hash,
		"exists":      exists,
	}
	// 运行时状态（active 验收 + 控制记录）一并回传：off 保存后前端可立即看到
	// 活跃验收是否已被取消（后端控制面事实，而不是前端推断）。
	if h.acceptanceCtl != nil {
		resp["active_acceptance"] = h.acceptanceCtl.ActiveWorkDirRuns(wd)
	}
	c.JSON(http.StatusOK, resp)
}

// SaveTesterConfigHandler 处理 PUT /api/project/tester-config — 全量覆盖测试助手开关。
// body：{mode: off|auto|on, auto_prompt: string, max_rounds: int, work_dir?: string}。
//
// 保存不再只是写文件（2026-11-24 WP0 §9.3）：
//  1. 校验并写入实际生效的 .bma/tester.yaml；写入失败直接 5xx（不伪装成功）；
//  2. 重读核验持久化 mode 与请求一致（不一致即失败）；
//  3. 同一控制事务触发 acceptanceCtl.SetWorkDirMode：mode=off 立即取消该工作目录内
//     活跃独立验收并禁止新派发（不等下一轮 RunWrap 才发现）；
//  4. 响应回传实际 work_dir / mode / hash / 被取消的验收数，供前端二次核验。
func (h *APIHandler) SaveTesterConfigHandler(c *gin.Context) {
	var req struct {
		Mode       string `json:"mode"`
		AutoPrompt string `json:"auto_prompt"`
		MaxRounds  int    `json:"max_rounds"`
		WorkDir    string `json:"work_dir,omitempty"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.String(http.StatusBadRequest, "%s", err.Error())
		return
	}
	wd, ok := h.testerWorkDir(c, req.WorkDir)
	if !ok {
		return
	}
	cfg := subagent.TesterConfig{Mode: req.Mode, AutoPrompt: req.AutoPrompt, MaxRounds: req.MaxRounds}
	if err := subagent.SaveTesterConfig(wd, cfg); err != nil {
		c.String(http.StatusInternalServerError, "%s", err.Error())
		return
	}
	// 重读核验：保存后的实际生效配置必须与请求一致（归一化后的值）。
	persisted, path, hash, exists := subagent.LoadTesterConfigWithMeta(wd)
	if !exists {
		c.String(http.StatusInternalServerError, "配置写入后读不到生效文件（%s），本次保存不算生效", path)
		return
	}
	normalized := subagent.NormalizeTesterConfigForResponse(cfg)
	if persisted.Mode != normalized.Mode || persisted.MaxRounds != normalized.MaxRounds {
		c.String(http.StatusInternalServerError, "配置核验失败：写入后实际 mode=%s max_rounds=%d，与请求不一致", persisted.Mode, persisted.MaxRounds)
		return
	}
	cancelled := 0
	if h.acceptanceCtl != nil {
		n, err := h.acceptanceCtl.SetWorkDirMode(c.Request.Context(), wd, persisted.Mode)
		if err != nil {
			// 取消失败不回滚文件（文件已生效），但必须如实报出运行态取消失败。
			c.JSON(http.StatusMultiStatus, map[string]any{
				"ok": false, "mode": persisted.Mode, "work_dir": wd, "config_path": path,
				"config_hash": hash, "error": err.Error(),
			})
			return
		}
		cancelled = n
	}
	c.JSON(http.StatusOK, map[string]any{
		"ok":                   true,
		"mode":                 persisted.Mode,
		"auto_prompt":          persisted.AutoPrompt,
		"max_rounds":           persisted.MaxRounds,
		"work_dir":             wd,
		"config_path":          path,
		"config_hash":          hash,
		"acceptance_cancelled": cancelled,
		"active_acceptance":    h.activeWorkDirAcceptance(wd),
	})
}

// activeWorkDirAcceptance 返回工作目录内活跃验收数（控制面未接线返回 0）。
func (h *APIHandler) activeWorkDirAcceptance(wd string) int {
	if h.acceptanceCtl == nil {
		return 0
	}
	return h.acceptanceCtl.ActiveWorkDirRuns(wd)
}
