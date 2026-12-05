package superagent

// worker_slot_test.go Worker 长驻槽键（S3，2026-12-06）。
//
// 这一层只测"键怎么算"——真正复用同一个槽需要热驻池与真实派发，属 domain/subagent
// 的测试范围（那边有 hot_resident 测试）。键算错的后果很具体：同一个 Worker 被拆成
// 两个上下文，或者两个不同项目的上下文串在一起。

import (
	"strings"
	"testing"

	"github.com/blockmemory/agent/backend/internal/domain/tool"
)

// TestProjectKeyPart_EmptyUsesSentinel 无目录任务的 project_key 是空串，但它是一个
// **真实的键**（"这个人手上不带目录的那摊活"），必须编码进槽键，不能用空串丢掉。
func TestProjectKeyPart_EmptyUsesSentinel(t *testing.T) {
	if got := projectKeyPart(""); got == "" {
		t.Error("空 project_key 不能编码成空串——那会被 WithWorkerSlotKey 当成「没设」而丢掉长驻")
	}
	if got := projectKeyPart("   "); got == "" {
		t.Error("纯空白同样要占位")
	}
	if got := projectKeyPart(""); got != "∅" {
		t.Errorf("空 project_key 应用 ∅ 占位，got %q", got)
	}
}

// TestProjectKeyPart_NonEmptyPassthrough 有项目时原样用。
func TestProjectKeyPart_NonEmptyPassthrough(t *testing.T) {
	if got := projectKeyPart("d:/proj/api"); got != "d:/proj/api" {
		t.Errorf("got %q", got)
	}
}

// TestWorkerSlotKey_DifferentProjectsDiffer 同一 Worker 不同项目必须算出不同键
// （否则两个项目的上下文会串在一起）。
func TestWorkerSlotKey_DifferentProjectsDiffer(t *testing.T) {
	a := "bot_backend@" + projectKeyPart("d:/proj/api")
	b := "bot_backend@" + projectKeyPart("d:/proj/web")
	if a == b {
		t.Errorf("不同项目不该同键: %s", a)
	}
}

// TestWorkerSlotKey_SameProjectSameKey 同 (bot, project) 必须稳定同键（复用的前提）。
func TestWorkerSlotKey_SameProjectSameKey(t *testing.T) {
	k1 := "bot_backend@" + projectKeyPart("d:/proj/api")
	k2 := "bot_backend@" + projectKeyPart("d:/proj/api")
	if k1 != k2 {
		t.Errorf("同项目应稳定同键: %s vs %s", k1, k2)
	}
}

// TestWorkerSlotKey_DifferentBotsDiffer 不同 Worker 不共用槽。
func TestWorkerSlotKey_DifferentBotsDiffer(t *testing.T) {
	a := "bot_backend@" + projectKeyPart("d:/proj/api")
	b := "bot_frontend@" + projectKeyPart("d:/proj/api")
	if a == b {
		t.Error("不同 Worker 不该共用槽")
	}
}

// TestNoDirVsWithDirDiffer 无目录任务与有目录任务是不同的键（不能因为都"没项目"就混）。
func TestNoDirVsWithDirDiffer(t *testing.T) {
	nodir := "bot_watch@" + projectKeyPart("")
	withdir := "bot_watch@" + projectKeyPart("d:/proj/api")
	if nodir == withdir {
		t.Error("无目录与有目录不该同键")
	}
	if strings.HasSuffix(nodir, "@") {
		t.Error("无目录键不该以 @ 结尾（那是空串的痕迹）")
	}
}

// TestWithWorkerSlotKey_EmptyIsNoop 空键原样返回（一单一隔离路径零开销）。
func TestWithWorkerSlotKey_EmptyIsNoop(t *testing.T) {
	ctx := tool.WithWorkerSlotKey(t.Context(), "")
	if got := tool.WorkerSlotKeyFromContext(ctx); got != "" {
		t.Errorf("空键不该注入，got %q", got)
	}
	ctx2 := tool.WithWorkerSlotKey(t.Context(), "bot_x@∅")
	if got := tool.WorkerSlotKeyFromContext(ctx2); got != "bot_x@∅" {
		t.Errorf("应取回原键，got %q", got)
	}
}
