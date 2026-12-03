package superagent

// router_yaml_test.go 总管工具面的「代码 ↔ 配置」对拍（批次 A2）。
//
// 缺口背景：TestRouterToolsHaveNoExecutors 只扫代码里的 RouterTools，而**运行时**
// 角色来自 config/roles.yaml（bootstrap 用 LoadRoleConfig 装载 fixed_roles）。
// 也就是说往 yaml 的 bot_router.tools 里加一个 WriteFile，所有既有测试照样全绿，
// 而线上总管真的拿到了写盘工具。这条测试把两份清单钉在一起。

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
)

// repoRolesYAML 定位仓库根的 config/roles.yaml。
//
// 用 runtime.Caller 而不是相对路径 "../../../config/roles.yaml"：
// go test 的工作目录是包目录，相对路径能跑通，但一旦包被移动就静默失效
// （os.ReadFile 失败时若选择 t.Skip 就变成"永远绿"）。从本文件位置往上找更稳。
func repoRolesYAML(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller 失败，无法定位 roles.yaml")
	}
	// internal/superagent/router_yaml_test.go → 仓库根
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	path := filepath.Join(root, "config", "roles.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("找不到 %s: %v（这个测试必须读真实配置，不能跳过）", path, err)
	}
	return path
}

// routerRoleFromYAML 从 roles.yaml 里取 bot_router 的定义。
func routerRoleFromYAML(t *testing.T) (tools, parents []string) {
	t.Helper()
	cfg, err := config.LoadRoleConfig(repoRolesYAML(t))
	if err != nil {
		t.Fatalf("加载 roles.yaml: %v", err)
	}
	for _, r := range cfg.FixedRoles {
		if r.ID == RouterRoleID {
			return r.Tools, r.Parents
		}
	}
	t.Fatalf("roles.yaml 里没有角色 %q —— 总管角色缺失，启动时会把群会话起成别的角色", RouterRoleID)
	return nil, nil
}

// 两份工具清单必须逐项一致（不只看数量）。
//
// 单向包含不够：代码里有、yaml 里没有 → 总管运行时用不了那个工具（功能静默缺失）；
// yaml 里有、代码里没有 → 代码侧的安全断言管不到它（安全门漏检）。
func TestRouterToolsMatchRolesYAML(t *testing.T) {
	yamlTools, _ := routerRoleFromYAML(t)

	codeSet := make(map[string]bool, len(RouterTools))
	for _, n := range RouterTools {
		codeSet[n] = true
	}
	yamlSet := make(map[string]bool, len(yamlTools))
	for _, n := range yamlTools {
		yamlSet[n] = true
	}

	var missingInYAML, extraInYAML []string
	for n := range codeSet {
		if !yamlSet[n] {
			missingInYAML = append(missingInYAML, n)
		}
	}
	for n := range yamlSet {
		if !codeSet[n] {
			extraInYAML = append(extraInYAML, n)
		}
	}
	sort.Strings(missingInYAML)
	sort.Strings(extraInYAML)

	if len(missingInYAML) > 0 {
		t.Errorf("代码里有、roles.yaml 里没有的工具（总管运行时用不了）: %v", missingInYAML)
	}
	if len(extraInYAML) > 0 {
		t.Errorf("roles.yaml 里有、代码 RouterTools 里没有的工具（绕过了安全断言）: %v", extraInYAML)
	}
}

// yaml 侧的清单同样要过执行工具特征词扫描。
//
// 这是 TestRouterToolsHaveNoExecutors 的配置版：只有两份清单一致，那条断言才有意义；
// 在一致性之外再直接扫一遍 yaml，是为了让失败信息指向真正出问题的地方。
func TestRolesYAMLRouterToolsHaveNoExecutors(t *testing.T) {
	yamlTools, _ := routerRoleFromYAML(t)
	for _, name := range yamlTools {
		low := strings.ToLower(name)
		for _, bad := range execToolPatterns {
			if strings.Contains(low, bad) {
				t.Errorf("roles.yaml 的 %s 工具面出现执行类工具 %q（命中特征 %q）——"+
					"总管不干活，执行必须经工单落到 Bot 手上", RouterRoleID, name, bad)
			}
		}
	}
}

// 总管角色的类型与可被调用标志必须与运行时期望一致。
//
// 两个方向都会出事：
//   - can_be_called=true：别的编排者能把总管当子 Agent 调起来，等于多一个不干活的层级；
//   - 类型不是 fixed：Router 是配置里声明的固定角色，动态注册的同 ID 角色会和它冲突。
//
// 注：B0 可能把类型改成 domain（方案丙，让 CanCall 的"调用方须为编排者"放行总管派工）。
// 那时这个断言要跟着改，并且**必须同时**复验「总管仍无执行工具」——两者是独立约束。
func TestRolesYAMLRouterRoleShape(t *testing.T) {
	cfg, err := config.LoadRoleConfig(repoRolesYAML(t))
	if err != nil {
		t.Fatalf("加载 roles.yaml: %v", err)
	}
	var found bool
	for _, r := range cfg.FixedRoles {
		if r.ID != RouterRoleID {
			continue
		}
		found = true
		if r.CanBeCalled {
			t.Errorf("roles.yaml 的 %s 设了 can_be_called=true——总管的 CanCall 目标里有它，等于允许被当子 Agent 调起", RouterRoleID)
		}
		// 必须是 meta（2026-12-02 定稿）。
		//
		// 这条不是风格要求，是 CanCall 的硬前置：规则 3 写明「目标为 domain 时
		// 调用方必须是 meta」——Domain→Domain 一律拒绝。Bot 已定为 domain 类型，
		// 所以总管写 fixed 或 domain 都会让派工在权限门上被拒，而报错文案是
		// "cannot be called by"，看起来像工具面问题，查起来会绕远路。
		if r.Type != enums.RoleTypeMeta {
			t.Errorf("%s 的 type = %q，必须为 meta——否则它派不动 domain 类型的 Bot（CanCall 规则 3）",
				RouterRoleID, r.Type)
		}
	}
	if !found {
		t.Fatalf("roles.yaml 里没有 %q", RouterRoleID)
	}
}
