package team

import (
	"testing"
)

// TestTaskBindingNewFieldsZeroValueNoop 新增字段的零值必须与扩展前行为完全一致。
//
// 这是本次扩展的安全前提：C-03/C-06 的现有调用方一个都没改，
// 如果零值改变了 DispatchKey 或校验结果，那些路径会静默偏移。
func TestTaskBindingNewFieldsZeroValueNoop(t *testing.T) {
	b := TaskBinding{SessionID: "s1", TaskID: "t1", AttemptNo: 1}
	if err := b.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	// DispatchKey 的构成不得因新字段变化（否则去重/fence 口径就变了）
	want := "s1|0|t1|t1-a1"
	if b.DispatchKey != want {
		t.Errorf("DispatchKey got %q want %q（新字段零值不该影响它）", b.DispatchKey, want)
	}
	if b.BotID != "" || b.ProjectKey != "" || b.ParentTicketID != "" {
		t.Errorf("零值应保持空: %+v", b)
	}
}

// TestTaskBindingNewFieldsNormalized 新字段去空白，但不参与校验（可空）。
func TestTaskBindingNewFieldsNormalized(t *testing.T) {
	b := TaskBinding{
		SessionID: "s1", TaskID: "t1",
		BotID: "  bot_x  ", ProjectKey: "  /repo  ", ParentTicketID: "  tk_1  ",
	}
	if err := b.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if b.BotID != "bot_x" || b.ProjectKey != "/repo" || b.ParentTicketID != "tk_1" {
		t.Errorf("应去空白: %+v", b)
	}
	// 不影响 DispatchKey
	if b.DispatchKey != "s1|0|t1|t1-a0" {
		t.Errorf("DispatchKey 被新字段污染: %q", b.DispatchKey)
	}
}

// TestTaskBindingNewFieldsDoNotRequire 新字段全空时仍能通过校验（不新增必填）。
func TestTaskBindingNewFieldsDoNotRequire(t *testing.T) {
	b := TaskBinding{TaskID: "t1"}
	if err := b.Normalize(); err != nil {
		t.Errorf("新字段不该成为必填: %v", err)
	}
}
