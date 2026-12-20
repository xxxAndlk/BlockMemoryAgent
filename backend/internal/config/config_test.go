package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadParsesFeatureFlags(t *testing.T) {
	// 使用仓库根目录的 config/config.yaml 验证特性开关解析
	root, _ := os.Getwd()
	// 当前在 backend/internal/config，需上溯三级到项目根
	cfgPath := filepath.Join(root, "..", "..", "..", "config", "config.yaml")
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("加载 config.yaml 失败: %v", err)
	}
	if !cfg.Agent.DAGEnabled {
		t.Fatal("dag_enabled 应为 true")
	}
	// 块记忆写入：2026-10-19 永久关停（实证"否决方案半成品入库→33h/1005次请求持续复注"），
	// config.yaml 显式 false；未显式配置时 applyDefaults 兜底为 true。
	if cfg.Agent.BlockMemoryWriteEnabled == nil || *cfg.Agent.BlockMemoryWriteEnabled {
		t.Fatal("block_memory_write_enabled 应为显式 false（永久关停）")
	}
	// Spec 强制默认开启：config.yaml 显式 true（塔防实证 WriteSpec 有用）。
	if cfg.Agent.SpecEnforcementEnabled == nil || !*cfg.Agent.SpecEnforcementEnabled {
		t.Fatal("spec_enforcement_enabled 默认应为 true")
	}
	// 派发执行模式引擎参数（TODO #29）：config.yaml 显式配置 + applyDefaults 兜底。
	if cfg.Agent.ReflectionMaxRounds != 3 {
		t.Fatalf("reflection_max_rounds 应为 3，got %d", cfg.Agent.ReflectionMaxRounds)
	}
	if cfg.Agent.PlanExecuteMaxSteps != 12 {
		t.Fatalf("plan_execute_max_steps 应为 12，got %d", cfg.Agent.PlanExecuteMaxSteps)
	}
	// 校验 judge 角色（TODO #43）：config.yaml 显式 prompt_reviewer。
	if cfg.Agent.JudgeRole != "prompt_reviewer" {
		t.Fatalf("judge_role 应为 prompt_reviewer，got %q", cfg.Agent.JudgeRole)
	}
	// 失败打捞超时（TODO #33）：config.yaml 显式 60（思考型模型下限）。
	if cfg.Agent.SalvageLLMTimeoutSec != 60 {
		t.Fatalf("salvage_llm_timeout_sec 应为 60，got %d", cfg.Agent.SalvageLLMTimeoutSec)
	}
	// 输入补全默认开启（TODO #36）：config.yaml 显式 true。
	if cfg.Agent.PromptEnhance == nil || !*cfg.Agent.PromptEnhance {
		t.Fatal("prompt_enhance 默认应为 true")
	}
	// 软停止销毁倒计时（TODO #37）：config.yaml 显式 300。
	if cfg.Agent.StopDestroyCountdownSec != 300 {
		t.Fatalf("stop_destroy_countdown_sec 应为 300，got %d", cfg.Agent.StopDestroyCountdownSec)
	}
	// task 双档上限（TODO #35）：config.yaml 显式 3000/4000。
	if cfg.Agent.TaskMaxRunes != 3000 {
		t.Fatalf("task_max_runes 应为 3000，got %d", cfg.Agent.TaskMaxRunes)
	}
	if cfg.Agent.TaskMaxRunesHard != 4000 {
		t.Fatalf("task_max_runes_hard 应为 4000，got %d", cfg.Agent.TaskMaxRunesHard)
	}
	// 新会话默认工作目录（2026-09-26）：config.yaml 显式 workspace（解析到安装目录下）。
	if cfg.Agent.DefaultWorkDir != "workspace" {
		t.Fatalf("default_workdir 应为 workspace，got %q", cfg.Agent.DefaultWorkDir)
	}
}

// TestApplyDefaults_TaskRuneLimits 验证未配置时 task 双档上限兜底 3000/4000（TODO #35）。
func TestApplyDefaults_TaskRuneLimits(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c.Agent.TaskMaxRunes != 3000 {
		t.Fatalf("TaskMaxRunes 默认应为 3000，got %d", c.Agent.TaskMaxRunes)
	}
	if c.Agent.TaskMaxRunesHard != 4000 {
		t.Fatalf("TaskMaxRunesHard 默认应为 4000，got %d", c.Agent.TaskMaxRunesHard)
	}
	// 显式配置覆盖默认，不被兜底改写。
	c2 := &Config{}
	c2.Agent.TaskMaxRunes, c2.Agent.TaskMaxRunesHard = 5000, 6000
	if err := c2.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c2.Agent.TaskMaxRunes != 5000 || c2.Agent.TaskMaxRunesHard != 6000 {
		t.Fatalf("显式配置应保留，got %d/%d", c2.Agent.TaskMaxRunes, c2.Agent.TaskMaxRunesHard)
	}
}

// TestApplyDefaults_HTTPAddrLoopback 验证 HTTP 地址缺省只绑本机回环（TODO #18 T27）：
// 未配置时兜底 127.0.0.1:10010（防局域网裸奔）；显式配置（0.0.0.0:10010 等）保留不被改写。
func TestApplyDefaults_HTTPAddrLoopback(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c.HTTP.Addr != "127.0.0.1:10010" {
		t.Fatalf("HTTP.Addr 默认应为 127.0.0.1:10010，got %q", c.HTTP.Addr)
	}
	c2 := &Config{}
	c2.HTTP.Addr = "0.0.0.0:10010"
	if err := c2.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c2.HTTP.Addr != "0.0.0.0:10010" {
		t.Fatalf("显式配置应保留，got %q", c2.HTTP.Addr)
	}
}

// TestApplyDefaults_ContextTokenBudget 验证未配置时上下文 token 阈值兜底 150000。
func TestApplyDefaults_ContextTokenBudget(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c.Agent.ContextTokenBudget != 150000 {
		t.Fatalf("ContextTokenBudget 默认应为 150000，got %d", c.Agent.ContextTokenBudget)
	}
	// 显式配置覆盖默认，不被兜底改写。
	c2 := &Config{}
	c2.Agent.ContextTokenBudget = 200000
	if err := c2.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c2.Agent.ContextTokenBudget != 200000 {
		t.Fatalf("显式配置应保留，got %d", c2.Agent.ContextTokenBudget)
	}
}

// TestMemoryWriteModeDefault 长期记忆写入模式（2026-10-24 P0）：默认 shadow；
// 非法值回落 shadow；显式 off/enforce 保留。
func TestMemoryWriteModeDefault(t *testing.T) {
	root, _ := os.Getwd()
	cfg, err := Load(filepath.Join(root, "..", "..", "..", "config", "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Memory.WriteMode != "shadow" {
		t.Fatalf("config.yaml 应默认 memory.write_mode=shadow，got %q", cfg.Memory.WriteMode)
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("memory:\n  write_mode: OFF\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p); err != nil || c.Memory.WriteMode != "off" {
		t.Fatalf("显式 off 应保留（大小写归一），got %q err=%v", c.Memory.WriteMode, err)
	}

	p2 := filepath.Join(dir, "config2.yaml")
	if err := os.WriteFile(p2, []byte("memory:\n  write_mode: bogus\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p2); err != nil || c.Memory.WriteMode != "shadow" {
		t.Fatalf("非法值应回落 shadow，got %q err=%v", c.Memory.WriteMode, err)
	}
}

// TestSecurityProfileValidation B-01：默认 development；shared/production 拒绝
// full-auto 与全局关闭审批，除非显式 allow_full_auto_in_shared。
func TestSecurityProfileValidation(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("默认配置应可启动: %v", err)
	}
	if c.Agent.SecurityProfile != "development" {
		t.Fatalf("默认 security_profile 应为 development，got %q", c.Agent.SecurityProfile)
	}

	c = &Config{}
	c.Agent.SecurityProfile = "shared"
	c.Agent.TrustMode = "full-auto"
	if err := c.applyDefaults(); err == nil {
		t.Fatal("shared + full-auto 应被拒绝")
	}

	c = &Config{}
	c.Agent.SecurityProfile = "production"
	c.Agent.ToolApprovalDisabled = true
	if err := c.applyDefaults(); err == nil {
		t.Fatal("production + tool_approval_disabled 应被拒绝")
	}

	c = &Config{}
	c.Agent.SecurityProfile = "shared"
	c.Agent.AllowFullAutoInShared = true
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("显式风险确认后应放行: %v", err)
	}

	c = &Config{}
	c.Agent.SecurityProfile = "bogus"
	if err := c.applyDefaults(); err == nil {
		t.Fatal("非法 security_profile 应被拒绝")
	}
}

// TestAutoResumeDefaults B-11：默认 enforce + 2 次/1 次无进展；非法值回落 enforce。
func TestAutoResumeDefaults(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if c.Agent.AutoResumeMode != "enforce" || c.Agent.AutoResumeMaxPerTask != 2 || c.Agent.AutoResumeNoProgressLimit != 1 {
		t.Fatalf("auto resume defaults mismatch: %+v", c.Agent)
	}
	for _, mode := range []string{"off", "shadow"} {
		c = &Config{}
		c.Agent.AutoResumeMode = mode
		if err := c.applyDefaults(); err != nil {
			t.Fatalf("defaults(%s): %v", mode, err)
		}
		if c.Agent.AutoResumeMode != mode {
			t.Fatalf("mode %q normalized to %q", mode, c.Agent.AutoResumeMode)
		}
	}
	c = &Config{}
	c.Agent.AutoResumeMode = "bogus"
	_ = c.applyDefaults()
	if c.Agent.AutoResumeMode != "enforce" {
		t.Fatalf("illegal mode should fallback enforce, got %q", c.Agent.AutoResumeMode)
	}
}

// TestContextManifestModeDefaults U-02：默认 shadow，非法值回落 shadow，enforce 显式保留。
func TestContextManifestModeDefaults(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if c.Agent.ContextManifestMode != "shadow" {
		t.Fatalf("context_manifest_mode default = %q, want shadow", c.Agent.ContextManifestMode)
	}
	for _, tc := range []struct{ in, want string }{
		{"off", "off"}, {"enforce", "enforce"}, {"ENFORCE", "enforce"},
	} {
		c = &Config{}
		c.Agent.ContextManifestMode = tc.in
		if err := c.applyDefaults(); err != nil {
			t.Fatalf("defaults(%s): %v", tc.in, err)
		}
		if c.Agent.ContextManifestMode != tc.want {
			t.Fatalf("mode %q normalized to %q, want %q", tc.in, c.Agent.ContextManifestMode, tc.want)
		}
	}
	c = &Config{}
	c.Agent.ContextManifestMode = "bogus"
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("defaults(bogus): %v", err)
	}
	if c.Agent.ContextManifestMode != "shadow" {
		t.Fatalf("illegal mode should fallback shadow, got %q", c.Agent.ContextManifestMode)
	}
}

// TestApplyDefaults_DashboardBudget 首页今日预算条：0 → 5M；负数显式关闭保留。
func TestApplyDefaults_DashboardBudget(t *testing.T) {
	c := &Config{}
	if err := c.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c.Dashboard.DailyTokenBudget != 5_000_000 {
		t.Fatalf("Dashboard.DailyTokenBudget 默认应为 5000000，got %d", c.Dashboard.DailyTokenBudget)
	}
	c2 := &Config{}
	c2.Dashboard.DailyTokenBudget = -1
	if err := c2.applyDefaults(); err != nil {
		t.Fatalf("applyDefaults failed: %v", err)
	}
	if c2.Dashboard.DailyTokenBudget != -1 {
		t.Fatalf("负数应保留（前端隐藏预算条），got %d", c2.Dashboard.DailyTokenBudget)
	}
}
