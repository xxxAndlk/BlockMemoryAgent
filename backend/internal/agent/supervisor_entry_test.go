package agent

// supervisor_entry_test.go 总管入口（Bot 模式的会话顶层角色）验收。
//
// D25：没有「大群」统一入口，平时直接在总管入口对 Router 下指令。所以在 Bot 模式
// 部署里，**会话顶层恒为 bot_router**——它只开工单、不执行；执行全在 Bot 的工单上下文里。
//
// 但 Bot 模式不是唯一形态：旧 meta/domain 路径、测试、以及 superagent 接线失败的部署
// 都必须保持原行为（档位映射 fast→doc_assistant / daily→domain / cluster→meta）。
// 因此入口不是硬编码，而是由 bootstrap 在 superagent 接线成功后**注入**；
// 没注入 = 旧行为。

import (
	"testing"

	"github.com/blockmemory/agent/backend/internal/domain/role"
	"github.com/blockmemory/agent/backend/internal/domain/tool"
	pkgconfig "github.com/blockmemory/agent/backend/pkg/config"
	"github.com/blockmemory/agent/backend/pkg/enums"
	"github.com/blockmemory/agent/backend/pkg/types"
)

// newServiceWithRoles 造一个带指定角色配置的 ReactService（供入口解析测试）。
func newServiceWithRoles(t *testing.T, roles ...types.RoleDefinition) *ReactService {
	t.Helper()
	cfg := &pkgconfig.RoleConfigFile{FixedRoles: roles}
	svc := newReactServiceForTest(nil, t.TempDir())
	svc.roleRegistry = role.NewRegistry(cfg)
	return svc
}

// supervisorFixture 一套能区分「旧映射」与「总管入口」的角色配置。
func supervisorFixture() []types.RoleDefinition {
	return []types.RoleDefinition{
		{ID: "doc_assistant", Name: "文档助手", Type: enums.RoleTypeFixed, CanBeCalled: true},
		{ID: botRouterRoleID, Name: "总管", Type: enums.RoleTypeMeta, CanBeCalled: false},
	}
}

// botRouterRoleID 与 roles.yaml / bot.RouterRoleID / superagent.RouterRoleID 同值。
// 不在 agent 包里 import 那三者：agent 不该为了一个常量拖上 bot/superagent 依赖，
// 一致性由 bootstrap 的装配测试锁住。
const botRouterRoleID = "bot_router"

// TestResolveGearMetaRole_LegacyMappingUnchanged 未注入总管时，档位映射保持原样。
// 这条是"改动没有波及旧路径"的护栏：一旦有人把 bot_router 写死进解析逻辑，它会红。
func TestResolveGearMetaRole_LegacyMappingUnchanged(t *testing.T) {
	svc := newServiceWithRoles(t, supervisorFixture()...)
	cases := []struct {
		gear string
		want string
	}{
		{tool.GearFast, "doc_assistant"},
		{tool.GearDaily, "domain"},
		{tool.GearCluster, "meta"},
		{"", "meta"},
	}
	for _, c := range cases {
		sess := svc.store.createSession("x", "")
		svc.store.mu.Lock()
		sess.setGear(c.gear)
		svc.store.mu.Unlock()
		if _, got := svc.resolveGearMetaRole(sess); got != c.want {
			t.Errorf("gear=%q 未注入总管时应解析为 %q, got %q", c.gear, c.want, got)
		}
	}
}

// TestResolveGearMetaRole_SupervisorOverridesAllGears 注入总管后，**router_home 会话**
// 任何档位都是路由入口（S4：判据从"挂了群"改成"kind=router_home"）。
//
// 为什么档位不再影响入口：Bot 模式下档位是旧概念（fast=文档助手直达、daily=domain
// 直跑）。顶层的职责只剩"拆工单 + 派活"，谁跑什么由工单决定，档位无从区分。
// 保留档位字段是为了兼容既有会话与 API，不再参与顶层角色选择。
func TestResolveGearMetaRole_SupervisorOverridesAllGears(t *testing.T) {
	svc := newServiceWithRoles(t, supervisorFixture()...)
	if err := svc.SetSupervisorRole(botRouterRoleID); err != nil {
		t.Fatalf("SetSupervisorRole: %v", err)
	}
	for _, gear := range []string{tool.GearFast, tool.GearDaily, tool.GearCluster, ""} {
		sess := svc.store.createSession("x", "")
		svc.store.mu.Lock()
		sess.setGear(gear)
		// 2026-12-04 起入口**只对特定会话生效**（那时判据是"挂了群"）：注入是进程级的，
		// 若对所有会话都生效，普通会话的工具面会只剩工单/消息工具（连 WriteFile 都没有）。
		// S4（2026-12-06）判据换成 kind=router_home：路由不再需要先有群。
		sess.kind = KindRouterHome
		svc.store.mu.Unlock()
		role, got := svc.resolveGearMetaRole(sess)
		if got != botRouterRoleID {
			t.Errorf("gear=%q 注入总管后应解析为 %q, got %q", gear, botRouterRoleID, got)
		}
		// 必须是 meta 类型：会话顶层语义（不注册 activity 心跳、不可直连、
		// agentID==sessionID）全靠它；同时 CanCall 规则 3 也要求派 domain 的调用方是 meta。
		if role == nil || role.Type != enums.RoleTypeMeta {
			t.Errorf("总管角色类型 = %v，必须为 meta", role)
		}
	}
}

// TestSetSupervisorRole_RejectsBadRole 注入一个不存在的/类型不对的角色必须报错，
// 而不是悄悄接受——否则会话起跑后才在 resolveGearMetaRole 里回退，问题被藏起来。
func TestSetSupervisorRole_RejectsBadRole(t *testing.T) {
	svc := newServiceWithRoles(t, supervisorFixture()...)
	if err := svc.SetSupervisorRole("no_such_role"); err == nil {
		t.Fatal("不存在的角色应报错")
	}
	if err := svc.SetSupervisorRole("doc_assistant"); err == nil {
		t.Fatal("非 meta 类型的角色不能当入口")
	}
	// 报错后不改变原状态。
	if got := svc.SupervisorRole(); got != "" {
		t.Errorf("注入失败后不应留下值, got %q", got)
	}
	// 空串 = 清除（回到旧行为）。
	if err := svc.SetSupervisorRole(""); err != nil {
		t.Fatalf("清除应允许: %v", err)
	}
	if err := svc.SetSupervisorRole(botRouterRoleID); err != nil {
		t.Fatalf("合法注入: %v", err)
	}
	if err := svc.SetSupervisorRole(""); err != nil {
		t.Fatalf("清除: %v", err)
	}
	if svc.SupervisorRole() != "" {
		t.Error("清除后应为空")
	}
}
