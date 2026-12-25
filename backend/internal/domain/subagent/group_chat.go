package subagent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/internal/agent"
	"github.com/blockmemory/agent/backend/internal/mailbox"
)

// group_chat.go 项目群自治模式专用投递入口（2026-12-26）。

// InjectGroupMessage 往目标 Agent 邮箱投一条项目群消息通知。
//
// required=true 时使用 MsgRequest（触发邮箱层「被询问当轮必须回复」登记与
// PendingRequest 追踪）；false 使用 MsgInfo（选择性回复，对方觉得无关可不回）。
// From 固定为 "group:" 前缀的房间地址（非真实邮箱地址，回复靠 group_speak 工具发回群里，
// 避免 send_message 往一个虚拟群地址回邮产生死信）。
func (d *Dispatcher) InjectGroupMessage(agentID, senderLabel, subject, body string, required bool) error {
	if d == nil || d.mailbox == nil {
		return fmt.Errorf("邮箱未初始化")
	}
	// 统一使用 MsgInfo：群回复走 group_speak 工具而非 send_message(reply)，若登记为 MsgRequest
	// 邮箱 pending 注册表永远不会收到 reply 销账，15 分钟后会误触发「超时升级」死信骚扰。
	// 「被 @ 必须回复」由唤醒回话轮任务文本硬约束，不靠邮箱超时机制。
	mt := mailbox.MsgInfo
	_ = required
	prefix := body
	if len([]rune(prefix)) > 90 {
		prefix = string([]rune(prefix)[:90])
	}
	if d.mailbox.HasUnreadSimilar(agentID, "group-room", prefix) {
		return nil // 同内容未读邮件已在箱内，不重复堆叠
	}
	msg := &mailbox.Message{
		From:    "group-room",
		To:      agentID,
		Type:    mt,
		Subject: subject,
		Body:    body,
	}
	// From="group-room" 在 pending 注册表配对时不参与自动超时升级骚扰用户：
	// 我们仍发 Mail 并 poke，让正在循环的 Agent 下一轮立即 drain 到。
	id, err := d.mailbox.Send(msg)
	if err != nil {
		return err
	}
	_ = id
	// 通知正文已说明「请用 group_speak 工具回复到群，不要 send_message 回 group-room」。
	d.pokeParent(agentID)
	_ = senderLabel
	return nil
}

// WakeHotSlotByKeyForGroup 按 Worker 热驻槽键（bot_id@project_key）唤醒一个空闲热驻槽。
//
// 返回 (是否直接唤醒了空闲槽, 错误)：
//   - 槽不存在：返回 (false, nil) —— 调用方据此走 DispatchGroupTurn 首次拉起；
//   - 槽正在跑任务（slotRunning）：返回 (false, ErrAgentBusy) —— 消息已投邮箱，运行循环
//     下一轮会 drain 看到，无需打断；
//   - 槽空闲（slotIdle）：执行 idle 唤醒序列（opNewTask），让它去读邮箱并用 group_speak 回群。
func (d *Dispatcher) WakeHotSlotByKeyForGroup(ctx context.Context, slotKey, sessionID, groupID, workDir, taskText string) (bool, error) {
	if d == nil || !d.hotEnabled() {
		return false, nil
	}
	s := d.pool.slotByID(slotKey)
	if s == nil {
		return false, nil
	}
	// 以槽首次归属会话查树状态（热驻 Worker 槽 sessionID 即项目会话）。
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()
	if st == slotRunning {
		return false, agent.ErrAgentBusy
	}
	if st != slotIdle {
		return false, nil
	}

	// 复用 dispatchToIdleSlotByKey 的完整唤醒与树状态流转（它会走 taskQueue 缓冲保护并发）。
	id, res := d.dispatchToIdleSlotByKey(ctx, sessionID, slotKey, taskText, 6*time.Minute, "execute", "")
	if res != nil {
		return false, fmt.Errorf("%s", strings.TrimSpace(res.Error))
	}
	return id != "", nil
}
