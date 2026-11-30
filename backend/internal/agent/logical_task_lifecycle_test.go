package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/blockmemory/agent/backend/internal/mailbox"
	"github.com/blockmemory/agent/backend/internal/team"
	"github.com/blockmemory/agent/backend/pkg/enums"

	"github.com/go-kratos/blades"
)

// logicalTasksForTest 读取当前会话的任务投影，避免测试直接依赖内存存储实现。
func logicalTasksForTest(t *testing.T, svc *ReactService, sessionID string) []*team.LogicalTaskContract {
	t.Helper()
	tasks, err := svc.taskManager.Store().ListTasks(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	return tasks
}

func assertNoShadowLogicalTaskEvents(t *testing.T, svc *ReactService, sessionID string) {
	t.Helper()
	snap, err := svc.Get(context.Background(), sessionID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	for _, ev := range snap.Events {
		if strings.Contains(ev.Message, "逻辑任务（shadow）") {
			t.Fatalf("shadow 合同不应出现在普通执行事件流：%s", ev.Message)
		}
	}
}

// 系统唤醒可以驱动 ReAct 继续执行，但不是用户新指令：连续子 Agent 回传、系统续跑
// 与迟到回调都必须复用原合同。shadow 的诊断记录也不得刷进普通执行事件流。
func TestLogicalTaskSystemWakeReadOnlyAndShadowHidden(t *testing.T) {
	llm := &recordingSuspendProvider{responses: []*blades.Message{
		blades.AssistantMessage("已派发，等待子 Agent 回传"),
		blades.AssistantMessage("已消化第一次系统回传，继续等待"),
		blades.AssistantMessage("已整合全部系统回传，任务完成"),
		blades.AssistantMessage("已停止"),
	}}
	pending := &stubPendingChildren{}
	pending.n.Store(1)
	svc := newReactServiceForTest(llm, t.TempDir())
	svc.SetPendingChildrenChecker(pending)
	svc.mailbox = mailbox.New()
	mgr := team.NewTaskManager(nil, team.LogicalTaskModeShadow)
	var obsMu sync.Mutex
	var observations []team.Observation
	mgr.SetObservationSink(func(obs team.Observation) {
		obsMu.Lock()
		observations = append(observations, obs)
		obsMu.Unlock()
	})
	svc.SetTaskManager(mgr)

	const originalGoal = "并行调研两个主题，等待子 Agent 回传后汇总"
	created, err := svc.CreateSession(context.Background(), CreateRequest{Goal: originalGoal})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.ID
	waitForStatus(t, svc, sessionID, enums.SessionStatusAwaitingChild, "initial awaiting_child")
	assertNoShadowLogicalTaskEvents(t, svc, sessionID)

	// 第一次回传仍有其他子 Agent 在跑，但邮箱有内容，所以只唤醒执行，不改合同。
	if _, err := svc.mailbox.Send(&mailbox.Message{
		From: sessionID + "/domain-1", To: sessionID, Type: mailbox.MsgInfo,
		Subject: "第一次回传", Body: "阶段结果",
	}); err != nil {
		t.Fatalf("mailbox send: %v", err)
	}
	svc.WakeOnChildDone(sessionID)
	waitForStatus(t, svc, sessionID, enums.SessionStatusAwaitingChild, "awaiting_child after first wake")

	// 第二次回传完成整轮；随后再发迟到回调，三者都不能改变任务目标或 revision。
	pending.n.Store(0)
	svc.WakeOnChildDone(sessionID)
	waitForStatus(t, svc, sessionID, enums.SessionStatusCompleted, "completed after second wake")
	svc.WakeOnChildDone(sessionID)
	if svc.WakeSuspended(sessionID, "【系统续跑】迟到系统通知") {
		t.Fatal("completed 会话不应被迟到系统通知重新唤醒")
	}

	tasks := logicalTasksForTest(t, svc, sessionID)
	if len(tasks) != 1 {
		t.Fatalf("tasks=%d, want 1", len(tasks))
	}
	if tasks[0].Revision != 1 || tasks[0].Goal != originalGoal {
		t.Fatalf("系统唤醒改写了合同：rev=%d goal=%q", tasks[0].Revision, tasks[0].Goal)
	}
	obsMu.Lock()
	obsCount := len(observations)
	for _, obs := range observations {
		if obs.Action == "refine" {
			t.Fatalf("系统唤醒不得产生 refine observation：%+v", obs)
		}
	}
	obsMu.Unlock()
	if obsCount != 1 {
		t.Fatalf("observations=%d, want 仅首次 create 1 次", obsCount)
	}
	assertNoShadowLogicalTaskEvents(t, svc, sessionID)

	// 真实用户续聊才允许修订同一 active 合同。
	if err := svc.Send(context.Background(), sessionID, Message{Content: "不要测试了，只回复：已停止。"}); err != nil {
		t.Fatalf("Send user message: %v", err)
	}
	waitForStatus(t, svc, sessionID, enums.SessionStatusCompleted, "completed after real user message")
	tasks = logicalTasksForTest(t, svc, sessionID)
	if len(tasks) != 1 || tasks[0].Revision != 2 {
		t.Fatalf("真实用户消息应且只应推进一次 revision：%+v", tasks)
	}
	if tasks[0].Goal != "不要测试了，只回复：已停止。" {
		t.Fatalf("用户目标未正确记录：%q", tasks[0].Goal)
	}
}

// enforce 下系统唤醒必须重新绑定同一个 active 合同供上下文和 Action 授权使用；
// 终态后的迟到回调不能新建任务，真实用户新目标才创建下一条任务链。
func TestLogicalTaskSystemWakeReusesEnforceContract(t *testing.T) {
	llm := &recordingSuspendProvider{responses: []*blades.Message{
		blades.AssistantMessage("已派发，等待回传"),
		blades.AssistantMessage("已整合子 Agent 结果，任务完成"),
		blades.AssistantMessage("新用户目标已完成"),
	}}
	pending := &stubPendingChildren{}
	pending.n.Store(1)
	svc := newReactServiceForTest(llm, t.TempDir())
	svc.SetPendingChildrenChecker(pending)
	mgr := team.NewTaskManager(nil, team.LogicalTaskModeEnforce)
	svc.SetTaskManager(mgr)

	const originalGoal = "修改 src/a.css 的间距，其他文件不动"
	created, err := svc.CreateSession(context.Background(), CreateRequest{Goal: originalGoal})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessionID := created.ID
	waitForStatus(t, svc, sessionID, enums.SessionStatusAwaitingChild, "initial awaiting_child")
	before := logicalTasksForTest(t, svc, sessionID)
	if len(before) != 1 || before[0].Revision != 1 || len(before[0].WriteSet) == 0 {
		t.Fatalf("初始 enforce 合同缺少预期写范围：%+v", before)
	}
	originalID := before[0].LogicalTaskID
	originalWriteSet := len(before[0].WriteSet)

	pending.n.Store(0)
	svc.WakeOnChildDone(sessionID)
	waitForStatus(t, svc, sessionID, enums.SessionStatusCompleted, "completed after wake")
	svc.WakeOnChildDone(sessionID) // 终态后的迟到回调：不得新建任务。

	tasks := logicalTasksForTest(t, svc, sessionID)
	if len(tasks) != 1 {
		t.Fatalf("迟到系统回调创建了额外任务：%+v", tasks)
	}
	got := tasks[0]
	if got.LogicalTaskID != originalID || got.Revision != 1 || got.Goal != originalGoal {
		t.Fatalf("系统唤醒破坏 enforce 合同身份或目标：%+v", got)
	}
	if len(got.WriteSet) != originalWriteSet {
		t.Fatalf("系统唤醒改变写范围：before=%d after=%d", originalWriteSet, len(got.WriteSet))
	}
	if got.Status != team.TaskStatusDeliveredUnverified {
		t.Fatalf("系统唤醒后的正常结算状态=%s, want delivered-unverified", got.Status)
	}

	const newUserGoal = "这是一个真实用户新目标，只回复完成。"
	if err := svc.Send(context.Background(), sessionID, Message{Content: newUserGoal}); err != nil {
		t.Fatalf("Send user message: %v", err)
	}
	waitForStatus(t, svc, sessionID, enums.SessionStatusCompleted, "completed after new user goal")
	tasks = logicalTasksForTest(t, svc, sessionID)
	if len(tasks) != 2 {
		t.Fatalf("真实用户新目标应创建新任务链：%+v", tasks)
	}
	var oldTask, newTask *team.LogicalTaskContract
	for _, task := range tasks {
		if task.LogicalTaskID == originalID {
			oldTask = task
		} else {
			newTask = task
		}
	}
	if oldTask == nil || oldTask.Goal != originalGoal || oldTask.Revision != 1 {
		t.Fatalf("原任务被后续输入或系统回调篡改：%+v", oldTask)
	}
	if newTask == nil || newTask.Revision != 1 || newTask.Goal != newUserGoal {
		t.Fatalf("真实用户新目标未正确创建新任务：%+v", newTask)
	}
}
