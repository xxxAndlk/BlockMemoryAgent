package agent

// session_title.go 会话短标题（2026-11-26）：新建会话后由轻量模型异步生成简短标题，
// 替代"直接拿首条消息全文当标题"的侧栏/头部展示。设计要点：
//   - 异步：CreateSession 启动本 goroutine，不阻塞会话启动与首轮执行；
//   - 兜底：轻量模型未配置/调用失败/返回空时回落 goal 首行截断——标题永远有值；
//   - 最终一致：内存 setTitle 即时生效（下次快照/列表可见）；DB 行可能尚未落库
//    （首轮 persistHistory 之前），UpdateTitle 未命中不补插，persistHistory 每轮
//     携带 currentTitle() 且 SaveHistory 对空 title 保留库内旧值，标题不会丢。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/blockmemory/agent/backend/pkg/textutil"
)

const (
	// sessionTitleMaxRunes 标题清洗后的最大字符数（侧栏一行展示，超出截断）。
	sessionTitleMaxRunes = 16
	// sessionTitleGoalRunes 送入轻量模型的 goal 截断（标题只需要任务大意）。
	sessionTitleGoalRunes = 400
	// sessionTitleTimeout 标题生成整体超时（轻量调用含重试；超时走 fallback）。
	sessionTitleTimeout = 90 * time.Second
)

// generateSessionTitle 异步生成并落库会话标题（CreateSession 以 goroutine 调用）。
func (s *ReactService) generateSessionTitle(sess *reactInternalSession, goal string) {
	title := ""
	if s.modelFactory != nil && strings.TrimSpace(goal) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), sessionTitleTimeout)
		defer cancel()
		prompt := "为以下用户任务生成一个简短的中文会话标题（不超过12个字）。只输出标题本身：" +
			"不要引号、不要书名号、不要结尾标点、不要解释、不要换行、不要“标题：”前缀。\n\n任务：" +
			textutil.TruncateRunes(goal, sessionTitleGoalRunes, "…")
		if resp, err := s.modelFactory.CallLightweightWithRetry(ctx, prompt); err == nil {
			title = cleanSessionTitle(resp)
		}
	}
	if title == "" {
		title = fallbackSessionTitle(goal)
	}
	if title == "" {
		return // 纯附件无文本会话：保持空标题，前端回落 goal（含附件引用）展示
	}
	sess.setTitle(title)
	// 落库（best-effort）：会话已被硬删除时不复活（stillLive 守卫同 persistHistory）。
	if st := s.store; st != nil && st.pgStore != nil && st.stillLive(sess) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := st.pgStore.UpdateSessionTitle(ctx, sess.ID, title); err != nil {
			st.logError(ctx, fmt.Sprintf("[%s] 持久化会话标题失败", sess.ID), err)
		}
	}
}

// cleanSessionTitle 清洗轻量模型输出：取首行、去引号/书名号/“标题：”前缀/结尾标点，
// 截断到 sessionTitleMaxRunes。模型不守约定时（解释句、markdown、多行）尽量抢救。
func cleanSessionTitle(resp string) string {
	line := strings.TrimSpace(resp)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	// 常见前缀剥离（循环一次即可：前缀最多一层）。
	for _, prefix := range []string{"会话标题：", "会话标题:", "标题：", "标题:", "Title：", "Title:"} {
		if strings.HasPrefix(line, prefix) {
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			break
		}
	}
	// 成对引号/书名号整体包裹时去掉外壳；否则只清边缘字符。
	line = strings.Trim(line, " \t\"'“”‘’《》<>`*_#")
	for _, prefix := range []string{"标题：", "标题:"} {
		if strings.HasPrefix(line, prefix) {
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	// 结尾标点无信息量（句号/感叹/问号/冒号/分号），去掉。
	line = strings.TrimRight(line, "。．.!！?？;；:：,，、 ")
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	return textutil.TruncateRunes(line, sessionTitleMaxRunes, "")
}

// fallbackSessionTitle 轻量模型不可用时的标题兜底：goal 首行截断（20 字符）。
func fallbackSessionTitle(goal string) string {
	line := strings.TrimSpace(goal)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	return textutil.TruncateRunes(line, 20, "…")
}
