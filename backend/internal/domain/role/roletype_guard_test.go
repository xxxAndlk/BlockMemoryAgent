package role

// roletype_guard_test.go — 静态护栏（2026-12-01，SuperAgent 重构 Phase 1）。
//
// 背景：`roleID == "domain"` / `roleID == "meta"` 这类字符串比较曾散落在
// subagent / agent 包十余处（墙钟时钟、责任必填、中文领域名校验、热驻、
// 软停、中止门、续跑 owner_kind 等）。这些语义本质属于**角色类型**。
// Bot 模式引入后顶层编排角色的 ID 可以任意命名，按 ID 比较会让语义静默失效
// **且不报任何错**——这是本次重构最容易埋下的回归。
//
// 本测试用源码扫描把"不按类型判断"钉死：新增按 ID 比较角色类型的代码会让它失败，
// 迫使开发者改用 Registry.IsDomainRole / IsMetaRole / IsOrchestratorRole。

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// roleIDComparison 匹配对角色 ID 做字面量比较的写法。
// 只匹配 `X == "domain"` / `X != "meta"` 这类形式，不匹配 map 字面量或注释。
var roleIDComparison = regexp.MustCompile(`(?:==|!=)\s*"(meta|domain)"|"(meta|domain)"\s*(?:==|!=)`)

// allowedComparisons 是白名单：这些位置按 ID 比较是**正确**的，不应改类型判定。
// 键为 `相对路径:行号`，值为理由。
var allowedComparisons = map[string]string{
	// registry.go 自身：内置合成角色的 switch 必须按 ID 分发（meta/domain 是固定 ID）。
	"internal/domain/role/registry.go": "内置角色按固定 ID 合成",
}

// scanRoots 是需要扫描的目录（相对 backend/）。
var scanRoots = []string{
	"internal/agent",
	"internal/domain/subagent",
	"internal/domain/role",
	"internal/bootstrap",
	"internal/server",
}

// TestNoRoleIDLiteralComparison 扫描源码，确保角色类型判定不走字面量比较。
//
// 允许的残留形态（带标记注释）：
//   - 同一行注释含 `rolid-ok`：说明这是刻意保留的（例如兜底分支）。
func TestNoRoleIDLiteralComparison(t *testing.T) {
	// go test 的工作目录是包目录 backend/internal/domain/role，故 backend 根是 ../../..
	backendRoot := filepath.Join("..", "..", "..")
	var violations []string
	scanned := 0

	for _, rel := range scanRoots {
		root := filepath.Join(backendRoot, rel)
		if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
			// 目录必须存在：静默跳过会让本测试变成永远通过的假护栏。
			t.Fatalf("扫描根不存在: %s（本测试依赖真实目录，路径写错会静默失效）", root)
		}
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, e := os.ReadFile(path)
			if e != nil {
				return nil
			}
			scanned++
			fileRel, _ := filepath.Rel(backendRoot, path)
			fileRel = filepath.ToSlash(fileRel)
			if _, ok := allowedComparisons[fileRel]; ok {
				return nil
			}
			for i, line := range strings.Split(string(data), "\n") {
				// 跳过注释行与已标记豁免行。
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") {
					continue
				}
				if strings.Contains(line, "rolid-ok") {
					continue
				}
				if roleIDComparison.MatchString(line) {
					violations = append(violations, fileRel+":"+itoa(i+1)+": "+trimmed)
				}
			}
			return nil
		})
		if err != nil {
			t.Logf("扫描 %s 失败（跳过）: %v", rel, err)
		}
	}

	// 扫描量下限：写错路径或 Walk 早退都会让本测试变成假护栏。
	if scanned < 20 {
		t.Fatalf("只扫描到 %d 个源文件，明显少于预期——护栏已失效，请检查扫描根", scanned)
	}
	t.Logf("已扫描 %d 个源文件", scanned)

	if len(violations) > 0 {
		t.Fatalf("发现 %d 处按角色 ID 字面量判断类型的位置，请改用 role.Registry 的 "+
			"IsDomainRole / IsMetaRole / IsOrchestratorRole（确属固定 ID 分发的加 `rolid-ok` 注释）：\n  %s",
			len(violations), strings.Join(violations, "\n  "))
	}
}

// itoa 避免为了一个数字引入 strconv 的额外语义负担。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
